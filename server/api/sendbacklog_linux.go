//go:build linux

package api

import (
	"net"
	"os"
	"syscall"
)

// tcpNotsentLowat: TCP_NOTSENT_LOWAT (linux/tcp.h). syscall paketinde adi yok;
// x/sys bu modulde dogrudan bagimlilik olmadigi icin sabit burada.
const tcpNotsentLowat = 25

// setNotsentLowat, TCP_NOTSENT_LOWAT'i ayarlar. ZORVEN_NO_SEND_LOWAT=1 ile kapatilir.
func setNotsentLowat(tc *net.TCPConn, n int) bool {
	if os.Getenv("ZORVEN_NO_SEND_LOWAT") != "" {
		return false
	}
	rc, err := tc.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	_ = rc.Control(func(fd uintptr) {
		ok = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpNotsentLowat, n) == nil
	})
	return ok
}
