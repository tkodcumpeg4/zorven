//go:build windows

package metrics

// MemoryTotalMB, toplam fiziksel bellek (okunamazsa 0). CPU ornekleme durumuna dokunmaz.
func MemoryTotalMB() uint64 {
	var c windowsCollector
	_, _, total := c.sampleMemory()
	return total
}
