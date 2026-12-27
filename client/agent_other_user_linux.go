//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// otherUserAgentRunning, baska bir kullaniciya ait (cogunlukla root servisi) bir zorven surecinin calisip
// calismadigina bakar. Kontrol soketine erisim reddedildiginde kullanilir: /run/zorven servis durduktan sonra da
// kalabildigi icin yalniz izin hatasina guvenmek "calisiyor" yanilgisina yol acardi.
func otherUserAgentRunning() bool {
	me, self := uint32(os.Getuid()), os.Getpid()
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return true // emin olunamiyorsa calisiyor say: ikinci ajan baslatmaktan iyidir
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		switch strings.TrimSpace(string(b)) {
		case "zorven", "zorven-client", "rpshell-client":
		default:
			continue
		}
		fi, err := os.Stat(filepath.Join("/proc", e.Name()))
		if err != nil {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != me {
			return true
		}
	}
	return false
}
