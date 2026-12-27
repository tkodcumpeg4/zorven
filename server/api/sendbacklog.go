package api

import (
	"context"
	"net"
)

// Izleyici baglantisinda gonderilmemis veri siniri.
//
// NEDEN: ekran izleyicisine giden kareler icin "en yenisi kazanir" kuyrugu ve otomatik
// katman secimi, izleyicinin uygulama kuyruguna bakar. Ama cekirdek gonderme tamponu
// megabaytlara buyudugu icin yavas bir izleyicide (mobil, zayif Wi-Fi) kareler ONCE
// orada birikir: uygulama kuyrugu bos gorunur, izleyici saniyeler onceki ekrani
// gorur ve dusuk katmana gecis gec tetiklenir. Sinir, yazimi agin tasiyabildigi
// noktada bekletir; boylece kuyruk baskisi gercegi yansitir. Ajan tarafindaki
// karsiligi: client/agent/sendbacklog_unix.go (olcum orada).
//
// Yalniz ekran izleyici baglantisina uygulanir (tum :443 trafigine degil).
const viewerSendBacklogLimit = 64 << 10

type connCtxKey struct{}

// ContextWithConn, http.Server.ConnContext icin: baglantiyi istek baglamina koyar.
func ContextWithConn(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connCtxKey{}, c)
}

// tcpConnOf, sarmalayicilari (TLS, SNI on-okuma) acip alttaki TCP baglantisini bulur.
func tcpConnOf(c net.Conn) *net.TCPConn {
	for i := 0; i < 8 && c != nil; i++ {
		if tc, ok := c.(*net.TCPConn); ok {
			return tc
		}
		u, ok := c.(interface{ NetConn() net.Conn })
		if !ok {
			return nil
		}
		c = u.NetConn()
	}
	return nil
}

// limitViewerBacklog, istegin geldigi baglantiya siniri uygular; uygulanamazsa
// (baglanti bilinmiyor, TCP degil, platform desteklemiyor) false doner ve davranis
// eskisi gibi kalir.
func limitViewerBacklog(ctx context.Context) bool {
	c, _ := ctx.Value(connCtxKey{}).(net.Conn)
	tc := tcpConnOf(c)
	if tc == nil {
		return false
	}
	return setNotsentLowat(tc, viewerSendBacklogLimit)
}
