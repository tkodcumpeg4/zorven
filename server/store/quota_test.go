package store

import (
	"testing"
	"time"
)

func TestQuotaPeriod(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		name, anchor, now, key, end string
	}{
		{"capa 31, Ocak donemi Subat 28'de biter", "2026-01-31T10:00:00Z", "2027-02-27T12:00:00Z", "2027-01-31", "2027-02-28"},
		{"capa 31, Subat 28'de yeni donem", "2026-01-31T10:00:00Z", "2027-02-28T00:00:00Z", "2027-02-28", "2027-03-31"},
		{"capa 31, artik yilda 29", "2026-01-31T10:00:00Z", "2028-02-29T00:00:00Z", "2028-02-29", "2028-03-31"},
		{"capa 31, artik yilda 28'i hala onceki donem", "2026-01-31T10:00:00Z", "2028-02-28T23:59:59Z", "2028-01-31", "2028-02-29"},
		{"capa 31, Nisan 30", "2026-01-31T10:00:00Z", "2027-04-30T00:00:00Z", "2027-04-30", "2027-05-31"},
		{"capa 31, Nisan 29 hala Mart 31 donemi", "2026-01-31T10:00:00Z", "2027-04-29T23:59:59Z", "2027-03-31", "2027-04-30"},
		{"capa 29, Subat (artik degil)", "2026-03-29T00:00:00Z", "2027-02-28T05:00:00Z", "2027-02-28", "2027-03-29"},
		{"capa 29, Subat (artik)", "2026-03-29T00:00:00Z", "2028-02-29T05:00:00Z", "2028-02-29", "2028-03-29"},
		{"capa 30, Subat", "2026-04-30T00:00:00Z", "2027-03-01T00:00:00Z", "2027-02-28", "2027-03-30"},
		{"capa gunu bugun: baslangic bugun", "2027-01-15T23:59:00Z", "2027-01-15T00:00:00Z", "2027-01-15", "2027-02-15"},
		{"capa saati 23:59 onemsiz", "2026-06-15T23:59:59Z", "2027-03-15T00:00:01Z", "2027-03-15", "2027-04-15"},
		{"yil donumu", "2026-05-20T08:00:00Z", "2027-01-05T00:00:00Z", "2026-12-20", "2027-01-20"},
		{"yil donumu, capa 1", "2026-05-01T08:00:00Z", "2026-12-31T23:59:59Z", "2026-12-01", "2027-01-01"},
		{"sinirdan hemen once", "2026-10-10T08:00:00Z", "2027-01-09T23:59:59.999999999Z", "2026-12-10", "2027-01-10"},
		{"tam sinirda start dahil", "2026-10-10T08:00:00Z", "2027-01-10T00:00:00Z", "2027-01-10", "2027-02-10"},
		{"UTC disi saat dilimi: capa gunu UTC'ye gore", "2026-10-11T01:00:00+03:00", "2027-01-10T12:00:00Z", "2027-01-10", "2027-02-10"},
		{"UTC disi now", "2026-10-10T08:00:00Z", "2027-01-10T02:00:00+03:00", "2026-12-10", "2027-01-10"},
		{"sifir capa ayin 1'i", "0001-01-01T00:00:00Z", "2027-03-17T00:00:00Z", "2027-03-01", "2027-04-01"},
	} {
		key, start, end := QuotaPeriod(at(c.anchor), at(c.now))
		if key != c.key || start.Format(quotaKeyLayout) != c.key || end.Format(quotaKeyLayout) != c.end {
			t.Errorf("%s: key=%s start=%v end=%v, %s..%s beklenir", c.name, key, start, end, c.key, c.end)
		}
		if n := at(c.now); n.Before(start) || !n.Before(end) || start.Location() != time.UTC || start.Hour() != 0 || end.Hour() != 0 {
			t.Errorf("%s: now [start,end) icinde ve UTC gece yarisi olmali: %v %v", c.name, start, end)
		}
	}
}

// Her capa gunu icin uc yil boyunca donemler bosluksuz ve ortusmesiz art arda gelir.
func TestQuotaPeriodContiguous(t *testing.T) {
	for day := 1; day <= 31; day++ {
		anchor := time.Date(2026, 1, day, 12, 0, 0, 0, time.UTC)
		_, start, end := QuotaPeriod(anchor, anchor)
		for i := 0; i < 36; i++ {
			k2, s2, e2 := QuotaPeriod(anchor, end)
			pk, ps, pe, ok := ResolveQuotaPeriod(QuotaPeriodPrevious, anchor, end)
			if !s2.Equal(end) || !e2.After(s2) || !ok || !ps.Equal(start) || !pe.Equal(end) || pk != start.Format(quotaKeyLayout) || k2 == pk {
				t.Fatalf("gun %d: %v..%v sonrasi %v..%v (onceki %v..%v)", day, start, end, s2, e2, ps, pe)
			}
			if d := e2.Sub(s2); d < 28*24*time.Hour || d > 31*24*time.Hour {
				t.Fatalf("gun %d: donem uzunlugu %v", day, d)
			}
			start, end = s2, e2
		}
	}
}

func TestResolveQuotaPeriod(t *testing.T) {
	anchor, now := time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	for sel, want := range map[string][3]string{
		"":         {"2026-12-15", "2026-12-15", "2027-01-15"},
		"current":  {"2026-12-15", "2026-12-15", "2027-01-15"},
		"previous": {"2026-11-15", "2026-11-15", "2026-12-15"},
		"2026-12":  {"2026-12", "2026-12-01", "2027-01-01"},
	} {
		k, s, e, ok := ResolveQuotaPeriod(sel, anchor, now)
		if !ok || k != want[0] || s.Format(quotaKeyLayout) != want[1] || e.Format(quotaKeyLayout) != want[2] {
			t.Errorf("%q: %s %v %v %v", sel, k, s, e, ok)
		}
	}
	for _, sel := range []string{"x", "2026-13", "2026-12-15"} {
		if _, _, _, ok := ResolveQuotaPeriod(sel, anchor, now); ok {
			t.Errorf("%q kabul edilmemeli", sel)
		}
	}
}
