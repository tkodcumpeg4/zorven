package i18n

// v3ScreenMessages: 0.3.0 uzak ekran metinleri.
var v3ScreenMessages = map[string][4]string{
	"scr.err.wayland": {
		"Wayland oturumu algılandı: ekran paylaşımı Wayland'de yalnız GNOME masaüstünde çalışır ve GStreamer PipeWire eklentisini gerektirir (gstreamer1.0-pipewire). Bu masaüstünde X11 (Xorg) oturumuyla giriş yapın",
		"A Wayland session was detected: on Wayland, screen sharing works only on the GNOME desktop and needs the GStreamer PipeWire plugin (gstreamer1.0-pipewire). On this desktop, sign in with an X11 (Xorg) session",
		"",
		""},
	"scr.err.wayland_locked": {
		"Ekran kilitli: GNOME, Wayland oturumunda kilit ekranındayken ekran paylaşımına izin vermez. Cihazda kilidi açın ya da X11 (Xorg) oturumu kullanın",
		"The screen is locked: on a Wayland session GNOME does not allow screen sharing while the lock screen is shown. Unlock the device or use an X11 (Xorg) session",
		"",
		""},
	"scr.err.capture": {
		"ekran yakalanamadı: %s",
		"screen capture failed: %s",
		"", ""},
	"scr.err.capture_gave_up": {
		"ekran yakalanamadı (yeniden denemeler tükendi): %s",
		"screen capture failed (retries exhausted): %s",
		"", ""},
	"scr.err.encode": {
		"kare kodlanamadı: %s",
		"could not encode the frame: %s",
		"", ""},
}

func init() {
	for k, v := range v3ScreenMessages {
		messages[k] = v
	}
}
