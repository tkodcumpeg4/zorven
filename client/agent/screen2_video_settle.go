package agent

import "time"

// Video kipinde durulma patlamasi.
//
// Ekran degisimi durunca kodlayiciya yeni kare gitmezdi (kirli bolge ipucu veren yakalayicilarda: Windows DXGI);
// hareket sirasinda dusuk bit butcesiyle kodlanan son kare, karoya donulene kadar (videoExitAfter, 2 sn) ekranda
// oyle kalirdi. H.264 kodlayicisi ayni kareyi yeniden alinca yalniz farki (yani kalan bozulmayi) kodlar: birkac
// tekrar goruntuyu ucuza netlestirir. Bu yuzden degisim durunca son kare, araliklari acilan kisa bir patlamayla
// yeniden kodlatilir; patlama bitince bir sey gonderilmez.
//
// Ipucu vermeyen yakalayicilarda (her turda tam kare gelen yol) kareler zaten her turda kodlayiciya gider;
// bu patlama orada devreye girmez.
var videoSettleIntervals = [...]time.Duration{
	40 * time.Millisecond, 60 * time.Millisecond, 90 * time.Millisecond,
	130 * time.Millisecond, 180 * time.Millisecond, 250 * time.Millisecond,
}

// settleBurst, patlamanin durum makinesi (zaman disaridan verilir; yalniz yakalama goroutine'i kullanir).
type settleBurst struct {
	left int       // kalan tekrar sayisi
	at   time.Time // son karenin (degisim ya da tekrar) zamani
}

// arm, ekran degisti: patlama bastan kurulur.
func (b *settleBurst) arm(now time.Time) {
	b.left, b.at = len(videoSettleIntervals), now
}

// cancel, patlamayi bitirir (videodan cikis).
func (b *settleBurst) cancel() { b.left = 0 }

// pending, bekleyen tekrar var mi (yakalama dongusu bosta yavaslamasin).
func (b *settleBurst) pending() bool { return b.left > 0 }

// due, siradaki tekrarin zamani geldiyse true doner ve patlamayi ilerletir.
func (b *settleBurst) due(now time.Time) bool {
	if b.left <= 0 {
		return false
	}
	if now.Sub(b.at) < videoSettleIntervals[len(videoSettleIntervals)-b.left] {
		return false
	}
	b.left--
	b.at = now
	return true
}
