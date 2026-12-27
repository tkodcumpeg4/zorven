// Package telemetry, istemcinin YALNIZ IZINLE gonderdigi kimliksiz kullanim ve cokme raporunun bicimi.
//
// Raporda kurulum, cihaz, hesap ya da oturum kimligi YOKTUR; istek de jetonsuz gonderilir. Tekil kurulum
// sayisi, istemcinin kendi soyledigi "bugun ilk", "bu ay ilk", "yeni kurulum" bayraklariyla bulunur.
// Donanim yalniz kaba kovalar halinde gider. Istemci ve sunucu ayni denetimi (Validate) kullanir.
package telemetry

import (
	"errors"
	"regexp"
	"slices"
)

const (
	FormatVersion = 1
	Path          = "/api/v1/telemetry"
	MaxBody       = 16 << 10
	MaxFrames     = 40
	MaxCrashes    = 3
	MaxCount      = 10000 // tek raporda bir sayacin tavani (uydurma buyuk sayilar toplamlari bozmasin)
)

// Level, kullanicinin sectigi duzey. Unset: henuz sorulmadi; hicbir sey toplanmaz ve gonderilmez.
type Level string

const (
	Unset Level = ""
	Off   Level = "off"
	Crash Level = "crash" // yalniz cokme raporu
	All   Level = "all"   // cokme + gunluk etkinlik + sayaclar + donanim kovalari
)

// ParseLevel, metni duzeye cevirir (on = all).
func ParseLevel(s string) (Level, error) {
	switch s {
	case "":
		return Unset, nil
	case "off":
		return Off, nil
	case "crash":
		return Crash, nil
	case "on", "all":
		return All, nil
	}
	return Unset, errors.New("telemetry: off, crash ya da all olmali")
}

// Counters, gonderilebilen sayaclarin TAM listesi. Yeni sayac once buraya eklenir; listede olmayan reddedilir.
var Counters = []string{
	"start",             // istemci acilisi
	"connect_ok",        // sunucuya baglanti kuruldu
	"connect_fail",      // baglanti denemesi basarisiz
	"reconnect",         // kopan baglanti yeniden kuruldu
	"local_unreachable", // yerel servise ulasilamadi
	"update_ok",         // guncelleme uygulandi
	"update_fail",       // guncelleme basarisiz
	"settings_open",     // ayarlar ekrani acildi
	"doctor_run",        // zorven doctor
	"share_open",        // paylasim acildi
	"screen_session",    // ekran oturumu
	"terminal_session",  // uzak terminal oturumu
}

// Report, POST Path govdesi.
type Report struct {
	V       int    `json:"v"`
	App     string `json:"app"`     // cli | desktop | service
	Version string `json:"version"` // "0.5.3"
	OS      string `json:"os"`      // windows | linux | darwin
	Arch    string `json:"arch"`    // amd64 | arm64 | arm
	// Asagidakiler yalniz All duzeyinde doludur.
	Daily    bool           `json:"daily,omitempty"` // gunluk etkinlik raporu (gunde en cok bir)
	Month    bool           `json:"month,omitempty"` // bu ayin ilk raporu
	New      bool           `json:"new,omitempty"`   // kurulumun ilk raporu
	Threads  string         `json:"threads,omitempty"`
	Memory   string         `json:"memory,omitempty"`
	Counters map[string]int `json:"counters,omitempty"`
	Crashes  []CrashReport  `json:"crashes,omitempty"`
}

// CrashReport, bir cokmenin adresten arindirilmis izi. Panik iletisi BILEREK yoktur: yol, ad ya da gizli
// deger icerebilir. Frames: "paket.Fonksiyon dosya.go:123" (dizin yok).
type CrashReport struct {
	Version string   `json:"version"` // cokmenin oldugu surum
	Kind    string   `json:"kind"`    // panic | fatal
	Frames  []string `json:"frames"`
}

var (
	versionRe = regexp.MustCompile(`^(dev|\d{1,3}\.\d{1,3}\.\d{1,3})$`)
	frameRe   = regexp.MustCompile(`^[A-Za-z0-9_.()*/\-\[\]·]{1,200} [A-Za-z0-9_.\-]{1,80}\.(go|s):\d{1,6}$`)
	oses      = []string{"windows", "linux", "darwin"}
	archs     = []string{"amd64", "arm64", "arm"}
	apps      = []string{"cli", "desktop", "service"}
	threads   = []string{"1-2", "3-4", "5-8", "9-16", "17+"}
	memories  = []string{"<4", "4-8", "8-16", "16-32", "32+"}
)

// ThreadsBucket / MemoryBucket, donanimi parmak izi cikarmayacak kadar kaba kovaya koyar (bilinmiyorsa "").
func ThreadsBucket(n int) string {
	switch {
	case n <= 0:
		return ""
	case n <= 2:
		return "1-2"
	case n <= 4:
		return "3-4"
	case n <= 8:
		return "5-8"
	case n <= 16:
		return "9-16"
	}
	return "17+"
}

// MemoryBucket: GB kovasi. Uretici "8 GB" makine 7,7 GB bildirir; sinirlar bu yuzden %6 asagidadir.
func MemoryBucket(mb uint64) string {
	switch {
	case mb == 0:
		return ""
	case mb < 3850:
		return "<4"
	case mb < 7700:
		return "4-8"
	case mb < 15400:
		return "8-16"
	case mb < 30800:
		return "16-32"
	}
	return "32+"
}

// ValidFrame, cerceve satirinin yalniz fonksiyon adi ve dosya ADI tasidigini denetler.
func ValidFrame(s string) bool { return frameRe.MatchString(s) }

var errInvalid = errors.New("telemetry: gecersiz rapor")

// Validate, raporu izin listelerine gore denetler. Serbest metin tasiyan hicbir alan yoktur.
func (r Report) Validate() error {
	opt := func(l []string, v string) bool { return v == "" || slices.Contains(l, v) }
	if r.V != FormatVersion || !slices.Contains(apps, r.App) || !versionRe.MatchString(r.Version) ||
		!slices.Contains(oses, r.OS) || !slices.Contains(archs, r.Arch) || !opt(threads, r.Threads) || !opt(memories, r.Memory) {
		return errInvalid
	}
	if !r.Daily && (r.Month || r.New || r.Threads != "" || r.Memory != "" || len(r.Counters) > 0) {
		return errInvalid
	}
	for k, n := range r.Counters {
		if !slices.Contains(Counters, k) || n < 1 || n > MaxCount {
			return errInvalid
		}
	}
	if len(r.Crashes) > MaxCrashes || (!r.Daily && len(r.Crashes) == 0) {
		return errInvalid
	}
	for _, c := range r.Crashes {
		if !versionRe.MatchString(c.Version) || (c.Kind != "panic" && c.Kind != "fatal") || len(c.Frames) == 0 || len(c.Frames) > MaxFrames {
			return errInvalid
		}
		for _, f := range c.Frames {
			if !ValidFrame(f) {
				return errInvalid
			}
		}
	}
	return nil
}
