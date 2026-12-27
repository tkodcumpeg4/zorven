//go:build linux

package metrics

// MemoryTotalMB, toplam fiziksel bellek (okunamazsa 0). CPU ornekleme durumuna dokunmaz.
func MemoryTotalMB() uint64 {
	var c linuxCollector
	_, _, total := c.sampleMemory()
	return total
}
