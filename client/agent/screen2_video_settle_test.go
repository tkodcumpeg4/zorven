package agent

import (
	"image"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Patlama durum makinesi: degisimden sonra araliklari acilan sabit sayida tekrar; yeni degisim bastan kurar.
func TestSettleBurstSchedule(t *testing.T) {
	var b settleBurst
	now := time.Unix(100, 0)
	if b.pending() || b.due(now) {
		t.Fatal("kurulmamis patlama tekrar istememeli")
	}
	b.arm(now)
	got := 0
	var gaps []time.Duration
	last := now
	for i := 0; i < 400 && b.pending(); i++ { // 5 ms'lik turlar
		now = now.Add(5 * time.Millisecond)
		if b.due(now) {
			got++
			gaps = append(gaps, now.Sub(last))
			last = now
		}
	}
	if got != len(videoSettleIntervals) || b.pending() {
		t.Fatalf("tekrar sayisi %d, beklenen %d", got, len(videoSettleIntervals))
	}
	for i, g := range gaps {
		if g < videoSettleIntervals[i] || g > videoSettleIntervals[i]+5*time.Millisecond {
			t.Fatalf("tekrar %d araligi %v, beklenen ~%v", i, g, videoSettleIntervals[i])
		}
		if i > 0 && g < gaps[i-1] {
			t.Fatalf("araliklar acilmali: %v", gaps)
		}
	}
	if b.due(now.Add(time.Hour)) {
		t.Fatal("patlama bitince tekrar olmamali")
	}
	// Yeni degisim patlamayi bastan kurar; cancel bitirir.
	b.arm(now)
	if !b.pending() {
		t.Fatal("yeniden kurulmadi")
	}
	b.cancel()
	if b.pending() || b.due(now.Add(time.Second)) {
		t.Fatal("iptal edilen patlama tekrar istememeli")
	}
}

// Video aktifken durgun turlar (idle) son kareyi patlama takvimine gore yeniden kodlamaya koyar;
// degisen kare patlamayi yeniden kurar; videodan cikis iptal eder.
func TestVideoIdleReencodesLastFrame(t *testing.T) {
	s := &screen2Session{ctl: newAdaptCtl(70, 30)}
	v := newVideoCtl(s)
	on := protocol.Screen2VideoOn // tercih "video": otomatik karar yok, hep video
	v.pref.Store(&on)
	fr := image.NewRGBA(image.Rect(0, 0, 640, 360))
	now := time.Now()
	if act := v.frame(fr, 0.8, now); act != vidSkip || !v.active {
		t.Fatalf("video kipine girilmedi: %v aktif=%v", act, v.active)
	}
	take := func() *vidJob {
		v.qmu.Lock()
		defer v.qmu.Unlock()
		j := v.pending
		v.pending = nil
		return j
	}
	if take() == nil {
		t.Fatal("degisen kare kodlamaya konmali")
	}
	if !v.settlePending() {
		t.Fatal("degisimden sonra patlama kurulmali")
	}
	// Ilk aralik dolmadan durgun tur: tekrar yok.
	if v.idle(now.Add(10 * time.Millisecond)); take() != nil {
		t.Fatal("aralik dolmadan tekrar kodlandi")
	}
	n := 0
	tt := now
	for i := 0; i < 400 && v.settlePending(); i++ {
		tt = tt.Add(5 * time.Millisecond)
		if act := v.idle(tt); act != vidSkip {
			t.Fatalf("durgun tur video kipinde vidSkip donmeli: %v", act)
		}
		if j := take(); j != nil {
			n++
			if j.frame != fr || j.w != 640 || j.ts != tt.Sub(v.startAt) {
				t.Fatalf("tekrar karesi son kare olmali, zaman damgasi ilerlemeli: %+v", j)
			}
		}
	}
	if n != len(videoSettleIntervals) {
		t.Fatalf("tekrar sayisi %d, beklenen %d", n, len(videoSettleIntervals))
	}
	// Patlama bitti: durgun turlar artik bir sey kodlatmaz.
	if v.idle(tt.Add(100 * time.Millisecond)); take() != nil {
		t.Fatal("patlama bitince tekrar kodlandi")
	}
	// Yeni degisim patlamayi yeniden kurar; degisimsiz kare (oran 0) kurmaz.
	v.frame(fr, 0.5, tt.Add(200*time.Millisecond))
	take()
	if !v.settlePending() {
		t.Fatal("yeni degisim patlamayi kurmali")
	}
	v.leave()
	if v.settlePending() || v.last != nil {
		t.Fatal("videodan cikinca patlama iptal olmali")
	}
}
