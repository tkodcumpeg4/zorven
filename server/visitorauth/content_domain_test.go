package visitorauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Kiraci icerik alani (ZORVEN_TUNNEL_DOMAIN): ziyaretci OAuth'u icerik alanindaki tunel adinda da calisir; saglayiciya
// kayitli redirect_uri HEP sabit kontrol host'udur (yeni redirect URI kaydi GEREKMEZ), oturum cerezi host'a ozeldir.
func TestContentDomainHostUsesFixedCallback(t *testing.T) {
	m := testManager()
	for _, host := range []string{"kisa.zorven.dev", "api--acme.zorven.dev", "kisa.zorven.app"} {
		r := httptest.NewRequest("GET", "https://"+host+"/_zva/start?p=google&rd=/x", nil)
		w := httptest.NewRecorder()
		m.handleStart(w, r)
		loc := w.Header().Get("Location")
		if w.Code != http.StatusFound || !strings.Contains(loc, "redirect_uri=https%3A%2F%2Fapp.example.com%2F_zva%2Fcallback") {
			t.Errorf("%s: redirect_uri sabit kontrol host'u olmali: %d %q", host, w.Code, loc)
		}
	}
}

func TestContentDomainSessionCookieIsHostOnly(t *testing.T) {
	m := testManager()
	host := "kisa.zorven.dev"
	grant := m.signToken(purposeGrant, grantClaims{Email: "a@b.com", Host: host, RD: "/x", Exp: time.Now().Add(time.Minute).Unix()})
	r := httptest.NewRequest("GET", "https://"+host+"/_zva/finish?g="+grant, nil)
	w := httptest.NewRecorder()
	m.handleFinish(w, r)
	if w.Code != http.StatusFound {
		t.Fatalf("302 beklenir: %d", w.Code)
	}
	var seen bool
	for _, c := range w.Result().Cookies() {
		if c.Name != sessionCookie {
			continue
		}
		seen = true
		if c.Domain != "" || !c.Secure || !c.HttpOnly || c.Path != "/" {
			t.Errorf("cerez host'a ozel (Domain yok), Secure+HttpOnly olmali: %+v", c)
		}
	}
	if !seen {
		t.Fatal("oturum cerezi yazilmali")
	}
	// platform alanindaki ayni etiket icin verilen grant icerik alani host'unda KULLANILAMAZ (cerez host'a bagli)
	g2 := m.signToken(purposeGrant, grantClaims{Email: "a@b.com", Host: "kisa.zorven.app", RD: "/", Exp: time.Now().Add(time.Minute).Unix()})
	r2 := httptest.NewRequest("GET", "https://"+host+"/_zva/finish?g="+g2, nil)
	w2 := httptest.NewRecorder()
	m.handleFinish(w2, r2)
	if w2.Code == http.StatusFound {
		t.Fatal("baska host icin uretilen grant bu host'ta cerez yazmamali")
	}
}
