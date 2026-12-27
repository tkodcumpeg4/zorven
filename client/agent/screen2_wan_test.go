//go:build linux

package agent

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"math"
	"math/rand"
	"net"
	"os"
	"sort"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Kisitli hat olcumu (WAN benzetimi).
//
// AMAC: ekran paylasiminin "akiciligini" tek sayiyla degil, izleyicinin gordugu
// sekliyle olcmek: teslim edilen kare/sn, kareler arasi sure (p50/p99), donma
// sayisi (iki kare arasi > 200 ms) ve kuyruk gecikmesi (kare gonderime
// verildigi andan karsi uca ulasana kadar). Dort is yuku art arda oynar
// (kod kaydirma, pencere surukleme, tam ekran hareket, ayrintili doku).
//
// DUZENEK: gercek boru hatti (yakalama -> karo farki -> kodlama -> gonderme) gercek
// bir TCP baglantisina (loopback) yazar; karsi uc soketi sabit bir bant
// genisliginde okur. Boylece gondericinin cekirdek soket tamponunda biriken
// (uygulamanin goremedigi) veri de olcume girer.
//
// SINIRLAR: loopback gercek bir WAN degildir (paket kaybi, RTT'ye bagli
// tikaniklik penceresi yok); sayilar politikalari KARSILASTIRMAK icindir.
//
//	ZORVEN_S2_WAN=1 go test -run TestScreen2WANReport -v -timeout 30m ./agent
const (
	wanW, wanH   = 1920, 1080
	wanStageDur  = 5 * time.Second
	wanFreezeGap = 200 * time.Millisecond
)

var wanStages = []string{"kod kaydirma", "pencere surukleme", "tam ekran hareket", "ayrintili doku"}

// wanCapturer, zamana bagli dort asamali is yuku uretir (kaynak 60 Hz degisir).
type wanCapturer struct {
	start   time.Time
	base    *image.RGBA // masaustu
	code    *image.RGBA // uzun "kod" seridi (kaydirma)
	win     *image.RGBA // suruklenen pencere
	grad    *image.RGBA // genis gradyan (tam ekran hareket)
	texture *image.RGBA // ayrintili doku (kaydirilan)
}

func newWanCapturer() *wanCapturer {
	rng := rand.New(rand.NewSource(7))
	c := &wanCapturer{base: synthDesktop(wanW, wanH, rng)}
	// Kod seridi: koyu zemin, satir satir renkli "sozcukler".
	cw, ch := wanW*7/10, wanH*4
	c.code = image.NewRGBA(image.Rect(0, 0, cw, ch))
	fill(c.code, c.code.Rect, 24, 26, 32)
	pal := [][3]uint8{{220, 220, 220}, {130, 170, 255}, {200, 150, 250}, {150, 210, 140}, {240, 190, 110}}
	for y := 6; y+14 < ch; y += 18 {
		x := 16 + 16*rng.Intn(6)
		for x+10 < cw-40 && rng.Intn(14) != 0 {
			wl := 2 + rng.Intn(9)
			p := pal[rng.Intn(len(pal))]
			for k := 0; k < wl && x+8 < cw-16; k++ {
				if rng.Intn(5) != 0 {
					fill(c.code, image.Rect(x, y+rng.Intn(3), x+6, y+11), p[0], p[1], p[2])
				}
				x += 8
			}
			x += 10
		}
	}
	c.win = image.NewRGBA(image.Rect(0, 0, 760, 520))
	drawWindow(c.win, c.win.Rect, rng)
	// Genis gradyan: yatayda kaydirilir.
	gw := wanW * 2
	c.grad = image.NewRGBA(image.Rect(0, 0, gw, wanH))
	for y := 0; y < wanH; y++ {
		row := c.grad.Pix[y*c.grad.Stride:]
		for x := 0; x < gw; x++ {
			a := 2 * math.Pi * float64(x) / float64(wanW)
			o := x * 4
			row[o] = uint8(128 + 100*math.Sin(a))
			row[o+1] = uint8(128 + 100*math.Sin(a+2+float64(y)/400))
			row[o+2] = uint8(128 + 100*math.Cos(a*2))
			row[o+3] = 255
		}
	}
	// Ayrintili doku: yumusak gurultu + ince ayrinti.
	tw, th := wanW+512, wanH+512
	c.texture = image.NewRGBA(image.Rect(0, 0, tw, th))
	const cell = 24
	gx, gy := tw/cell+2, th/cell+2
	lat := make([][3]float64, gx*gy)
	for i := range lat {
		lat[i] = [3]float64{rng.Float64(), rng.Float64(), rng.Float64()}
	}
	for y := 0; y < th; y++ {
		row := c.texture.Pix[y*c.texture.Stride:]
		fy := float64(y) / cell
		y0 := int(fy)
		ty := fy - float64(y0)
		for x := 0; x < tw; x++ {
			fx := float64(x) / cell
			x0 := int(fx)
			tx := fx - float64(x0)
			a, b := lat[y0*gx+x0], lat[y0*gx+x0+1]
			cc, d := lat[(y0+1)*gx+x0], lat[(y0+1)*gx+x0+1]
			n := float64(rng.Intn(40)) - 20
			o := x * 4
			for k := 0; k < 3; k++ {
				v := (a[k]*(1-tx)+b[k]*tx)*(1-ty) + (cc[k]*(1-tx)+d[k]*tx)*ty
				row[o+k] = clamp8(int(40 + 180*v + n))
			}
			row[o+3] = 255
		}
	}
	return c
}

