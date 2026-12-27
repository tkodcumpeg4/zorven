package agent

import (
	"time"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Durulma yenilemesi.
//
// Hat tikandiginda uyarlama kaliteyi (ve gerekirse cozunurlugu) dusurur. Eskiden
// hareket bitince ekran o dusuk kaliteli haliyle KALIYORDU: karolar ancak yeniden
// degisirse yenileniyordu (kaydirma bitti, metin bulanik kaldi). Simdi ekran degismeden
// durursa:
//  1. screen2SettleDelay sonra: cozunurluk dusurulmusse tama donulur (sonraki tur tam kare yollar),
//  2. screen2RefineDelay sonra: hedef kalitenin altinda gitmis karolar hedef kalitede yeniden gonderilir.
//
// Yenileme, cozunurluk geri donusunden ERKEN baslar: ucuzdur (yalniz isaretli karolar, parca
// parca) ve okunabilirligi hemen geri getirir; tam kare gerektiren cozunurluk donusu ise kisa
// duraklamalarda (kaydirma aralari) bosuna tetiklenmesin diye daha gec yapilir.
//
// Yenileme PARCA PARCA yapilir (tur basina sinirli karo) ve yalniz gonderici bostayken:
// dar hatta tek buyuk kare yollayip yeni baslayan hareketi geciktirmez. Araya gercek
// degisiklik girerse o one gecer; kalan karolar bir sonraki durulmada yenilenir.
const (
	screen2SettleDelay = 350 * time.Millisecond
	screen2RefineDelay = 150 * time.Millisecond
	// screen2RefineGap: kalite hedefin en az bu kadar altindaysa karo "dusuk" sayilir
	// (birkac puanlik fark icin tum ekrani yeniden gondermeye degmez).
	screen2RefineGap = 10
	// screen2RefineMinTiles / screen2RefineDiv: tur basina yenilenen karo sayisi
	// en az bu kadar, en cok izgaranin 1/screen2RefineDiv'i.
	screen2RefineMinTiles = 32
	screen2RefineDiv      = 6
)

// lowMask, bir katmanda hedef kalitenin altinda gitmis karolar.
type lowMask struct {
	tx, ty int
	low    []bool
	n      int
}

// markSent, gonderilen bir isin karolarini isaretler: isin kapsadigi karolar once
// temizlenir; kalite hedefin belirgin altindaysa JPEG ile giden dikdortgenlerin
// karolari "dusuk" olur (duz renk ve PNG kayipsizdir, yenilenmeleri gerekmez).
func (s *screen2Session) markSent(lj s2LayerJob, wire []protocol.Screen2Rect, q, target int) {
	s.refMu.Lock()
	defer s.refMu.Unlock()
	if s.refLow == nil {
		s.refLow = map[int]*lowMask{}
	}
	m := s.refLow[lj.layer]
	if m == nil || m.tx != lj.tx || m.ty != lj.ty {
		m = &lowMask{tx: lj.tx, ty: lj.ty, low: make([]bool, lj.tx*lj.ty)}
		s.refLow[lj.layer] = m
	}
	set := func(i int, v bool) {
		if i < 0 || i >= len(m.low) || m.low[i] == v {
			return
		}
		m.low[i] = v
		if v {
			m.n++
		} else {
			m.n--
		}
	}
	for i := range m.low {
		if lj.key || (i < len(lj.dirty) && lj.dirty[i]) {
			set(i, false)
		}
	}
	if q > target-screen2RefineGap {
		return
	}
	for _, r := range wire {
		if r.Enc != protocol.Screen2EncJPEG || r.W == 0 || r.H == 0 {
			continue
		}
		x0, y0 := int(r.X)/tileSize, int(r.Y)/tileSize
		x1, y1 := (int(r.X)+int(r.W)-1)/tileSize, (int(r.Y)+int(r.H)-1)/tileSize
		for y := y0; y <= y1 && y < m.ty; y++ {
			for x := x0; x <= x1 && x < m.tx; x++ {
				set(y*m.tx+x, true)
			}
		}
	}
}

// takeRefine, katmanin (tx x ty izgarasinda) yenilenecek karolarindan bir parcayi
// maske olarak doner; yoksa nil. Isaretler burada SILINMEZ: gonderilince markSent siler.
func (s *screen2Session) takeRefine(layer, tx, ty int) []bool {
	s.refMu.Lock()
	defer s.refMu.Unlock()
	m := s.refLow[layer]
	if m == nil || m.n == 0 || m.tx != tx || m.ty != ty {
		return nil
	}
	limit := max(screen2RefineMinTiles, len(m.low)/screen2RefineDiv)
	out := make([]bool, len(m.low))
	n := 0
	for i, v := range m.low {
		if v {
			out[i] = true
			if n++; n >= limit {
				break
			}
		}
	}
	return out
}

// refinePending, yenilenmeyi bekleyen karo sayisi (test/tanilama).
func (s *screen2Session) refinePending() int {
	s.refMu.Lock()
	defer s.refMu.Unlock()
	n := 0
	for _, m := range s.refLow {
		n += m.n
	}
	return n
}

// settle, ekran durulduysa (lastChange'ten beri screen2RefineDelay / screen2SettleDelay gecti) bir adim
// atar ve attiysa true doner: once cozunurlugu tama dondurur (katmanlar tam kare
// ister), sonra gonderici bostaysa dusuk kaliteli karolardan bir parcayi yeniler.
// Yalniz yakalama goroutine'inden cagrilir.
func (s *screen2Session) settle(layers []*layerState, now, lastChange time.Time, slot *s2Slot) bool {
	idle := now.Sub(lastChange)
	if idle < screen2RefineDelay || (s.vid != nil && s.vid.active) {
		return false
	}
	if s.ctl.ScalePct() < 100 {
		// Cozunurluk dusuk: dusuk cozunurluklu karolari yenilemek bosuna (az sonra tam kare gelecek).
		if idle < screen2SettleDelay || !s.ctl.RestoreScale(now) {
			return false
		}
		for _, st := range layers {
			st.needKey = true
		}
		return true
	}
	if !slot.idle() {
		return false
	}
	job := &s2Job{}
	for _, st := range layers {
		if st.prev == nil || st.needKey {
			continue
		}
		w, h := st.prev.Rect.Dx(), st.prev.Rect.Dy()
		tx, ty := (w+tileSize-1)/tileSize, (h+tileSize-1)/tileSize
		mask := s.takeRefine(st.spec.ID, tx, ty)
		if mask == nil {
			continue
		}
		job.layers = append(job.layers, s2LayerJob{
			layer: st.spec.ID, frame: st.prev, dirty: mask, tx: tx, ty: ty,
			quality: st.spec.Quality, refine: true,
		})
	}
	if len(job.layers) == 0 {
		return false
	}
	slot.put(job)
	return true
}

// scaledWidth, dinamik olcek uygulanmis hedef genislik: taban, istenen en buyuk
// genislik (0 => varsayilan) ile kaynak genisliginin asgarisidir (yukari olcekleme yok).
func scaledWidth(maxWidth, srcWidth, pct int) int {
	if maxWidth <= 0 {
		maxWidth = defaultMaxWidth
	}
	if pct >= 100 {
		return maxWidth
	}
	w := min(maxWidth, srcWidth) * pct / 100
	w &^= 1
	return max(w, screen2MinLayerWidth)
}
