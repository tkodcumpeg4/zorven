//go:build darwin

package metrics

import "golang.org/x/sys/unix"

// MemoryTotalMB, toplam fiziksel bellek (okunamazsa 0).
func MemoryTotalMB() uint64 {
	v, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return v >> 20
}
