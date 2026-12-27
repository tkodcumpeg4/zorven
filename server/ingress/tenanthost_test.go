package ingress

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
)

// Kiraci icerik alani (ZORVEN_TUNNEL_DOMAIN) yonlendirme testleri: docs/tunel-alan-adi-gecisi.md.

func contentRouter(t *testing.T, content string, routes ...store.HostRoute) *Router {
	t.Helper()
	st := &fakeStore{routes: routes}
	r := NewRouter(st)
	if content != "" {
		m, err := tenanthost.New("zorven.app", content)
		if err != nil {
			t.Fatal(err)
		}
		m.Reserved = func(h string) bool { return h == "panel.zorven.app" || h == "special.zorven.app" }
		r.Hosts = m
	}
	if err := r.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	return r
}

func tunnelRoute(fqdn, tun string) store.HostRoute {
	return store.HostRoute{FQDN: fqdn, TenantID: "ten_" + tun, TunnelID: tun, ClientID: "cli_" + tun, Target: "http://localhost:1", Enabled: true}
}

// Ozellik kapaliyken icerik alani adlari ASLA cozulmez; platform adlari aynen calisir.
func TestContentDomainOffIsIdentical(t *testing.T) {
	r := contentRouter(t, "", tunnelRoute("api--acme.zorven.app", "t1"), tunnelRoute("kisa.zorven.app", "t2"))
	for _, h := range []string{"api--acme.zorven.dev", "kisa.zorven.dev", "kisa.zorven.dev:443"} {
		if _, ok := r.Lookup(h); ok {
			t.Errorf("kapaliyken %s cozulmemeli", h)
		}
	}
	for _, h := range []string{"api--acme.zorven.app", "KISA.zorven.app:8443"} {
		if _, ok := r.Lookup(h); !ok {
			t.Errorf("platform adi %s cozulmeli", h)
		}
	}
	if got := r.CanonHost("kisa.zorven.dev"); got != "kisa.zorven.dev" {
		t.Errorf("kapaliyken CanonHost degismemeli: %s", got)
	}
}

// Acikken her iki ad AYNI rotayi verir (kapsamli ad tek etiket, "--" iceren dahil).
func TestContentDomainBothNamesSameRoute(t *testing.T) {
	r := contentRouter(t, "zorven.dev", tunnelRoute("api--acme.zorven.app", "t1"), tunnelRoute("kisa.zorven.app", "t2"))
	for _, c := range []struct{ a, b, tun string }{
		{"api--acme.zorven.app", "api--acme.zorven.dev", "t1"},
		{"kisa.zorven.app", "Kisa.Zorven.Dev:8443", "t2"},
	} {
		ra, oka := r.Lookup(c.a)
		rb, okb := r.Lookup(c.b)
		if !oka || !okb || ra.TunnelID != c.tun || rb.TunnelID != c.tun || ra.TenantID != rb.TenantID {
			t.Errorf("%s ve %s ayni rotaya (%s) cozulmeli: %v %v %+v %+v", c.a, c.b, c.tun, oka, okb, ra, rb)
		}
	}
	if got := r.CanonHost("kisa.zorven.dev"); got != "kisa.zorven.app" {
		t.Errorf("CanonHost: %s", got)
	}
	// rotasi olmayan ad iki alanda da bulunamaz; cok seviyeli ve apex cozulmez
	for _, h := range []string{"yok.zorven.dev", "a.b.zorven.dev", "zorven.dev", "kisa.zorven.dev.evil.com"} {
		if _, ok := r.Lookup(h); ok {
			t.Errorf("%s cozulmemeli", h)
		}
	}
	// farkli bir alan adi (ucuncu) esleme almaz
	if _, ok := r.Lookup("kisa.zorven.net"); ok {
		t.Error("ucuncu alan adi cozulmemeli")
	}
}

// Rezerve etiketler (statik liste + platform hostlari) iki alanda da kiraci icerigine cozulmez, ayni adda
// eski bir kiraci kaydi olsa bile.
func TestContentDomainReservedLabels404(t *testing.T) {
	var rts []store.HostRoute
	for i, l := range []string{"www", "panel", "app", "api", "mail", "tunnel", "access", "hosting", "edge1", "status", "cname", "special", "door4"} {
		rts = append(rts, tunnelRoute(l+".zorven.app", "r"+string(rune('a'+i))))
	}
	r := contentRouter(t, "zorven.dev", rts...)
	for _, rt := range rts {
		label := strings.TrimSuffix(rt.FQDN, ".zorven.app")
		if _, ok := r.Lookup(label + ".zorven.dev"); ok {
			t.Errorf("rezerve %s.zorven.dev cozulmemeli", label)
		}
	}
}

