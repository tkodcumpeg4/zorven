//go:build !linux && !windows && !darwin

package metrics

// MemoryTotalMB, bu platformda bilinmiyor.
func MemoryTotalMB() uint64 { return 0 }
