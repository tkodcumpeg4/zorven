//go:build linux

package agent

import (
	"errors"
	"image"
	"os"
	"strings"

	"github.com/kbinani/screenshot"
)

// Linux ekran yakalama.
//   - X11 oturumu: kbinani/screenshot (xgb + MIT-SHM).
//   - Wayland + GNOME: Mutter ScreenCast akisi (capture_mutter_linux.go): surekli PipeWire akisi, bildirim yok.
//   - Diger Wayland masaustleri: DESTEKLENMEZ (platSessionBlocker acik hata doner).
//
// kbinani kutuphanesi Wayland oturumunda HER KARE icin masaustu portalinin Screenshot cagrisini yapar; GNOME her
// cagride "ekran goruntusu alindi" bildirimi gosterir (ve dosya kaydedebilir). Bu yuzden Wayland oturumunda
// kutuphanenin Capture yolu ASLA cagrilmaz (2026-12-02 hata bildirimi).

// waylandSession: oturum Wayland mi (XWayland olsa bile).
func waylandSession() bool {
	return strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || os.Getenv("WAYLAND_DISPLAY") != ""
}

var errWaylandCapture = errors.New("Wayland oturumunda ekran yakalama yalniz GNOME (Mutter) ile desteklenir")

func platNumDisplays() int {
	if waylandSession() {
		if mutterAvailable() {
			return mutter.numDisplays()
		}
		return 0
	}
	return screenshot.NumActiveDisplays()
}

func platBounds(d int) image.Rectangle {
	if waylandSession() {
		if mutterAvailable() {
			return mutter.bounds(d)
		}
		return image.Rectangle{}
	}
	return screenshot.GetDisplayBounds(d)
}

// platMethod, yakalama yontemi adi (canli olcum panelinde gosterilir).
func platMethod() string {
	if waylandSession() {
		return "mutter-pipewire"
	}
	return "kbinani"
}

// linuxCapturer: Wayland'de Mutter akisi, X11'de kbinani. Close, Mutter oturumunu hemen birakir.
type linuxCapturer struct{ goCapturer }

func (linuxCapturer) Close() error {
	if waylandSession() {
		mutter.stop()
	}
	return nil
}

// newPlatCapturer, oturum icin yakalayici olusturur.
func newPlatCapturer() Capturer { return linuxCapturer{} }

func platCapture(d int) (*image.RGBA, error) {
	if waylandSession() {
		if !mutterAvailable() {
			return nil, errWaylandCapture
		}
		return mutter.capture(d)
	}
	return screenshot.CaptureRect(screenshot.GetDisplayBounds(d))
}
