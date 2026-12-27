//go:build linux

package agent

import (
	"errors"

	"github.com/tkodcumpeg4/zorven/client/i18n"
)

// platSessionBlocker, ekran paylasiminin bu oturumda calisamayacagini onceden bildirir.
// Wayland oturumunda yakalama yalniz GNOME (Mutter ekran yayini + gst pipewiresrc) ile calisir; XWayland olsa da
// X11 yakalama yerel Wayland pencerelerini gormez ve portal ekran goruntusu her karede bildirim uretir. Bu yuzden
// desteklenmeyen Wayland masaustlerinde siyah kare ya da bildirim yagmuru yerine acik hata doner.
func platSessionBlocker() error {
	if waylandBlocked(waylandSession(), mutterAvailable) {
		return errors.New(i18n.T("scr.err.wayland"))
	}
	// GNOME kilit ekranindayken oturum acilamaz: siyah kare ya da teknik hata yerine nedenini soyle.
	if waylandSession() && mutterLocked() {
		return errMutterLocked
	}
	return nil
}

// waylandBlocked: Wayland oturumu ve Mutter arka ucu yok.
func waylandBlocked(wayland bool, mutterOK func() bool) bool {
	return wayland && !mutterOK()
}
