package store

import "time"

// Kurulusa ozel kota donemi (0171). Donem, capanin (abonelik baslangici / son plan degisimi) AYIN
// GUNUNDE 00:00 UTC'de baslar. Donem anahtari (tenant_bandwidth.period) yalniz burada uretilir; tek
// istisna 0171 gecis tohumunun SQL karsiligi quota_period_key'dir (TestQuotaPeriodSQLMatchesGo esitligi
// denetler).

// Kiraci basina goreli donem secicileri (ResolveQuotaPeriod).
const (
	QuotaPeriodCurrent  = "current"
	QuotaPeriodPrevious = "previous"
)

const quotaKeyLayout = "2006-01-02"

// QuotaPeriod, capaya gore now'i iceren kota donemini doner: key baslangic tarihi ("YYYY-MM-DD"),
// start dahil, end haric (ikisi de 00:00 UTC). Ay capa gununu icermiyorsa ayin son gunu kullanilir.
// Capanin yalniz UTC gunu onemlidir; sifir deger capa ayin 1'i sayilir.
func QuotaPeriod(anchor, now time.Time) (key string, start, end time.Time) {
	day := anchor.UTC().Day()
	n := now.UTC()
	y, m, _ := n.Date()
	start = quotaDayOfMonth(y, m, day)
	if start.After(n) {
		m--
		start = quotaDayOfMonth(y, m, day)
	}
	sy, sm, _ := start.Date()
	end = quotaDayOfMonth(sy, sm+1, day)
	return start.Format(quotaKeyLayout), start, end
}

// quotaDayOfMonth, ayin day gununu (yoksa son gununu) doner. m tasabilir (0, 13); time.Date duzeltir.
func quotaDayOfMonth(y int, m time.Month, day int) time.Time {
	first := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(day, last)-1)
}

// ResolveQuotaPeriod, bir kiraci icin donem secicisini anahtara ve sinirlara cevirir: "current",
// "previous" ya da gecmis takvim ayi "YYYY-MM" (0171 oncesi satirlar; bos secici "current" sayilir).
// Taninmayan secicide ok=false.
func ResolveQuotaPeriod(sel string, anchor, now time.Time) (key string, start, end time.Time, ok bool) {
	switch sel {
	case "", QuotaPeriodCurrent:
		key, start, end = QuotaPeriod(anchor, now)
	case QuotaPeriodPrevious:
		_, cur, _ := QuotaPeriod(anchor, now)
		key, start, end = QuotaPeriod(anchor, cur.Add(-time.Nanosecond))
	default:
		month, err := time.Parse("2006-01", sel)
		if err != nil {
			return "", time.Time{}, time.Time{}, false
		}
		return sel, month, month.AddDate(0, 1, 0), true
	}
	return key, start, end, true
}