func (c *wanCapturer) NumDisplays() int            { return 1 }
func (c *wanCapturer) Bounds(int) image.Rectangle  { return image.Rect(0, 0, wanW, wanH) }
func (c *wanCapturer) stageAt(d time.Duration) int { return int(d/wanStageDur) % len(wanStages) }
func blit(dst, src *image.RGBA, dx, dy, sx, sy, w, h int) {
	for y := 0; y < h; y++ {
		copy(dst.Pix[(dy+y)*dst.Stride+dx*4:(dy+y)*dst.Stride+(dx+w)*4], src.Pix[(sy+y)*src.Stride+sx*4:])
	}
}

func (c *wanCapturer) Capture(int) (*image.RGBA, error) {
	if c.start.IsZero() {
		c.start = time.Now()
	}
	d := time.Since(c.start)
	f := int(d * 60 / time.Second) // kaynak kare numarasi (60 Hz)
	img := image.NewRGBA(image.Rect(0, 0, wanW, wanH))
	switch c.stageAt(d) {
	case 0: // kod kaydirma: genis bir editor bolgesi 6 px/kare kayar
		copy(img.Pix, c.base.Pix)
		cw, ch := c.code.Rect.Dx(), wanH-140
		off := (f * 6) % (c.code.Rect.Dy() - ch)
		blit(img, c.code, 40, 60, 0, off, cw, ch)
	case 1: // pencere surukleme
		copy(img.Pix, c.base.Pix)
		t := float64(f) / 60
		x := int(float64(wanW-760-40)/2*(1+math.Sin(t*1.7))) + 20
		y := int(float64(wanH-520-80)/2*(1+math.Sin(t*2.3))) + 20
		blit(img, c.win, x, y, 0, 0, 760, 520)
	case 2: // tam ekran hareket: gradyan kayar + hareketli kutular
		blit(img, c.grad, 0, 0, (f*9)%wanW, 0, wanW, wanH)
		t := float64(f) / 60
		for k := 0; k < 6; k++ {
			x := int(float64(wanW-300) / 2 * (1 + math.Sin(t*(0.9+0.3*float64(k))+float64(k))))
			y := int(float64(wanH-200) / 2 * (1 + math.Cos(t*(1.1+0.2*float64(k))+2*float64(k))))
			fill(img, image.Rect(x, y, x+300, y+200), uint8(40*k+30), uint8(250-35*k), uint8(90+25*k))
		}
	default: // ayrintili doku: capraz kayar
		blit(img, c.texture, 0, 0, (f*4)%512, (f*3)%512, wanW, wanH)
	}
	return img, nil
}

// wanFrame, karsi uca ulasan bir kare.
type wanFrame struct {
	sent, got time.Time
	bytes     int
}

// wanLink, loopback TCP uzerinde sabit hizli okuyan karsi uc.
type wanLink struct {
	conn   net.Conn // gonderici ucu
	mu     sync.Mutex
	frames []wanFrame
	done   chan struct{}
}

// sockopt degerleri (Linux).
const tcpNotsentLowat = 25 // unix.TCP_NOTSENT_LOWAT

