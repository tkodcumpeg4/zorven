//go:build linux

package api

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"

	"github.com/tkodcumpeg4/zorven/server/rawproxy"
)

type wrapConn struct{ net.Conn }

func (w wrapConn) NetConn() net.Conn { return w.Conn }

type opaqueConn struct{ net.Conn }

func notsentLowat(t *testing.T, tc *net.TCPConn) int {
	t.Helper()
	rc, err := tc.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	v := -1
	_ = rc.Control(func(fd uintptr) { v, _ = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpNotsentLowat) })
	return v
}

func TestTCPConnOfUnwraps(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			defer c.Close()
			_, _ = c.Read(make([]byte, 1))
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tc := c.(*net.TCPConn)
	// Uretimdeki zincir: tls.Conn -> SNI on-okuma sarmalayicisi -> TCP.
	if got := tcpConnOf(tls.Client(wrapConn{c}, &tls.Config{})); got != tc {
		t.Fatal("tls + sarmalayici acilamadi")
	}
	if tcpConnOf(opaqueConn{c}) != nil || tcpConnOf(nil) != nil {
		t.Fatal("acilamayan baglanti nil donmeli")
	}
	if !limitViewerBacklog(ContextWithConn(context.Background(), wrapConn{c})) {
		t.Fatal("sinir uygulanamadi")
	}
	if v := notsentLowat(t, tc); v != viewerSendBacklogLimit {
		t.Fatalf("TCP_NOTSENT_LOWAT = %d, beklenen %d", v, viewerSendBacklogLimit)
	}
	if limitViewerBacklog(context.Background()) {
		t.Fatal("baglanti bilinmiyorken true dondu")
	}
	t.Setenv("ZORVEN_NO_SEND_LOWAT", "1")
	if limitViewerBacklog(ContextWithConn(context.Background(), c)) {
		t.Fatal("kapatma anahtari calismadi")
	}
}

// http.Server.ConnContext ile baglanti isteyiciye ulasir ve sinir yalniz istenen istekte uygulanir.
func TestLimitViewerBacklogThroughHTTPServer(t *testing.T) {
	applied := make(chan bool, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		applied <- limitViewerBacklog(r.Context())
	}))
	srv.Config.ConnContext = ContextWithConn
	srv.StartTLS()
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !<-applied {
		t.Fatal("TLS'li http.Server uzerinden sinir uygulanamadi")
	}
}

// Uretimdeki zincirin aynisi: TCP -> SNI ayirici (ClientHello on-okuma sarmalayicisi) -> TLS -> http.Server.
// Sarmalayici acilamazsa sinir sessizce uygulanmaz; bu test onu yakalar.
func TestLimitViewerBacklogThroughSNIDemux(t *testing.T) {
	applied := make(chan bool, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		applied <- limitViewerBacklog(r.Context())
	}))
	base := srv.Listener
	noRaw := func(string) (rawproxy.TunnelInfo, bool) { return rawproxy.TunnelInfo{}, false }
	srv.Listener = rawproxy.NewDemuxListener(base, nil, noRaw, func(c net.Conn, _ rawproxy.TunnelInfo) { c.Close() },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv.Config.ConnContext = ContextWithConn
	srv.StartTLS()
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !<-applied {
		t.Fatal("SNI ayirici + TLS zincirinde sinir uygulanamadi")
	}
}