func TestContentDomainPathRulesFollowAlias(t *testing.T) {
	def := tunnelRoute("kisa.zorven.app", "t1")
	pr := tunnelRoute("kisa.zorven.app", "t9")
	pr.PathPrefix = "/api"
	st := &pathFake{fakeStore: fakeStore{routes: []store.HostRoute{def}}, paths: []store.HostRoute{pr}}
	r := NewRouter(st)
	r.Hosts, _ = tenanthost.New("zorven.app", "zorven.dev")
	if err := r.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"kisa.zorven.app", "kisa.zorven.dev"} {
		if rt, ok := r.LookupPath(h, "/api/x"); !ok || rt.TunnelID != "t9" {
			t.Errorf("%s /api -> t9 olmali: %+v", h, rt)
		}
		if rt, ok := r.LookupPath(h, "/"); !ok || rt.TunnelID != "t1" {
			t.Errorf("%s / -> t1 olmali: %+v", h, rt)
		}
	}
}

type pathFake struct {
	fakeStore
	paths []store.HostRoute
}

func (p *pathFake) ListPathRouteEntries(context.Context) ([]store.HostRoute, error) {
	return p.paths, nil
}

// Cerez Domain= ile icerik alanina (ya da ust alanina) yazilamaz; kendi tam hostu icin korunur.
func TestSanitizeSetCookieContentDomain(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a=b; Domain=zorven.dev; Path=/", "a=b; Path=/"},
		{"a=b; Domain=.zorven.dev; Secure", "a=b; Secure"},
		{"a=b; Domain=zorven.app; Path=/", "a=b; Path=/"},
		{"a=b; Domain=kisa.zorven.dev; Path=/", "a=b; Domain=kisa.zorven.dev; Path=/"},
		{"a=b; Domain=musteri.com", "a=b; Domain=musteri.com"},
		{"a=b; Path=/", "a=b; Path=/"},
	}
	for _, c := range cases {
		if got := sanitizeSetCookie(c.in, "zorven.app", "zorven.dev"); got != c.want {
			t.Errorf("sanitize(%q) = %q, istenen %q", c.in, got, c.want)
		}
	}
	// icerik alani verilmezse (kapali) eski davranis: zorven.dev korunur
	if got := sanitizeSetCookie("a=b; Domain=zorven.dev", "zorven.app"); got != "a=b; Domain=zorven.dev" {
		t.Errorf("kapaliyken degismemeli: %q", got)
	}
}

// Ucretsiz katman uyari ara sayfasi icerik alanindaki adlarda da gosterilir; kapaliyken gosterilmez.
func TestInterstitialContentDomain(t *testing.T) {
	route := store.HostRoute{Plan: store.PlanFree, Proto: store.ProtoHTTP}
	mk := func(host string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "https://"+host+"/", nil)
		r.Host = host
		r.Header.Set("Accept", "text/html")
		return r
	}
	on := &Handler{PlatformDomain: "zorven.app", Router: contentRouter(t, "zorven.dev")}
	off := &Handler{PlatformDomain: "zorven.app", Router: contentRouter(t, "")}
	if !on.shouldShowInterstitial(route, mk("x.zorven.dev")) || !on.shouldShowInterstitial(route, mk("x.zorven.app")) {
		t.Error("acikken iki alanda da ara sayfa gosterilmeli")
	}
	if off.shouldShowInterstitial(route, mk("x.zorven.dev")) {
		t.Error("kapaliyken icerik alani adlari eski davranista (gosterilmez)")
	}
	if on.shouldShowInterstitial(route, mk("musteri.com")) {
		t.Error("ozel alan adinda gosterilmemeli")
	}
}

// Birincil adres: acikken icerik alani, kapaliyken saklanan ad.
func TestHandlerPrimaryHost(t *testing.T) {
	r := contentRouter(t, "zorven.dev")
	h := &Handler{Router: r}
	if got := h.hostsPrimary("ssh--acme.zorven.app"); got != "ssh--acme.zorven.dev" {
		t.Errorf("birincil: %s", got)
	}
	if got := (&Handler{Router: contentRouter(t, "")}).hostsPrimary("ssh--acme.zorven.app"); got != "ssh--acme.zorven.app" {
		t.Errorf("kapaliyken degismemeli: %s", got)
	}
}

