package ingress

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/server/tenanthost"
)

// Platform alanindaki kiraci adlarini emekliye ayirma (ZORVEN_TUNNEL_LEGACY_MODE): docs/tunel-alan-adi-gecisi.md bolum 12.

func legacyRouter(t *testing.T, mode tenanthost.LegacyMode, keep time.Time) *Router {
	t.Helper()
	cut := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	eski := tunnelRoute("eski--acme.zorven.app", "t1")
	eski.HostCreatedAt = cut.Add(-24 * time.Hour)
	yeni := tunnelRoute("yeni--acme.zorven.app", "t2")
	yeni.HostCreatedAt = cut.Add(24 * time.Hour)
	bilinmeyen := tunnelRoute("tarihsiz.zorven.app", "t3")
	ozel := tunnelRoute("shop.example.com", "t4")
	ozel.HostCreatedAt = cut.Add(24 * time.Hour)
	r := contentRouter(t, "zorven.dev", eski, yeni, bilinmeyen, ozel)
	r.Hosts.SetLegacy(mode, keep)
	return r
}

func TestLegacyServeIsUnchanged(t *testing.T) {
	r := legacyRouter(t, tenanthost.LegacyServe, time.Time{})
	for _, h := range []string{"eski--acme.zorven.app", "yeni--acme.zorven.app", "yeni--acme.zorven.dev", "tarihsiz.zorven.app"} {
		if _, ok := r.Lookup(h); !ok {
			t.Errorf("serve kipinde %s cozulmeli", h)
		}
		if a, _ := r.Legacy(h); a != tenanthost.LegacyServe {
			t.Errorf("serve kipinde %s icin karar serve olmali", h)
		}
	}
}

func TestLegacyCutsOnlyNewPlatformNames(t *testing.T) {
	cut := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	for _, mode := range []tenanthost.LegacyMode{tenanthost.LegacyRedirect, tenanthost.LegacyOff} {
		r := legacyRouter(t, mode, cut)
		// Yeni adin platform karsiligi cozulmez (HTTP ve ham SNI yolu ayni Lookup'i kullanir).
		for _, h := range []string{"yeni--acme.zorven.app", "YENI--acme.zorven.app:443"} {
			if _, ok := r.Lookup(h); ok {
				t.Errorf("%v: %s cozulmemeli", mode, h)
			}
			if _, ok := r.LookupPath(h, "/api/x"); ok {
				t.Errorf("%v: %s yol aramasiyla da cozulmemeli", mode, h)
			}
			if a, p := r.Legacy(h); a != mode || p != "yeni--acme.zorven.dev" {
				t.Errorf("%v: Legacy(%s) = %v %q", mode, h, a, p)
			}
		}
		// Ayni adin icerik alanindaki karsiligi, muaf eski ad, tarihi bilinmeyen ad, ozel alan adi calisir.
		for _, h := range []string{"yeni--acme.zorven.dev", "eski--acme.zorven.app", "eski--acme.zorven.dev", "tarihsiz.zorven.app", "shop.example.com"} {
			if _, ok := r.Lookup(h); !ok {
				t.Errorf("%v: %s cozulmeli", mode, h)
			}
			if a, _ := r.Legacy(h); a != tenanthost.LegacyServe {
				t.Errorf("%v: %s icin karar serve olmali, %v", mode, h, a)
			}
		}
		// Gunluk anahtari degismez: iki ad ayni ozne.
		if got := r.CanonHost("yeni--acme.zorven.dev"); got != "yeni--acme.zorven.app" {
			t.Errorf("CanonHost: %s", got)
		}
	}
}

func TestLegacyWithoutExemptionCutsOldNamesToo(t *testing.T) {
	r := legacyRouter(t, tenanthost.LegacyOff, time.Time{})
	if _, ok := r.Lookup("eski--acme.zorven.app"); ok {
		t.Error("muafiyet yokken eski ad da cozulmemeli")
	}
	if _, ok := r.Lookup("eski--acme.zorven.dev"); !ok {
		t.Error("icerik alanindaki karsilik calismali")
	}
	if _, ok := r.Lookup("tarihsiz.zorven.app"); !ok {
		t.Error("tarihi bilinmeyen ad kesilmemeli")
	}
}

