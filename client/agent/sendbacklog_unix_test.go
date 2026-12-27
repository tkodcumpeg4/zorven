//go:build linux || darwin

package agent

import (
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLimitSendBacklog(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			defer c.Close()
			buf := make([]byte, 1)
			_, _ = c.Read(buf)
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !limitSendBacklog(c) {
		t.Fatal("sinir uygulanamadi")
	}
	rc, _ := c.(*net.TCPConn).SyscallConn()
	got := -1
	_ = rc.Control(func(fd uintptr) { got, _ = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT) })
	if got != sendBacklogLimit {
		t.Fatalf("TCP_NOTSENT_LOWAT = %d, beklenen %d", got, sendBacklogLimit)
	}
	// TCP olmayan baglanti: dokunulmaz.
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if limitSendBacklog(a) {
		t.Fatal("TCP olmayan baglantida true dondu")
	}
	// Kapatma anahtari.
	t.Setenv("ZORVEN_NO_SEND_LOWAT", "1")
	if limitSendBacklog(c) {
		t.Fatal("ZORVEN_NO_SEND_LOWAT ile kapanmadi")
	}
}