// Kapi (door--) adlari tek etiket oldugundan icerik alaninda da calisir.
func TestContentDomainDoorNames(t *testing.T) {
	door := tunnelRoute("door--ssh--acme.zorven.app", "td")
	door.Door = &store.DoorRoute{}
	st := &fakeStore{doors: []store.HostRoute{door}}
	r := NewRouter(st)
	r.Hosts, _ = tenanthost.New("zorven.app", "zorven.dev")
	if err := r.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"door--ssh--acme.zorven.app", "door--ssh--acme.zorven.dev"} {
		if rt, ok := r.Lookup(h); !ok || rt.Door == nil {
			t.Errorf("%s kapi rotasina cozulmeli", h)
		}
	}
}

// Gunluk, yakalama ve kotuye kullanim bildirimi ayni ad anahtarini kullanir: iki alan adi tek ozne.
func TestHandlerCanonHostAggregates(t *testing.T) {
	h := &Handler{Router: contentRouter(t, "zorven.dev", tunnelRoute("kisa.zorven.app", "t1"))}
	a, b := h.canonHost("kisa.zorven.app"), h.canonHost("KISA.zorven.dev:443")
	if a != "kisa.zorven.app" || a != b {
		t.Errorf("iki ad ayni ozneye eslesmeli: %q %q", a, b)
	}
	if got := (&Handler{}).canonHost("X.Zorven.App:1"); got != "x.zorven.app" {
		t.Errorf("Router yokken normalize: %q", got)
	}
}

// Host'a bagli policy ve trafik tablolari icerik alani adinda da uygulanir (ayni kurallar, ayni sayaclar).
func TestContentDomainPolicyFollowsAlias(t *testing.T) {
	st := &policyStore{}
	st.routes = []store.HostRoute{tunnelRoute("kisa.zorven.app", "t1"), tunnelRoute("baska.zorven.app", "t2")}
	st.proutes = []store.PolicyRoute{{Host: "kisa.zorven.app", TunnelID: "t1", Policy: denyPolicy("pol_k", "/")}}
	r := NewRouter(st)
	r.Hosts, _ = tenanthost.New("zorven.app", "zorven.dev")
	if err := r.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"kisa.zorven.app", "kisa.zorven.dev"} {
		req := httptest.NewRequest("GET", "https://"+host+"/", nil)
		if out := r.evaluatePolicies(host, req, "1.1.1.1", "t1", false); out.denyStatus != 403 {
			t.Errorf("%s icin policy uygulanmali: %+v", host, out)
		}
	}
	req := httptest.NewRequest("GET", "https://baska.zorven.dev/", nil)
	if out := r.evaluatePolicies("baska.zorven.dev", req, "1.1.1.1", "t2", false); out.terminal() {
		t.Errorf("baska ad policy almamali: %+v", out)
	}
}

// Ziyaretci/kapi/parola/bot cerezleri HOST'a ozeldir (__Host-/Domain yok): hicbir kaynak dosya http.Cookie'ye Domain
// atamamali; aksi halde icerik alani (ya da platform alani) ust alan kapsamli cerez yazilabilirdi.
func TestNoCookieDomainScopeInSources(t *testing.T) {
	for _, dir := range []string{".", "../visitorauth", "../botguard", "../door"} {
		ents, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			for i, ln := range strings.Split(string(b), "\n") {
				tl := strings.TrimSpace(ln)
				if strings.HasPrefix(tl, "Domain:") || strings.Contains(tl, ".Domain =") {
					t.Errorf("%s/%s:%d cerez Domain atamasi: %s", dir, e.Name(), i+1, tl)
				}
			}
		}
	}
}

// Kotuye kullanim bildirimi: iki adda yapilan bildirim AYNI ozneye (saklanan ad) baglanir; ayni ziyaretci ikinci
// adla tekrar bildirince "zaten alindi" sayilir.
func TestAbuseReportMapsBothNamesToSameSubject(t *testing.T) {
	fa := &fakeAbuse{}
	h := &Handler{AbuseReports: fa, PlatformDomain: "zorven.app", Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Router: contentRouter(t, "zorven.dev", tunnelRoute("evil--x.zorven.app", "t1"))}
	form := url.Values{"category": {"phishing"}, "detail": {"sahte"}}
	if w := postReport(h, "evil--x.zorven.dev", "203.0.113.7", form, nil); w.Code != 200 || len(fa.reps) != 1 {
		t.Fatalf("kod %d, rapor %d", w.Code, len(fa.reps))
	}
	if fa.reps[0].FQDN != "evil--x.zorven.app" {
		t.Fatalf("icerik alani adindaki bildirim saklanan adla kaydedilmeli: %s", fa.reps[0].FQDN)
	}
	postReport(h, "evil--x.zorven.app", "203.0.113.7", form, nil)
	if len(fa.reps) != 1 {
		t.Fatalf("ayni ozne icin ikinci bildirim tekrar kaydedilmemeli: %d", len(fa.reps))
	}
}
