package specs

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

func sysctlString(name string) string {
	s, err := unix.Sysctl(name)
	if err != nil {
		return ""
	}
	return s
}

func sysctlInt(name string) int {
	v, err := unix.SysctlUint32(name)
	if err != nil {
		return 0
	}
	return int(v)
}

func collectOS(ctx context.Context, d *protocol.DeviceSpecs) {
	d.OSName = "macOS"
	d.OSVersion = sysctlString("kern.osproductversion")
	d.CPUModel = sysctlString("machdep.cpu.brand_string")
	d.CPUCores = sysctlInt("hw.physicalcpu")
	if n := sysctlInt("hw.logicalcpu"); n > 0 {
		d.CPUThreads = n
	}
	if sysctlInt("kern.hv_vmm_present") == 1 {
		d.Virtual = "vm"
	}
	var st syscall.Statfs_t
	if syscall.Statfs("/", &st) == nil {
		d.DiskTotalGB = st.Blocks * uint64(st.Bsize) >> 30
	}
	// GPU: yalniz system_profiler bilir; kisa zaman asimi, tam yol.
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "/usr/sbin/system_profiler", "SPDisplaysDataType", "-json", "-detailLevel", "mini")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil || out.Len() > 256<<10 {
		return
	}
	var r struct {
		D []struct {
			Model string `json:"sppci_model"`
		} `json:"SPDisplaysDataType"`
	}
	if json.Unmarshal(out.Bytes(), &r) == nil {
		for _, g := range r.D {
			d.GPUs = append(d.GPUs, g.Model)
		}
	}
}