func TestLegacyHandlerRedirectAndOff(t *testing.T) {
	cut := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

	h := &Handler{Router: legacyRouter(t, tenanthost.LegacyRedirect, cut)}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "https://yeni--acme.zorven.app/hook/a%20b?x=1&y=2", strings.NewReader("govde"))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("308 bekleniyordu (yontem ve govde korunur): %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "https://yeni--acme.zorven.dev/hook/a%20b?x=1&y=2" {
		t.Errorf("Location: %q", loc)
	}
	if rec.Header().Get("X-Robots-Tag") != "noindex" {
		t.Error("yonlendirme noindex tasimali")
	}

	h = &Handler{Router: legacyRouter(t, tenanthost.LegacyOff, cut)}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://yeni--acme.zorven.app/", nil))
	if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
		t.Fatalf("off: 404 bekleniyordu, %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if !strings.Contains(rec.Body.String(), "yeni--acme.zorven.dev") {
		t.Error("off: yanit yeni adresi soylemeli")
	}
}

func TestViaContent(t *testing.T) {
	r := legacyRouter(t, tenanthost.LegacyServe, time.Time{})
	for h, want := range map[string]bool{
		"eski--acme.zorven.dev": true, "ESKI--acme.zorven.dev:443": true,
		"eski--acme.zorven.app": false, "shop.example.com": false, "yok.zorven.dev": false,
	} {
		if got := r.ViaContent(h); got != want {
			t.Errorf("ViaContent(%s) = %v", h, got)
		}
	}
	if (&Router{}).ViaContent("x.zorven.dev") {
		t.Error("esleyicisiz yonlendirici false donmeli")
	}
}

// Muaf kiracinin platform alanindaki adlari kesimden sonra da cozulur; diger kiracilarin eski adlari
// kesim ani (KEEP_UNTIL) gecince yonlendirilir.
func TestLegacyTenantExemptionAndCutover(t *testing.T) {
	cut := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	r := legacyRouter(t, tenanthost.LegacyRedirect, cut)
	// legacyRouter'daki tunel rotalarinin kiracisi tunnelRoute'un verdigidir; eski adin kiracisini muaf yap.
	rt, ok := r.Lookup("eski--acme.zorven.app")
	if !ok || rt.TenantID == "" {
		t.Fatalf("eski ad cozulmeli ve kiracisi olmali: %v %+v", ok, rt)
	}
	// Kesim ani gecmiste: eski adlar da politikaya girer.
	r.Hosts.SetLegacyExemptions(time.Now().Add(-time.Hour), nil)
	if _, ok := r.Lookup("eski--acme.zorven.app"); ok {
		t.Error("kesimden sonra eski ad cozulmemeli")
	}
	if a, p := r.Legacy("eski--acme.zorven.app"); a != tenanthost.LegacyRedirect || p != "eski--acme.zorven.dev" {
		t.Errorf("kesimden sonra eski ad yonlendirilmeli: %v %q", a, p)
	}
	if _, ok := r.Lookup("eski--acme.zorven.dev"); !ok {
		t.Error("icerik alanindaki ad calismaya devam etmeli")
	}
	// Kiraci muaf: o kiracinin adi platform alaninda yeniden cozulur, digerininki cozulmez (eski adin kiracisi
	// ten_t1, yeni adin kiracisi ten_t2).
	for _, c := range []struct{ muaf, cozulen, cozulmeyen string }{
		{rt.TenantID, "eski--acme.zorven.app", "yeni--acme.zorven.app"},
		{"ten_t2", "yeni--acme.zorven.app", "eski--acme.zorven.app"},
	} {
		r.Hosts.SetLegacyExemptions(time.Now().Add(-time.Hour), []string{c.muaf})
		if _, ok := r.Lookup(c.cozulen); !ok {
			t.Errorf("muaf kiraci %s: %s cozulmeli", c.muaf, c.cozulen)
		}
		if a, _ := r.Legacy(c.cozulen); a != tenanthost.LegacyServe {
			t.Errorf("muaf kiraci %s: %s icin karar serve olmali: %v", c.muaf, c.cozulen, a)
		}
		if _, ok := r.Lookup(c.cozulmeyen); ok {
			t.Errorf("muaf kiraci %s: baska kiracinin adi %s cozulmemeli", c.muaf, c.cozulmeyen)
		}
	}
	// Kesim ani gelecekte: eski ad muaf kalir (bugunku davranis).
	r.Hosts.SetLegacyExemptions(time.Now().Add(time.Hour), nil)
	if _, ok := r.Lookup("eski--acme.zorven.app"); !ok {
		t.Error("kesimden once eski ad cozulmeli")
	}
}
