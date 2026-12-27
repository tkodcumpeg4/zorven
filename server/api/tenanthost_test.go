package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
)

// Kiraci icerik alani (ZORVEN_TUNNEL_DOMAIN) API testleri: docs/tunel-alan-adi-gecisi.md.

func contentMapper(t *testing.T) *tenanthost.Mapper {
	t.Helper()
	m, err := tenanthost.New("zorven.app", "zorven.dev")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

type hostJSON map[string]any

func decodeHost(t *testing.T, w *httptest.ResponseRecorder) hostJSON {
	t.Helper()
	var out hostJSON
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("json: %v %s", err, w.Body.String())
	}
	return out
}

// Ozellik KAPALI: yanit bicimi bugunkuyle ayni (yeni alan yok), saklanan ad platform alani altinda.
func TestTenantHostOffGoldenResponses(t *testing.T) {
	s, st := hostServer()
	w := hostCreate(s, `{"name":"api"}`, false)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	h := decodeHost(t, w)
	if h["fqdn"] != "api--acme.zorven.app" {
		t.Errorf("fqdn: %v", h["fqdn"])
	}
	for _, k := range []string{"primary_fqdn", "also_fqdn"} {
		if _, ok := h[k]; ok {
			t.Errorf("kapaliyken %s alani olmamali", k)
		}
	}
	if len(st.added) != 1 {
		t.Fatal("ad eklenmedi")
	}
}

// Ozellik ACIK: depoda yine platform adi (kararli anahtar); birincil/ikincil alanlar eklenir.
func TestTenantHostOnCreateResponses(t *testing.T) {
	s, st := hostServer()
	s.TenantHosts = contentMapper(t)
	for body, want := range map[string][2]string{
		`{"name":"api"}`:                 {"api--acme.zorven.app", "api--acme.zorven.dev"},
		`{"name":"kisa","kind":"short"}`: {"kisa.zorven.app", "kisa.zorven.dev"},
	} {
		st.taken = map[string]bool{}
		st.added = nil
		w := hostCreate(s, body, false)
		if w.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
		h := decodeHost(t, w)
		if h["fqdn"] != want[0] || h["primary_fqdn"] != want[1] || h["also_fqdn"] != want[0] {
			t.Errorf("%s: %v", body, h)
		}
		if st.added[0].FQDN != want[0] {
			t.Errorf("depoda platform adi saklanmali: %s", st.added[0].FQDN)
		}
	}
	// rezerve etiketli kisa ad zaten reddedilir; ozel alan adi donusturulmez
	h := store.Hostname{FQDN: "musteri.com"}
	s.decorateHostname(&h)
	if h.PrimaryFQDN != "" {
		t.Error("ozel alan adi donusturulmemeli")
	}
}

// Birincil adres ajana ve dis alanlara gider; rezerve etiketli adda platform adi kalir.
func TestTenantHostPublicFQDN(t *testing.T) {
	s := &Server{PlatformDomain: "zorven.app"}
	if got := s.publicFQDN("a--b.zorven.app"); got != "a--b.zorven.app" {
		t.Errorf("kapali: %s", got)
	}
	s.TenantHosts = contentMapper(t)
	for in, want := range map[string]string{
		"a--b.zorven.app": "a--b.zorven.dev",
		"musteri.com":     "musteri.com",
		"www.zorven.app":  "www.zorven.app",
	} {
		if got := s.publicFQDN(in); got != want {
			t.Errorf("publicFQDN(%s) = %s, istenen %s", in, got, want)
		}
	}
}

// Ozel alan adi olarak icerik alani adi eklenemez (panel alan adlari gibi).
func TestCustomHostnameRejectsContentDomain(t *testing.T) {
	s, _ := hostServer()
	s.TenantHosts = contentMapper(t)
	for _, fq := range []string{"x.zorven.dev", "zorven.dev", "a.b.zorven.dev", "X.ZORVEN.DEV."} {
		r := httptest.NewRequest("POST", "/api/v1/hostnames/custom", strings.NewReader(`{"fqdn":"`+fq+`"}`))
		w := httptest.NewRecorder()
		s.createCustomHostname(w, r.WithContext(withTenant(r.Context(), "ten_1")))
		if w.Code != http.StatusUnprocessableEntity || errCode(t, w) != "invalid_domain" {
			t.Errorf("%s: %d %s", fq, w.Code, w.Body.String())
		}
	}
}

// Kapi (door) gosterimi: birincil adres icerik alani, ikincil platform alani; kapaliyken alan yok.
func TestDoorViewPrimary(t *testing.T) {
	s := &Server{PlatformDomain: "zorven.app", Store: &doorViewStore{}}
	r := httptest.NewRequest("GET", "/", nil)
	d := store.TunnelDoor{Host: "door--ssh--acme.zorven.app"}
	v, err := s.doorView(r, "ten_1", store.Tunnel{ID: "tun_1"}, d)
	if err != nil {
		t.Fatal(err)
	}
	if v["host"] != "door--ssh--acme.zorven.app" || v["url"] != "https://door--ssh--acme.zorven.app/" {
		t.Errorf("kapali: %v", v)
	}
	if _, ok := v["also_host"]; ok {
		t.Error("kapaliyken also_host olmamali")
	}
	s.TenantHosts = contentMapper(t)
	v, _ = s.doorView(r, "ten_1", store.Tunnel{ID: "tun_1"}, d)
	if v["host"] != "door--ssh--acme.zorven.dev" || v["also_host"] != "door--ssh--acme.zorven.app" || v["url"] != "https://door--ssh--acme.zorven.dev/" {
		t.Errorf("acik: %v", v)
	}
}

type doorViewStore struct{ store.Store }

func (doorViewStore) ListHostnamesByTunnel(context.Context, string, string) ([]store.Hostname, error) {
	return nil, nil
}
func (doorViewStore) GetTunnelAccessPolicy(context.Context, string, string) (store.TunnelAccessPolicy, error) {
	return store.TunnelAccessPolicy{}, nil
}

func TestAuthConfigTunnelDomain(t *testing.T) {
	s := &Server{PlatformDomain: "zorven.app"}
	get := func() map[string]any {
		w := httptest.NewRecorder()
		s.authConfig(w, httptest.NewRequest("GET", "/api/v1/auth/config", nil))
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if _, ok := get()["tunnel_domain"]; ok {
		t.Error("kapaliyken tunnel_domain olmamali")
	}
	s.TenantHosts = contentMapper(t)
	if get()["tunnel_domain"] != "zorven.dev" {
		t.Error("acikken tunnel_domain donmeli")
	}
}