// newWanLink: bps bayt/sn okuma hizi; sndbuf > 0 ise SO_SNDBUF, lowat > 0 ise TCP_NOTSENT_LOWAT.
func newWanLink(t *testing.T, bps, sndbuf, lowat int) *wanLink {
	t.Helper()
	lc := net.ListenConfig{Control: func(_, _ string, rc syscall.RawConn) error {
		// Kucuk alim tamponu: birikme gondericinin soketinde gorunsun (gercek hatta
		// darbogaz agin kendisidir, alicinin tamponu degil).
		return rc.Control(func(fd uintptr) { _ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 32<<10) })
	}}
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &wanLink{done: make(chan struct{})}
	go func() {
		defer close(l.done)
		c, err := ln.Accept()
		ln.Close()
		if err != nil {
			return
		}
		defer c.Close()
		var (
			budget float64
			last   = time.Now()
			hdr    [12]byte
			first  time.Time
			size   int
		)
		readN := func(b []byte) error {
			for len(b) > 0 {
				now := time.Now()
				budget += float64(bps) * now.Sub(last).Seconds()
				last = now
				if lim := float64(bps) * 0.02; budget > lim {
					budget = lim // en cok 20 ms'lik patlama
				}
				n := int(budget)
				if n < 1 {
					time.Sleep(2 * time.Millisecond)
					continue
				}
				if n > len(b) {
					n = len(b)
				}
				if _, err := io.ReadFull(c, b[:n]); err != nil {
					return err
				}
				budget -= float64(n)
				b = b[n:]
			}
			return nil
		}
		buf := make([]byte, 0, 1<<20)
		for {
			if readN(hdr[:]) != nil {
				return
			}
			n := int(binary.BigEndian.Uint32(hdr[:4]))
			sent := time.Unix(0, int64(binary.BigEndian.Uint64(hdr[4:])))
			if cap(buf) < n {
				buf = make([]byte, n)
			}
			buf = buf[:n]
			if readN(buf) != nil {
				return
			}
			m, err := protocol.DecodeScreen2(buf)
			if err != nil {
				continue
			}
			if m.First {
				first, size = sent, 0
			}
			size += n
			if m.EOF {
				l.mu.Lock()
				l.frames = append(l.frames, wanFrame{sent: first, got: time.Now(), bytes: size})
				l.mu.Unlock()
			}
		}
	}()
	d := net.Dialer{Control: func(_, _ string, rc syscall.RawConn) error {
		return rc.Control(func(fd uintptr) {
			if sndbuf > 0 {
				_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF, sndbuf/2) // cekirdek ikiye katlar
			}
			if lowat > 0 {
				_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpNotsentLowat, lowat)
			}
		})
	}}
	c, err := d.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	l.conn = c
	return l
}

func (l *wanLink) send(_ context.Context, b []byte) error {
	var hdr [12]byte
	binary.BigEndian.PutUint32(hdr[:4], uint32(len(b)))
	binary.BigEndian.PutUint64(hdr[4:], uint64(time.Now().UnixNano()))
	if _, err := l.conn.Write(hdr[:]); err != nil {
		return err
	}
	_, err := l.conn.Write(b)
	return err
}

// wanStat, bir asamanin (ya da tum kosunun) ozeti.
type wanStat struct {
	fps          float64
	p50, p99     time.Duration // kareler arasi sure
	freezes      int
	frozen       time.Duration
	lat50, lat95 time.Duration // gonderime verilis -> karsi uca varis
	kbps         float64
	n            int
	// denetleyici ortalamalari (100 ms'de bir orneklenir)
	q, tfps, scale float64
}

func pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[min(len(s)-1, int(p*float64(len(s))))]
}

func wanSummarize(fr []wanFrame, span time.Duration) wanStat {
	st := wanStat{n: len(fr)}
	if len(fr) < 2 || span <= 0 {
		return st
	}
	var gaps, lats []time.Duration
	bytes := 0
	for i, f := range fr {
		lats = append(lats, f.got.Sub(f.sent))
		bytes += f.bytes
		if i > 0 {
			g := f.got.Sub(fr[i-1].got)
			gaps = append(gaps, g)
			if g > wanFreezeGap {
				st.freezes++
				st.frozen += g
			}
		}
	}
	st.fps = float64(len(fr)) / span.Seconds()
	st.p50, st.p99 = pct(gaps, 0.5), pct(gaps, 0.99)
	st.lat50, st.lat95 = pct(lats, 0.5), pct(lats, 0.95)
	st.kbps = float64(bytes) * 8 / 1000 / span.Seconds()
	return st
}

