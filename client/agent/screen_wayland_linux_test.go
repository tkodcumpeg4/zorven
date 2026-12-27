//go:build linux

package agent

import "testing"

func TestWaylandSessionAndBlocker(t *testing.T) {
	cases := []struct {
		st, wd string
		want   bool
	}{
		{"wayland", "wayland-0", true},
		{"wayland", "", true},
		{"", "wayland-0", true}, // XDG_SESSION_TYPE bos ama Wayland soketi var
		{"Wayland", "", true},
		{"x11", "", false},
		{"", "", false},
		{"tty", "", false},
	}
	for _, c := range cases {
		t.Setenv("XDG_SESSION_TYPE", c.st)
		t.Setenv("WAYLAND_DISPLAY", c.wd)
		if got := waylandSession(); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
	yes, no := func() bool { return true }, func() bool { return false }
	// XWayland (DISPLAY) olsa da Wayland oturumu Mutter yoksa engellenir; X11 oturumu hic engellenmez.
	if !waylandBlocked(true, no) || waylandBlocked(true, yes) || waylandBlocked(false, no) {
		t.Error("waylandBlocked")
	}
}

func TestMutterKeysymAndButtons(t *testing.T) {
	if s, ok := mutterKeysym("a", "KeyA", false); !ok || s != 'a' {
		t.Errorf("a: %x %v", s, ok)
	}
	// Kisayolda fiziksel tus esas alinir (Ctrl+C: Key "c" olsa da Code'dan).
	if s, ok := mutterKeysym("c", "KeyC", true); !ok || s == 0 {
		t.Errorf("ctrl+c: %x %v", s, ok)
	}
	if s, ok := mutterKeysym("Enter", "Enter", false); !ok || s != 0xff0d {
		t.Errorf("enter: %x %v", s, ok)
	}
	if _, ok := mutterKeysym("", "", false); ok {
		t.Error("bos tus cozulmemeli")
	}
	if mutterButton(0) != evBtnLeft || mutterButton(1) != evBtnMiddle || mutterButton(2) != evBtnRight || mutterButton(3) != evBtnSide || mutterButton(4) != evBtnExtra {
		t.Error("dugme eslemesi")
	}
}
