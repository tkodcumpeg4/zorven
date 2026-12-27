package agent

import (
	"context"
	"image"
	"math/rand"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Tikanma sirasi: once kalite (tabana kadar), sonra cozunurluk (kademe kademe), en son
// fps. Rahatlama sirasi tersidir: once fps, sonra kalite, en son (bekleme dolunca) cozunurluk.
func TestAdaptScaleDownAndUp(t *testing.T) {
	a := newAdaptCtl(70, 30)
	now := time.Unix(1000, 0)
	severe := func() { now = now.Add(100 * time.Millisecond); a.observeAt(now, 2*time.Second) }
	good := func() { now = now.Add(20 * time.Millisecond); a.observeAt(now, time.Microsecond) }

	// 1) Kalite tabana inene kadar fps'e ve cozunurluge dokunulmaz.
	for _, q := range []int{55, 40, screen2MinQuality} {
		severe()
		if a.Quality() != q || a.FPS() != 30 || a.ScalePct() != 100 {
			t.Fatalf("kalite adimi: q=%d (beklenen %d) fps=%d olcek=%d", a.Quality(), q, a.FPS(), a.ScalePct())
		}
	}
	// 2) Kalite tabanda: cozunurluk duser, fps hala korunur.
	severe()
	if a.ScalePct() != 75 || a.FPS() != 30 {
		t.Fatalf("ilk dusus: olcek=%d fps=%d", a.ScalePct(), a.FPS())
	}
	// Bekleme dolmadan ikinci dusus olmaz; tikanma surerse fps duser.
	severe()
	if a.ScalePct() != 75 || a.FPS() != 22 {
		t.Fatalf("bekleme dolmadan: olcek=%d fps=%d (fps 22 olmali)", a.ScalePct(), a.FPS())
	}
	now = now.Add(screen2ScaleHoldDown)
	severe()
	if a.ScalePct() != 50 || a.FPS() != 22 {
		t.Fatalf("ikinci dusus: olcek=%d fps=%d", a.ScalePct(), a.FPS())
	}
	// 3) Cozunurluk tabanda (50'nin altina inmez): artik fps duser.
	now = now.Add(10 * time.Second)
	severe()
	severe()
	if a.ScalePct() != 50 || a.FPS() != 12 {
		t.Fatalf("taban: olcek=%d fps=%d", a.ScalePct(), a.FPS())
	}

	// Rahat kareler: once fps tavana cikar (kalite tabanda kalir), sonra kalite.
	for i := 0; i < 200 && a.FPS() < 30; i++ {
		good()
		if a.Quality() != screen2MinQuality {
			t.Fatalf("fps tavana cikmadan kalite yukseldi: q=%d fps=%d", a.Quality(), a.FPS())
		}
	}
	for i := 0; i < 200 && a.Quality() < 70; i++ {
		good()
	}
	if a.Quality() != 70 || a.FPS() != 30 || a.ScalePct() != 50 {
		t.Fatalf("tavan: q=%d fps=%d olcek=%d", a.Quality(), a.FPS(), a.ScalePct())
	}
	// Cozunurluk ancak ikisi de tavandayken ve bekleme dolunca yukselir, kademe kademe.
	now = now.Add(screen2ScaleHoldUp)
	for i := 0; i < 2*screen2RaiseAfter; i++ {
		good()
	}
	if a.ScalePct() != 75 {
		t.Fatalf("ilk yukselis: %d", a.ScalePct())
	}
	for i := 0; i < 4*screen2RaiseAfter; i++ {
		good()
	}
	if a.ScalePct() != 75 {
		t.Fatalf("bekleme dolmadan ikinci yukselis: %d", a.ScalePct())
	}
	now = now.Add(screen2ScaleHoldUp)
	for i := 0; i < 2*screen2RaiseAfter; i++ {
		good()
	}
	if a.ScalePct() != 100 {
		t.Fatalf("ikinci yukselis: %d", a.ScalePct())
	}
}

// Cozunurluk yukselisi yalniz hat COK rahatken olur (yazma < aralik/4): kare ~2 kat buyuyecek.
func TestAdaptScaleUpNeedsHeadroom(t *testing.T) {
	a := newAdaptCtl(70, 30)
	now := time.Unix(5000, 0)
	for i := 0; i < 4; i++ {
		now = now.Add(100 * time.Millisecond)
		a.observeAt(now, 2*time.Second)
	}
	if a.ScalePct() != 75 {
		t.Fatalf("on kosul: olcek=%d", a.ScalePct())
	}
	iv := time.Second / 30
	for i := 0; i < 400; i++ { // aralik/3: rahat ama "cok rahat" degil
		now = now.Add(time.Second)
		a.observeAt(now, iv/3)
	}
	if a.Quality() != 70 || a.FPS() != 30 || a.ScalePct() != 75 {
		t.Fatalf("yarim rahat hatta: q=%d fps=%d olcek=%d (olcek 75 kalmali)", a.Quality(), a.FPS(), a.ScalePct())
	}
	for i := 0; i < screen2RaiseAfter; i++ {
		now = now.Add(time.Second)
		a.observeAt(now, iv/8)
	}
	if a.ScalePct() != 100 {
		t.Fatalf("cok rahat hatta yukselmedi: %d", a.ScalePct())
	}
}

// Yukseldikten kisa sure sonra yeniden dusulurse bir sonraki yukselis iki kat bekler.
func TestAdaptScaleFlapBackoff(t *testing.T) {
	a := newAdaptCtl(70, 30)
	now := time.Unix(2000, 0)
	down := func() {
		for i := 0; i < 40 && a.ScalePct() == 100; i++ {
			now = now.Add(100 * time.Millisecond)
			a.observeAt(now, 2*time.Second)
		}
	}
	up := func(wait time.Duration) {
		for i := 0; i < 400 && (a.Quality() < 70 || a.FPS() < 30); i++ {
			now = now.Add(20 * time.Millisecond)
			a.observeAt(now, time.Microsecond)
		}
		now = now.Add(wait)
		for i := 0; i < 2*screen2RaiseAfter; i++ {
			now = now.Add(20 * time.Millisecond)
			a.observeAt(now, time.Microsecond)
		}
	}
	down()
	up(screen2ScaleHoldUp)
	if a.ScalePct() != 100 {
		t.Fatalf("yukselmedi: %d", a.ScalePct())
	}
	down() // yukselisten hemen sonra yeniden dusus: salinim
	if a.ScalePct() != 75 {
		t.Fatalf("yeniden dusmedi: %d", a.ScalePct())
	}
	up(screen2ScaleHoldUp)
	if a.ScalePct() != 75 {
		t.Fatalf("salinimdan sonra ayni bekleme ile yukseldi: %d", a.ScalePct())
	}
	up(screen2ScaleHoldUp)
	if a.ScalePct() != 100 {
		t.Fatalf("iki kat bekleme sonunda yukselmedi: %d", a.ScalePct())
	}
	// Durulma geri donusu: hemen tama doner, bir kez true.
	down()
	if !a.RestoreScale(now) || a.ScalePct() != 100 || a.RestoreScale(now) {
		t.Fatalf("RestoreScale: olcek=%d", a.ScalePct())
	}
}

func TestScaledWidth(t *testing.T) {
	for _, c := range []struct{ maxW, srcW, pct, want int }{
		{0, 1920, 100, defaultMaxWidth},
		{0, 1920, 75, defaultMaxWidth * 75 / 100},
		{1920, 1920, 50, 960},
		{1920, 1366, 50, 682}, // kaynak dar: kaynaga gore, cift sayiya yuvarlanir
		{1920, 1366, 75, 1024},
		{400, 300, 50, screen2MinLayerWidth}, // taban
		{2560, 1920, 100, 2560},              // tam olcek: istenen genislige dokunulmaz
	} {
		if got := scaledWidth(c.maxW, c.srcW, c.pct); got != c.want {
			t.Errorf("scaledWidth(%d,%d,%d)=%d, beklenen %d", c.maxW, c.srcW, c.pct, got, c.want)
		}
	}
}

func TestTargetQuality(t *testing.T) {
	a := newAdaptCtl(70, 30)
	a.observeAt(time.Unix(1, 0), 5*time.Second) // uyarlama kaliteyi dusurur
	if a.Quality() >= 70 {
		t.Fatal("on kosul: kalite dusmeliydi")
	}
	if a.TargetQuality(0) != 70 || a.TargetQuality(40) != 40 || a.TargetQuality(90) != 70 {
		t.Fatalf("hedef kalite: %d %d %d", a.TargetQuality(0), a.TargetQuality(40), a.TargetQuality(90))
	}
}

// markSent / takeRefine: yalniz hedefin belirgin altinda JPEG ile giden karolar
// isaretlenir; parca parca alinir; hedef kalitede gonderilince silinir.
func TestRefineMask(t *testing.T) {
	s := newScreen2Session("r", 1, &fakeCap{img: image.NewRGBA(image.Rect(0, 0, 640, 384))}, newGoTileEncoder(),
		func(context.Context, []byte) error { return nil }, screen2Params{FPS: 30, Quality: 70})
	const tx, ty = 10, 6
	all := func() []bool {
		d := make([]bool, tx*ty)
		for i := range d {
			d[i] = true
		}
		return d
	}
	jpeg := func(x, y, w, h int) protocol.Screen2Rect {
		return protocol.Screen2Rect{X: uint16(x), Y: uint16(y), W: uint16(w), H: uint16(h), Enc: protocol.Screen2EncJPEG}
	}
	// Tam kare, kalite 35 (hedef 70): ust yarisi JPEG, alt yarisi PNG.
	wire := []protocol.Screen2Rect{jpeg(0, 0, 640, 192), {X: 0, Y: 192, W: 640, H: 192, Enc: protocol.Screen2EncPNG}}
	s.markSent(s2LayerJob{layer: -1, key: true, tx: tx, ty: ty}, wire, 35, 70)
	if n := s.refinePending(); n != tx*3 {
		t.Fatalf("dusuk karo sayisi %d, beklenen %d (yalniz JPEG satirlari)", n, tx*3)
	}
	// Hedefe yakin kalite (65 > 70-10): isaretlenmez, ustune yazilanlar temizlenir.
	s.markSent(s2LayerJob{layer: -1, dirty: all(), tx: tx, ty: ty}, []protocol.Screen2Rect{jpeg(0, 0, 640, 384)}, 65, 70)
	if n := s.refinePending(); n != 0 {
		t.Fatalf("hedefe yakin kalite isaretlendi: %d", n)
	}
	// Yeniden dusuk: tum ekran. Parca siniri max(32, 60/6) = 32.
	s.markSent(s2LayerJob{layer: -1, dirty: all(), tx: tx, ty: ty}, []protocol.Screen2Rect{jpeg(0, 0, 640, 384)}, 35, 70)
	m := s.takeRefine(-1, tx, ty)
	got := 0
	for _, v := range m {
		if v {
			got++
		}
	}
	if got != screen2RefineMinTiles || s.refinePending() != tx*ty {
		t.Fatalf("parca %d karo (beklenen %d), bekleyen %d (alma silmemeli)", got, screen2RefineMinTiles, s.refinePending())
	}
	// Parca hedef kalitede gonderildi: yalniz o karolar silinir.
	s.markSent(s2LayerJob{layer: -1, dirty: m, tx: tx, ty: ty, refine: true}, []protocol.Screen2Rect{jpeg(0, 0, 640, 192)}, 70, 70)
	if n := s.refinePending(); n != tx*ty-screen2RefineMinTiles {
		t.Fatalf("yenilemeden sonra bekleyen %d", n)
	}
	// Izgara degisti (cozunurluk): eski isaretler gecersiz.
	if s.takeRefine(-1, 5, 3) != nil {
		t.Fatal("farkli izgarada maske dondu")
	}
	s.markSent(s2LayerJob{layer: -1, key: true, tx: 5, ty: 3}, []protocol.Screen2Rect{jpeg(0, 0, 320, 192)}, 70, 70)
	if n := s.refinePending(); n != 0 {
		t.Fatalf("izgara degisince sifirlanmadi: %d", n)
	}
}

// Birlesen islerde yenileme bayragi yalniz ikisi de yenilemeyse korunur.
func TestMergeJobsRefineFlag(t *testing.T) {
	mk := func(refine bool) *s2Job {
		return &s2Job{layers: []s2LayerJob{{layer: 0, dirty: make([]bool, 4), tx: 2, ty: 2, refine: refine}}}
	}
	for _, c := range []struct{ old, nw, want bool }{{true, true, true}, {true, false, false}, {false, true, false}} {
		o, n := mk(c.old), mk(c.nw)
		mergeJobs(o, n)
		if n.layers[0].refine != c.want {
			t.Errorf("eski=%v yeni=%v: %v, beklenen %v", c.old, c.nw, n.layers[0].refine, c.want)
		}
	}
}

func TestSlotIdle(t *testing.T) {
	q := newS2Slot()
	if !q.idle() {
		t.Fatal("bos yuva bosta olmali")
	}
	q.put(&s2Job{})
	if q.idle() {
		t.Fatal("bekleyen is varken bosta")
	}
	if _, ok := q.take(context.Background()); !ok || q.idle() {
		t.Fatal("is islenirken bosta sayildi")
	}
	q.done()
	if !q.idle() {
		t.Fatal("is bitince bosta olmali")
	}
}

func meanAbsErr(a, b *image.RGBA) float64 {
	var sum, n float64
	for y := 0; y < a.Rect.Dy(); y++ {
		ra, rb := a.Pix[y*a.Stride:], b.Pix[y*b.Stride:]
		for x := 0; x < a.Rect.Dx()*4; x++ {
			if x%4 == 3 {
				continue
			}
			d := float64(int(ra[x]) - int(rb[x]))
			if d < 0 {
				d = -d
			}
			sum += d
			n++
		}
	}
	return sum / n
}

// Uctan uca: tikanan hatta hareket kaliteyi ve cozunurlugu dusurur; hareket durunca
// oturum tam cozunurluge doner ve goruntuyu hedef kalitede yeniler.
func TestScreen2SettleRestoresSharpImage(t *testing.T) {
	if testing.Short() {
		t.Skip("zamanlamali test")
	}
	t.Run("katmansiz", func(t *testing.T) {
		settleScenario(t, screen2Params{FPS: 30, Quality: 70, MaxWidth: 640}, 70)
	})
	// Panelin varsayilan kullandigi kip: kalite tavani katman spec'inden gelir.
	t.Run("katmanli", func(t *testing.T) {
		settleScenario(t, screen2Params{FPS: 30, Layers: []protocol.Screen2LayerSpec{{ID: 0, MaxWidth: 640, Quality: 75}}}, 75)
	})
}

func settleScenario(t *testing.T, params screen2Params, targetQ int) {
	const w, h = 640, 384
	rng := rand.New(rand.NewSource(3))
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	noise(src, src.Rect, rng)
	fc := &fakeCap{img: src}
	col := &collector{}
	var slow atomic.Bool
	slow.Store(true)
	send := func(ctx context.Context, b []byte) error {
		if slow.Load() {
			select {
			case <-time.After(120 * time.Millisecond): // tikanan hat
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return col.send(ctx, b)
	}
	s := newScreen2Session("settle", 9, fc, newGoTileEncoder(), send, params)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.run(ctx) }()
	stop := make(chan struct{})
	moved := make(chan struct{})
	go func() {
		defer close(moved)
		r := rand.New(rand.NewSource(4))
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
			fc.mu.Lock()
			noise(fc.img, fc.img.Rect, r) // tum ekran degisir
			fc.mu.Unlock()
		}
	}()
	// Hareket + tikaniklik: kalite tabana iner, cozunurluk duser.
	deadline := time.Now().Add(15 * time.Second)
	for s.ctl.ScalePct() == 100 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if s.ctl.ScalePct() == 100 || s.ctl.Quality() != screen2MinQuality {
		t.Fatalf("tikaniklikta cozunurluk dusmedi: olcek=%d q=%d", s.ctl.ScalePct(), s.ctl.Quality())
	}
	// Hareket durur, hat acilir.
	close(stop)
	<-moved
	slow.Store(false)
	final := image.NewRGBA(src.Rect)
	fc.mu.Lock()
	copy(final.Pix, fc.img.Pix)
	fc.mu.Unlock()
	deadline = time.Now().Add(10 * time.Second)
	settled := func() bool {
		s.statMu.Lock()
		ref := s.stats.Refines
		s.statMu.Unlock()
		return s.ctl.ScalePct() == 100 && ref > 0 && s.refinePending() == 0 && s.canvas.Load() == uint64(w)<<32|uint64(h)
	}
	for !settled() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !settled() {
		t.Fatalf("durulmadi: olcek=%d bekleyen=%d", s.ctl.ScalePct(), s.refinePending())
	}
	time.Sleep(200 * time.Millisecond) // son yenileme karesi yazilsin
	cancel()
	<-done

	// Izleyici tuvali: tam cozunurluklu son anahtar kareden itibaren uygula.
	msgs := col.snapshot()
	startAt := -1
	for i, m := range msgs {
		if m.Keyframe && m.First && int(m.W) == w {
			startAt = i
		}
	}
	if startAt < 0 {
		t.Fatal("tam cozunurlukte anahtar kare yok")
	}
	canvas := image.NewRGBA(src.Rect)
	for _, m := range msgs[startAt:] {
		if int(m.W) != w {
			t.Fatalf("durulduktan sonra dusuk cozunurluklu kare: %d", m.W)
		}
		applyMsg(t, canvas, m)
	}
	// Karsilastirma olcutu: ayni goruntunun dogrudan 35 ve 70 kaliteyle kodlanmis hali.
	ref := func(q int) float64 {
		rects, err := encodeRectsParallel(newGoTileEncoder(), final, splitRect(final.Rect, screen2MaxRectDim), q, 2)
		if err != nil {
			t.Fatal(err)
		}
		c := image.NewRGBA(final.Rect)
		applyMsg(t, c, protocol.Screen2Message{W: w, H: h, Rects: rects})
		return meanAbsErr(c, final)
	}
	low, high, got := ref(screen2MinQuality), ref(targetQ), meanAbsErr(canvas, final)
	if got > (low+high)/2 {
		t.Fatalf("durulan goruntu keskinlesmedi: hata %.2f (kalite 35: %.2f, kalite %d: %.2f)", got, low, targetQ, high)
	}
	t.Logf("ortalama hata: durulan %.2f, kalite %d %.2f, kalite 35 %.2f", got, targetQ, high, low)
}

// Yakalanan goruntunun gercek piksel boyutu ilk karede ve degisince bir kez bildirilir (olceklenmis tuval degil).
func TestScreen2ReportsSourceSize(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 800, 480))
	fill(src, src.Rect, 10, 20, 30)
	fc := &fakeCap{img: src}
	col := &collector{}
	// MaxWidth 400: tuval 400x240 olur; bildirilen boyut yine 800x480 olmali.
	s := newScreen2Session("src", 3, fc, newGoTileEncoder(), col.send, screen2Params{FPS: 30, Quality: 70, MaxWidth: 400})
	type rep struct{ d, w, h int }
	got := make(chan rep, 8)
	s.onSource = func(d, w, h int) { got <- rep{d, w, h} }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.run(ctx) }()
	next := func() rep {
		select {
		case r := <-got:
			return r
		case <-time.After(3 * time.Second):
			t.Fatal("boyut bildirilmedi")
			return rep{}
		}
	}
	if r := next(); r.w != 800 || r.h != 480 {
		t.Fatalf("ilk bildirim: %+v", r)
	}
	waitFor(t, func() bool { return len(col.snapshot()) > 0 })
	if m := col.snapshot()[0]; m.W != 400 {
		t.Fatalf("tuval olceklenmis olmali: %d", m.W)
	}
	// Ayni boyut yeniden bildirilmez; cozunurluk degisince bildirilir.
	select {
	case r := <-got:
		t.Fatalf("degisim yokken bildirim: %+v", r)
	case <-time.After(200 * time.Millisecond):
	}
	fc.mu.Lock()
	fc.img = image.NewRGBA(image.Rect(0, 0, 1024, 600))
	fc.mu.Unlock()
	if r := next(); r.w != 1024 || r.h != 600 {
		t.Fatalf("cozunurluk degisimi: %+v", r)
	}
	cancel()
	<-done
}
