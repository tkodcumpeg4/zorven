//go:build linux || darwin

package agent

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// Gonderilmemis veri siniri (TCP_NOTSENT_LOWAT).
//
// NEDEN: cekirdek gonderme tamponu kendiliginden megabaytlara buyur (Linux'ta
// tcp_wmem ust siniri 4 MB). Hat dar oldugunda yazimlar bloklanmadan o tampona
// dolar; ekran kareleri orada SANIYELERCE bekler ve uyarlama (yazma suresi) ancak
// tampon dolunca tikanikligi fark eder. Olcum (screen2_wan_test.go, loopback):
// 8 Mbit hatta sinir yokken kare gecikmesi ortanca 1,6 sn, 3 Mbit hatta 7,8 sn;
// sinirla 0,1 - 0,25 sn.
//
// Bu secenek tamponun boyutunu DEGIL, henuz aga verilmemis kismini sinirlar:
// yolda olan (onay bekleyen) veri sayilmaz, bu yuzden hizli hatlarda aktarim
// hizini dusurmez; yalniz yazimi "ag bu kadarini tasiyamiyor" anina kadar
// bekletir. Baglanti tunel trafigiyle ortaktir; onun icin de zararsizdir.
//
// Deger: dar hatta bekleyen veri kadar gecikme kalir (sinir / hat hizi). 3 Mbit'te
// olculen ortanca gecikme 128K ile 350 ms, 64K ile 252 ms, 32K ile 167 ms; kare
// hizi ayni. 64K, hizli hatlarda cekirdegin yazicinin uyanmasini beklemeden
// gonderecek verisi kalmasi icin pay birakir (uyanma esigi sinirin yarisidir).
const sendBacklogLimit = 64 << 10

// limitSendBacklog, baglanti TCP ise siniri uygular. Uygulanamazsa (vekil,
// eski cekirdek, TCP olmayan baglanti) sessizce false doner: davranis eskisi gibi kalir.
// ZORVEN_NO_SEND_LOWAT=1 ile kapatilir.
func limitSendBacklog(c net.Conn) bool {
	if os.Getenv("ZORVEN_NO_SEND_LOWAT") != "" {
		return false
	}
	tc, ok := c.(*net.TCPConn)
	if !ok {
		return false
	}
	rc, err := tc.SyscallConn()
	if err != nil {
		return false
	}
	done := false
	_ = rc.Control(func(fd uintptr) {
		done = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, sendBacklogLimit) == nil
	})
	return done
}
