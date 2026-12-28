package main

import "testing"

// Tepsideki "Cikis" uygulamayi gercekten kapatmali: Wails Quit'i de
// OnBeforeClose'a sorar, "tepsiye gizle" acikken cikis iptal olmamali.
func TestBeforeClose(t *testing.T) {
	for _, c := range []struct {
		ad                   string
		tray, hide, quitting bool
		want                 bool
	}{
		{"pencere kapatildi, tepsiye iner", true, true, false, true},
		{"tepsiden cikis, kapanir", true, true, true, false},
		{"gizleme kapali, kapanir", true, false, false, false},
		{"tepsi yok, kapanir", false, true, false, false},
	} {
		a := &App{cfg: defaultConfig()}
		a.cfg.HideToTray = c.hide
		a.quitting.Store(c.quitting)
		n := 0
		if got := a.beforeClose(c.tray, func() { n++ }); got != c.want || (n == 1) != c.want {
			t.Errorf("%s: %v (tepsi cagrisi %d)", c.ad, got, n)
		}
	}
}
