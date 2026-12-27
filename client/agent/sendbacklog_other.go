//go:build !linux && !darwin

package agent

import "net"

// limitSendBacklog: bu platformda karsiligi yok. Windows'ta gonderme tamponu zaten
// kucuktur (64 KB + agin tasiyabildigine gore ayarlanan pay), gizli birikme Linux'taki
// gibi megabaytlara cikmaz.
func limitSendBacklog(net.Conn) bool { return false }
