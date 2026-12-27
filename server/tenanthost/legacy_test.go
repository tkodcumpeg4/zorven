package tenanthost

import (
	"testing"
	"time"
)

func TestParseLegacy(t *testing.T) {
	for in, want := range map[string]LegacyMode{"": LegacyServe, "serve": LegacyServe, " Redirect ": LegacyRedirect, "OFF": LegacyOff} {
		got, err := ParseLegacyMode(in)
		if err != nil || got != want {
			t.Errorf("ParseLegacyMode(%q) = %v, %v; beklenen %v", in, got, err, want)
		}
	}
	if _, err := ParseLegacyMode("kapat"); err == nil {
		t.Error("gecersiz kip hata vermeli (sessizce serve sayilmamali)")
	}
	if tm, err := ParseLegacyKeepBefore("2026-12-08"); err != nil || !tm.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("gun bicimi: %v %v", tm, err)
	}
	if tm, err := ParseLegacyKeepBefore("2026-12-08T03:00:00+03:00"); err != nil || !tm.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("RFC3339: %v %v", tm, err)
	}
	if tm, err := ParseLegacyKeepBefore(""); err != nil || !tm.IsZero() {
		t.Errorf("bos = muafiyet yok: %v %v", tm, err)
	}
	if _, err := ParseLegacyKeepBefore("dun"); err == nil {
		t.Error("gecersiz tarih hata vermeli")
	}
}

func TestLegacyAction(t *testing.T) {
	cut := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	old, neu := cut.Add(-time.Hour), cut.Add(time.Hour)
	m, err := New("zorven.app", "zorven.dev")
	if err != nil {
		t.Fatal(err)
	}
	m.Reserved = func(h string) bool { return h == "panel.zorven.app" }

	// Varsayilan (serve): hicbir ad etkilenmez, ikincil adres gosterilir.
	if a, _ := m.LegacyAction("api--acme.zorven.app", neu); a != LegacyServe {
		t.Fatalf("varsayilan serve olmali: %v", a)
	}
	if _, also := m.Display("api--acme.zorven.app"); also != "api--acme.zorven.app" {
		t.Errorf("serve kipinde ikincil adres gosterilmeli: %q", also)
	}

	m.SetLegacy(LegacyRedirect, cut)
	cases := []struct {
		fqdn string
		at   time.Time
		want LegacyMode
		prim string
	}{
		{"api--acme.zorven.app", neu, LegacyRedirect, "api--acme.zorven.dev"}, // yeni ad: emekli
		{"api--acme.zorven.app", cut, LegacyRedirect, "api--acme.zorven.dev"}, // tam sinir: muaf DEGIL
		{"api--acme.zorven.app", old, LegacyServe, ""},                        // eski ad: muaf
		{"api--acme.zorven.app", time.Time{}, LegacyServe, ""},                // bilinmeyen tarih: kesilmez
		{"panel.zorven.app", neu, LegacyServe, ""},                            // platformun kendi hostu
		{"a.b.zorven.app", neu, LegacyServe, ""},                              // cok seviyeli
		{"shop.example.com", neu, LegacyServe, ""},                            // ozel alan adi
		{"api--acme.zorven.dev", neu, LegacyServe, ""},                        // icerik alanindaki ad
	}
	for _, c := range cases {
		a, p := m.LegacyAction(c.fqdn, c.at)
		if a != c.want || p != c.prim {
			t.Errorf("LegacyAction(%s, %s) = %v %q; beklenen %v %q", c.fqdn, c.at.Format(time.RFC3339), a, p, c.want, c.prim)
		}
	}
	// Emeklilikte ikincil adres duyurulmaz; birincil ayni kalir. Ic esleme (Primary) degismez.
	if p, also := m.Display("api--acme.zorven.app"); p != "api--acme.zorven.dev" || also != "" {
		t.Errorf("Display: %q %q", p, also)
	}
	if p, also := m.Primary("api--acme.zorven.app"); p != "api--acme.zorven.dev" || also != "api--acme.zorven.app" {
		t.Errorf("Primary degismemeli: %q %q", p, also)
	}

	// Muafiyet kaldirilinca eski adlar da kesilir; bilinmeyen tarih yine kesilmez.
	m.SetLegacy(LegacyOff, time.Time{})
	if a, p := m.LegacyAction("api--acme.zorven.app", old); a != LegacyOff || p != "api--acme.zorven.dev" {
		t.Errorf("muafiyetsiz off: %v %q", a, p)
	}
	if a, _ := m.LegacyAction("api--acme.zorven.app", time.Time{}); a != LegacyServe {
		t.Errorf("bilinmeyen tarih kesilmemeli: %v", a)
	}

	// nil esleyici guvenli.
	var nilM *Mapper
	nilM.SetLegacy(LegacyOff, time.Time{})
	if a, _ := nilM.LegacyAction("x.zorven.app", neu); a != LegacyServe {
		t.Error("nil esleyici serve donmeli")
	}
}

