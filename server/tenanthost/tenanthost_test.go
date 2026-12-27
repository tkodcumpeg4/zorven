package tenanthost

import "testing"

func TestNewValidation(t *testing.T) {
	if m, err := New("zorven.app", ""); m != nil || err != nil {
		t.Fatalf("bos = kapali: %v %v", m, err)
	}
	if m, err := New("zorven.app", " .Zorven.DEV. "); err != nil || m.Content() != "zorven.dev" || m.Platform() != "zorven.app" {
		t.Fatalf("normalize: %+v %v", m, err)
	}
	for _, bad := range []string{"zorven.app", "x.zorven.app", "app", "zorven.dev/x", "zorven.dev:443", "*.zorven.dev", "a b.dev", "-x.dev"} {
		if m, err := New("zorven.app", bad); err == nil || m != nil {
			t.Errorf("%q reddedilmeli", bad)
		}
	}
	// ust alan adi (platform, icerik alaninin alt alani) da reddedilir
	if _, err := New("app.zorven.dev", "zorven.dev"); err == nil {
		t.Error("platform icerik alaninin alt alani ise reddedilmeli")
	}
	if _, err := New("", "zorven.dev"); err == nil {
		t.Error("platform alan adi yokken reddedilmeli")
	}
	var nilm *Mapper
	if nilm.Enabled() || nilm.Content() != "" || nilm.Platform() != "" || nilm.IsContentHost("a.zorven.dev") {
		t.Error("nil esleyici kapali sayilmali")
	}
	if p, a := nilm.Primary("x.zorven.app"); p != "x.zorven.app" || a != "" {
		t.Errorf("nil Primary: %s %s", p, a)
	}
	if _, ok := nilm.ToPlatform("x.zorven.dev"); ok {
		t.Error("nil ToPlatform")
	}
}

func TestToPlatformAndPrimary(t *testing.T) {
	m, _ := New("zorven.app", "zorven.dev")
	m.Reserved = func(h string) bool { return h == "ozel.zorven.app" }
	for in, want := range map[string]string{
		"kisa.zorven.dev":           "kisa.zorven.app",
		"api--acme.zorven.dev":      "api--acme.zorven.app",
		"door--ssh--a.zorven.dev":   "door--ssh--a.zorven.app",
		"pv-x-app--acme.zorven.dev": "pv-x-app--acme.zorven.app",
	} {
		if got, ok := m.ToPlatform(in); !ok || got != want {
			t.Errorf("ToPlatform(%s) = %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"zorven.dev", "a.b.zorven.dev", "kisa.zorven.app", "kisa.example.com", "www.zorven.dev", "panel.zorven.dev",
		"api.zorven.dev", "mail.zorven.dev", "edge1.zorven.dev", "edge-eu.zorven.dev", "status.zorven.dev", "tunnel.zorven.dev", "access.zorven.dev",
		"hosting.zorven.dev", "cname.zorven.dev", "ozel.zorven.dev", "ns1.zorven.dev", ".zorven.dev", "x.zorven.dev.evil.com"} {
		if got, ok := m.ToPlatform(in); ok {
			t.Errorf("ToPlatform(%s) = %q: cozulmemeli", in, got)
		}
	}
	// Primary
	if p, a := m.Primary("kisa.zorven.app"); p != "kisa.zorven.dev" || a != "kisa.zorven.app" {
		t.Errorf("Primary: %s %s", p, a)
	}
	for _, in := range []string{"musteri.com", "a.b.zorven.app", "www.zorven.app", "ozel.zorven.app"} {
		if p, a := m.Primary(in); p != in || a != "" {
			t.Errorf("Primary(%s) degismemeli: %s %s", in, p, a)
		}
	}
	if !m.IsContentHost("anything.zorven.dev") || m.IsContentHost("zorven.dev") || m.IsContentHost("x.zorven.app") {
		t.Error("IsContentHost")
	}
}

// Etiket kurali: rezerve liste, platform hostlari ile (Reserved) tutarli.
func TestReservedLabel(t *testing.T) {
	m, _ := New("zorven.app", "zorven.dev")
	for _, l := range []string{"www", "panel", "mail", "api", "app", "admin", "login", "status", "docs", "smtp", "ns1", "edge", "edge2"} {
		if !m.ReservedLabel(l) {
			t.Errorf("%s rezerve olmali", l)
		}
	}
	for _, l := range []string{"kisa", "api--acme", "pv-x-y", "nsx-long"} {
		if m.ReservedLabel(l) {
			t.Errorf("%s rezerve olmamali", l)
		}
	}
}

func TestBuildReport(t *testing.T) {
	m, _ := New("zorven.app", "zorven.dev")
	names := []Entry{
		{FQDN: "shop.zorven.app", Type: "global", Tenant: "acme"},
		{FQDN: "ok.zorven.app", Type: "global", Tenant: "acme"},
		{FQDN: "api--acme.zorven.app", Type: "scoped", Tenant: "acme"},
		{FQDN: "edge9.zorven.app", Type: "legacy", Tenant: "x"},
		{FQDN: "musteri.com", Type: "custom"},
	}
	rep := m.BuildReport(names)
	if len(rep.Reserved) != 1 || rep.Reserved[0].FQDN != "edge9.zorven.app" || rep.Checked != 4 {
		t.Errorf("rezerve/denetlenen: %+v", rep)
	}
}