// wanRun, bir kosu: dort asama, verilen hat ve soket ayariyla.
func wanRun(t *testing.T, mbps float64, sndbuf, lowat, fps int) (stages []wanStat, total wanStat, drops int) {
	t.Helper()
	link := newWanLink(t, int(mbps*1e6/8), sndbuf, lowat)
	capt := newWanCapturer()
	s := newScreen2Session("wan", 1, capt, newGoTileEncoder(), link.send,
		screen2Params{FPS: fps, Quality: 70, MaxWidth: wanW, HighFPS: fps > 30})
	total0 := time.Duration(len(wanStages)) * wanStageDur
	ctx, cancel := context.WithTimeout(context.Background(), total0)
	errc := make(chan error, 1)
	go func() { errc <- s.run(ctx) }()
	type sample struct{ q, fps, scale, n float64 }
	samples := make([]sample, len(wanStages))
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		tk := time.NewTicker(100 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			if capt.start.IsZero() {
				continue
			}
			if i := int(time.Since(capt.start) / wanStageDur); i >= 0 && i < len(samples) {
				samples[i].q += float64(s.ctl.Quality())
				samples[i].fps += float64(s.ctl.FPS())
				samples[i].scale += float64(s.ctl.ScalePct())
				samples[i].n++
			}
		}
	}()
	<-ctx.Done()
	<-sampled
	cancel()
	<-errc
	end := time.Now()
	link.conn.Close()
	<-link.done
	link.mu.Lock()
	fr := append([]wanFrame(nil), link.frames...)
	link.mu.Unlock()
	start := capt.start
	s.statMu.Lock()
	sentFrames := int(s.stats.Frames)
	s.statMu.Unlock()
	// Kosu bittiginde hala yolda (soket tamponunda) olan kareler izleyiciye hic
	// ulasmamis sayilir; asama, karenin GONDERIME VERILDIGI ana gore belirlenir.
	var kept []wanFrame
	for _, f := range fr {
		if f.got.Before(end) {
			kept = append(kept, f)
		}
	}
	by := make([][]wanFrame, len(wanStages))
	for _, f := range kept {
		if i := int(f.sent.Sub(start) / wanStageDur); i >= 0 && i < len(by) {
			by[i] = append(by[i], f)
		}
	}
	for i, b := range by {
		st := wanSummarize(b, wanStageDur)
		if n := samples[i].n; n > 0 {
			st.q, st.tfps, st.scale = samples[i].q/n, samples[i].fps/n, samples[i].scale/n
		}
		stages = append(stages, st)
	}
	return stages, wanSummarize(kept, total0), sentFrames - len(kept)
}

func ms(d time.Duration) string { return fmt.Sprintf("%.0f", float64(d)/float64(time.Millisecond)) }

// TestScreen2WANReport, kisitli hatta akicilik tablosu basar (yalniz ZORVEN_S2_WAN=1).
func TestScreen2WANReport(t *testing.T) {
	if os.Getenv("ZORVEN_S2_WAN") == "" {
		t.Skip("ZORVEN_S2_WAN=1 ile calisir")
	}
	type sock struct {
		name          string
		sndbuf, lowat int
	}
	// Ikinci satir, ajanin gercekte kullandigi sinirdir (sendBacklogLimit).
	lim := sendBacklogLimit
	if v := os.Getenv("ZORVEN_S2_WAN_LOWAT_KB"); v != "" {
		var kb int
		if _, err := fmt.Sscan(v, &kb); err == nil && kb > 0 {
			lim = kb << 10
		}
	}
	socks := []sock{{"cekirdek varsayilani (sinir yok)", 0, 0}, {fmt.Sprintf("gonderilmemis veri siniri %dK", lim>>10), 0, lim}}
	if os.Getenv("ZORVEN_S2_WAN_ALL") != "" {
		socks = append(socks, sock{"sndbuf 256K", 256 << 10, 0})
	}
	rates := []float64{20, 8, 3}
	if v := os.Getenv("ZORVEN_S2_WAN_MBPS"); v != "" {
		var f float64
		if _, err := fmt.Sscan(v, &f); err == nil && f > 0 {
			rates = []float64{f}
		}
	}
	if os.Getenv("ZORVEN_S2_WAN_ONLY_LIMITED") != "" {
		socks = socks[1:2]
	}
	for _, mbps := range rates {
		for _, sk := range socks {
			st, tot, lost := wanRun(t, mbps, sk.sndbuf, sk.lowat, 30)
			t.Logf("=== %.0f Mbit/sn, soket: %s", mbps, sk.name)
			t.Logf("%-20s %7s %9s %9s %7s %9s %10s %10s %8s %7s %6s %6s", "asama", "kare/sn", "p50 ms", "p99 ms", "donma", "donuk sn", "gecik p50", "gecik p95", "kbit/sn", "kalite", "h.fps", "olcek")
			row := func(name string, s wanStat) {
				t.Logf("%-20s %7.1f %9s %9s %7d %9.2f %10s %10s %8.0f %7.0f %6.0f %6.0f", name, s.fps, ms(s.p50), ms(s.p99), s.freezes, s.frozen.Seconds(), ms(s.lat50), ms(s.lat95), s.kbps, s.q, s.tfps, s.scale)
			}
			for i, s := range st {
				row(wanStages[i], s)
			}
			row("TOPLAM", tot)
			t.Logf("kosu bitince yolda kalan kare: %d", lost)
		}
	}
}