// Iki istisna: muaf kiracinin adlari kesimden sonra da sunulur; keepBefore muafiyeti keepUntil aninda biter
// (duyurulan kesim gunu sunucu yeniden baslatilmadan uygulanir).
func TestLegacyExemptions(t *testing.T) {
	m, err := New("zorven.app", "zorven.dev")
	if err != nil {
		t.Fatal(err)
	}
	cut := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	until := time.Date(2027, 1, 5, 7, 0, 0, 0, time.UTC)
	old, neu := cut.Add(-48*time.Hour), cut.Add(48*time.Hour)
	clock := until.Add(-time.Minute)
	m.now = func() time.Time { return clock }
	m.SetLegacy(LegacyRedirect, cut)
	m.SetLegacyExemptions(until, []string{"ten_muaf"})
	if u, n := m.LegacyExemptions(); !u.Equal(until) || n != 1 {
		t.Fatalf("istisnalar: %v %d", u, n)
	}
	const host, prim = "api--acme.zorven.app", "api--acme.zorven.dev"
	// Kesimden once: eski ad muaf, yeni ad yonlendirilir; muaf kiracinin YENI adi da sunulur.
	if a, _ := m.LegacyActionFor(host, old, "ten_x"); a != LegacyServe {
		t.Errorf("kesimden once eski ad sunulmali: %v", a)
	}
	if a, p := m.LegacyActionFor(host, neu, "ten_x"); a != LegacyRedirect || p != prim {
		t.Errorf("kesimden once yeni ad yonlendirilmeli: %v %q", a, p)
	}
	if a, _ := m.LegacyActionFor(host, neu, "ten_muaf"); a != LegacyServe {
		t.Errorf("muaf kiracinin adi her zaman sunulmali: %v", a)
	}
	// Kesim ani ve sonrasi: eski ad da yonlendirilir; muaf kiraci ve tarihi bilinmeyen ad sunulmaya devam eder.
	for _, at := range []time.Time{until, until.Add(24 * time.Hour)} {
		clock = at
		if a, p := m.LegacyActionFor(host, old, "ten_x"); a != LegacyRedirect || p != prim {
			t.Errorf("%s: eski ad yonlendirilmeli: %v %q", at.Format(time.RFC3339), a, p)
		}
		if a, _ := m.LegacyActionFor(host, old, "ten_muaf"); a != LegacyServe {
			t.Errorf("%s: muaf kiracinin eski adi sunulmali: %v", at.Format(time.RFC3339), a)
		}
		if a, _ := m.LegacyActionFor(host, time.Time{}, "ten_x"); a != LegacyServe {
			t.Errorf("%s: tarihi bilinmeyen ad sunulmali: %v", at.Format(time.RFC3339), a)
		}
		// Kiraci bilinmiyorsa (bos) kiraci istisnasi uygulanmaz.
		if a, _ := m.LegacyAction(host, old); a != LegacyRedirect {
			t.Errorf("%s: kiracisiz karar yonlendirme olmali: %v", at.Format(time.RFC3339), a)
		}
	}
	// keepUntil sifir: muafiyet suresiz (onceki davranis).
	m.SetLegacyExemptions(time.Time{}, nil)
	clock = until.Add(1000 * time.Hour)
	if a, _ := m.LegacyActionFor(host, old, "ten_muaf"); a != LegacyServe {
		t.Errorf("keepUntil yokken eski ad muaf kalmali: %v", a)
	}
	if a, _ := m.LegacyActionFor(host, neu, "ten_muaf"); a != LegacyRedirect {
		t.Errorf("istisna kaldirilinca kiraci muaf olmamali: %v", a)
	}
}

func TestParseLegacyExemptions(t *testing.T) {
	if tm, err := ParseLegacyKeepUntil("2027-01-05T10:00:00+03:00"); err != nil || !tm.Equal(time.Date(2027, 1, 5, 7, 0, 0, 0, time.UTC)) {
		t.Errorf("keep until: %v %v", tm, err)
	}
	if tm, err := ParseLegacyKeepUntil(""); err != nil || !tm.IsZero() {
		t.Errorf("bos = suresiz: %v %v", tm, err)
	}
	if _, err := ParseLegacyKeepUntil("yarin"); err == nil {
		t.Error("gecersiz tarih hata vermeli")
	}
	if got, err := ParseLegacyKeepTenants(" ten_a , ten_b "); err != nil || len(got) != 2 || got[0] != "ten_a" || got[1] != "ten_b" {
		t.Errorf("kiraci listesi: %v %v", got, err)
	}
	if got, err := ParseLegacyKeepTenants("  "); err != nil || got != nil {
		t.Errorf("bos liste: %v %v", got, err)
	}
	for _, bad := range []string{"ten_a,,ten_b", "ten_a,", "ten a"} {
		if _, err := ParseLegacyKeepTenants(bad); err == nil {
			t.Errorf("%q hata vermeli", bad)
		}
	}
}
