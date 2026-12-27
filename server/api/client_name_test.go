package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Istemci adi "--" iceremez: ad--<slug> ayracini taklit etmeyi engeller (F-15).
func TestCreateClientRejectsDoubleDash(t *testing.T) {
	s := &Server{}
	for _, name := range []string{"x--v1", "--a", "a--"} {
		r := httptest.NewRequest("POST", "/api/v1/clients", strings.NewReader(`{"name":"`+name+`"}`))
		w := httptest.NewRecorder()
		s.createClient(w, r.WithContext(withTenant(r.Context(), "ten_1")))
		if w.Code != http.StatusUnprocessableEntity || errCode(t, w) != "invalid_name" {
			t.Fatalf("%q: %d %s", name, w.Code, w.Body.String())
		}
	}
}

// Ad verilmeden olusturulan istemcinin gecici adi gecerli bir ad olmali ve her seferinde degismeli.
func TestRandomClientNameIsValidAndVaries(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		n, err := randomClientName()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(n, "cihaz-") || len(n) != len("cihaz-")+5 || clientNameProblem(n) != "" {
			t.Fatalf("gecersiz gecici ad: %q", n)
		}
		seen[n] = true
	}
	if len(seen) < 45 {
		t.Fatalf("gecici adlar yeterince degismiyor: %d farkli", len(seen))
	}
}

func TestClientNameProblem(t *testing.T) {
	for name, bad := range map[string]bool{
		"ev-pc": false, "DESKTOP-ABC": false, "": true, "   ": true, "a--b": true,
		strings.Repeat("x", 63): false, strings.Repeat("x", 64): true,
	} {
		if got := clientNameProblem(name) != ""; got != bad {
			t.Errorf("%q: sorunlu=%v, beklenen %v", name, got, bad)
		}
	}
}
