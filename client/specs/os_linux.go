package specs

import (
	"context"
	"io"
	"os"
	"syscall"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// readLimited, en cok 4 MiB okur (pci.ids ~1,5 MiB).
func readLimited(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 4<<20))
}

func realLinuxEnv() linuxEnv {
	return linuxEnv{
		readFile: readLimited,
		readDir: func(p string) ([]string, error) {
			es, err := os.ReadDir(p)
			if err != nil {
				return nil, err
			}
			out := make([]string, 0, len(es))
			for _, e := range es {
				out = append(out, e.Name())
			}
			return out, nil
		},
		exists: func(p string) bool { _, err := os.Stat(p); return err == nil },
	}
}

func collectOS(_ context.Context, d *protocol.DeviceSpecs) {
	collectLinux(realLinuxEnv(), d)
	var st syscall.Statfs_t
	if syscall.Statfs("/", &st) == nil {
		d.DiskTotalGB = st.Blocks * uint64(st.Bsize) >> 30
	}
}
