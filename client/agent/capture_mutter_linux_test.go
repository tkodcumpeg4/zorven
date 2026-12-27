//go:build linux

package agent

import (
	"errors"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestParseMutterMonitors(t *testing.T) {
	mode := func(id string, w, h int32, cur bool) []any {
		p := map[string]dbus.Variant{}
		if cur {
			p["is-current"] = dbus.MakeVariant(true)
		}
		return []any{id, w, h, 60.0, 1.0, []float64{1, 2}, p}
	}
	mon := func(conn string, modes ...[]any) []any {
		ms := make([]any, len(modes))
		for i := range modes {
			ms[i] = modes[i]
		}
		return []any{[]any{conn, "v", "p", "s"}, ms, map[string]dbus.Variant{}}
	}
	lm := func(x, y int32, scale float64, tr uint32, primary bool, conn string) []any {
		return []any{x, y, scale, tr, primary, []any{[]any{conn, "v", "p", "s"}}, map[string]dbus.Variant{}}
	}
	body := []any{uint32(1),
		[]any{mon("HDMI-1", mode("a", 1920, 1080, true), mode("b", 1280, 720, false)), mon("eDP-1", mode("c", 2560, 1600, true)), mon("DP-3", mode("d", 1080, 1920, false))},
		[]any{lm(1280, 0, 1, 1, false, "HDMI-1"), lm(0, 0, 2, 0, true, "eDP-1")},
		map[string]dbus.Variant{}}
	got := parseMutterMonitors(body)
	// Birincil once; HDMI 90 derece donuk: en/boy yer degistirir. Etkin kipi olmayan DP-3 listede yok.
	if len(got) != 2 || got[0].connector != "eDP-1" || got[0].rect != image.Rect(0, 0, 2560, 1600) ||
		got[1].connector != "HDMI-1" || got[1].rect != image.Rect(1280, 0, 1280+1080, 1920) {
		t.Errorf("%+v", got)
	}
	if parseMutterMonitors(nil) != nil || parseMutterMonitors([]any{uint32(1), 5, "x", nil}) != nil {
		t.Error("bozuk govde bos donmeli")
	}
}

// TestMutterLive: GERCEK GNOME Wayland oturumunda yakalar (ust cubukta kisa sure paylasim gostergesi cikar).
// Yalniz ZV_MUTTER_LIVE=1 iken calisir. Girdi GONDERMEZ.
func TestMutterLive(t *testing.T) {
	if os.Getenv("ZV_MUTTER_LIVE") != "1" {
		t.Skip("ZV_MUTTER_LIVE=1 degil")
	}
	if !waylandSession() || !mutterAvailable() {
		t.Skip("GNOME Wayland + gst pipewiresrc yok")
	}
	if mutterLocked() {
		// Kilit ekraninda Mutter oturum actirmaz: engel acik ve yerellestirilmis hatayla donmeli.
		if err := platSessionBlocker(); err != errMutterLocked {
			t.Fatalf("kilitliyken engel: %v", err)
		}
		if _, err := platCapture(0); err != errMutterLocked {
			t.Fatalf("kilitliyken yakalama: %v", err)
		}
		t.Skip("ekran kilitli: yakalama denenemedi (engel dogru calisiyor)")
	}
	defer mutter.stop()
	n := platNumDisplays()
	if n < 1 {
		t.Fatalf("monitor yok")
	}
	for d := 0; d < n; d++ {
		t.Logf("monitor %d: %v", d, platBounds(d))
	}
	t0 := time.Now()
	img, err := platCapture(0)
	if err != nil {
		t.Fatalf("ilk kare: %v", err)
	}
	first := time.Since(t0)
	b := platBounds(0)
	if img.Bounds().Dx() != b.Dx() || img.Bounds().Dy() != b.Dy() {
		t.Errorf("boyut: %v beklenen %v", img.Bounds(), b)
	}
	nonzero := 0
	for i := 0; i < len(img.Pix); i += 4001 {
		if img.Pix[i] != 0 {
			nonzero++
		}
	}
	if nonzero == 0 {
		t.Error("kare tamamen siyah")
	}
	t1 := time.Now()
	for i := 0; i < 20; i++ {
		if _, err := platCapture(0); err != nil {
			t.Fatalf("kare %d: %v", i, err)
		}
	}
	// Girdi yolu: GERCEK hareket/tus uretmeyen cagrilarla (0 adim tekerlek, 0 goreli hareket) Mutter'in cagrilari
	// kabul ettigi dogrulanir (imza ve oturum). Fare ve klavye OYNATILMAZ.
	if err := mutter.notify("NotifyPointerMotionRelative", 0.0, 0.0); err != nil {
		t.Errorf("NotifyPointerMotionRelative: %v", err)
	}
	// 0 adimli tekerlek Mutter'da gecersizdir: bu ozel hata, cagrinin isleyiciye ulastigini gosterir (hareket olmaz).
	if err := mutter.notify("NotifyPointerAxisDiscrete", mutterAxisV, int32(0)); err == nil || !strings.Contains(err.Error(), "steps") {
		t.Errorf("NotifyPointerAxisDiscrete(0): %v", err)
	}
	// Yanlis imza gercekten hata veriyor mu (yukaridaki basari anlamli olsun).
	if err := mutter.notify("NotifyPointerButton", "yanlis-tip"); err == nil {
		t.Error("yanlis imzali cagri hata vermeliydi")
	}
	t.Logf("ilk kare %v, sonraki 20 kare %v (kare basi %v), siyah olmayan ornek %d", first.Round(time.Millisecond), time.Since(t1).Round(time.Millisecond), (time.Since(t1) / 20).Round(time.Microsecond), nonzero)
}

func TestMutterStartErr(t *testing.T) {
	if mutterStartErr("x", nil) != nil {
		t.Error("nil")
	}
	if err := mutterStartErr("RemoteDesktop.CreateSession", errors.New("Session creation inhibited")); err != errMutterLocked {
		t.Errorf("kilit: %v", err)
	}
	if err := mutterStartErr("Session.Start", errors.New("baska hata")); err == errMutterLocked || !strings.Contains(err.Error(), "Session.Start: baska hata") {
		t.Errorf("diger: %v", err)
	}
}
