package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/server/store"
)

// 0171 kota capasi. ZORVEN_TEST_PG_DSN yoksa freshStore atlar.

// Gecis tohumunun SQL anahtari store.QuotaPeriod ile ayni olmali.
func TestQuotaPeriodSQLMatchesGo(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	var anchors, nows []time.Time
	for _, day := range []int{1, 2, 15, 27, 28, 29, 30, 31} {
		anchors = append(anchors, time.Date(2026, 1, day, 23, 59, 59, 0, time.UTC), time.Date(2026, 3, day, 0, 0, 0, 0, time.UTC))
	}
	// UTC disi dilimde verilen capa: gun UTC'ye gore.
	anchors = append(anchors, time.Date(2026, 10, 31, 1, 0, 0, 0, time.FixedZone("", 3*3600)))
	for d := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC); d.Before(time.Date(2028, 4, 2, 0, 0, 0, 0, time.UTC)); d = d.AddDate(0, 0, 1) {
		nows = append(nows, d, d.Add(24*time.Hour-time.Microsecond))
	}
	// Oturum saat dilimi sonucu degistirmemeli.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	for _, tz := range []string{"UTC", "Pacific/Auckland", "America/Los_Angeles"} {
		if _, err := conn.Exec(ctx, `SELECT set_config('TimeZone', $1, false)`, tz); err != nil {
			t.Fatal(err)
		}
		rows, err := conn.Query(ctx, `SELECT a, n, quota_period_key(a, n)
			FROM unnest($1::timestamptz[]) a CROSS JOIN unnest($2::timestamptz[]) n`, anchors, nows)
		if err != nil {
			t.Fatal(err)
		}
		n, bad := 0, 0
		for rows.Next() {
			var a, at time.Time
			var got string
			if err := rows.Scan(&a, &at, &got); err != nil {
				t.Fatal(err)
			}
			n++
			if want, _, _ := store.QuotaPeriod(a, at); got != want {
				if bad++; bad < 10 {
					t.Errorf("%s: capa %v now %v: SQL %s, Go %s", tz, a.UTC(), at.UTC(), got, want)
				}
			}
		}
		if err := rows.Err(); err != nil || n != len(anchors)*len(nows) || bad > 0 {
			t.Fatalf("%s: %d satir, %d fark, %v", tz, n, bad, err)
		}
	}
	if _, err := conn.Exec(ctx, `RESET TimeZone`); err != nil {
		t.Fatal(err)
	}
}

// 0171'i oncesi sema uzerinde calistirir: geri doldurma, tohum, ikinci calisma.
func TestQuotaAnchorMigration(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	sqlBytes, err := migrationFS.ReadFile("migrations/0171_quota_anchor.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range sqlBytes {
		if c > 127 {
			t.Fatalf("ASCII disi bayt: %d", i)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	run := func() { t.Helper(); exec(string(sqlBytes)) }
	// Baska testler icin sema her durumda geri kurulur.
	t.Cleanup(func() {
		if _, err := s.pool.Exec(context.Background(), string(sqlBytes)); err != nil {
			t.Error(err)
		}
	})
	exec(`DROP TRIGGER trg_subscriptions_quota_anchor ON subscriptions`)
	exec(`ALTER TABLE subscriptions DROP COLUMN quota_anchor_at`)
	exec(`TRUNCATE tenant_bandwidth`)

	now := time.Now().UTC()
	month := now.Format("2006-01")
	anchors := map[string]time.Time{}
	for id, day := range map[string]int{"ten_d1": 1, "ten_d15": 15, "ten_d29": 29, "ten_d30": 30, "ten_d31": 31} {
		anchors[id] = time.Date(2026, 1, day, 13, 0, 0, 0, time.UTC)
		exec(`INSERT INTO tenants (id, slug, created_at) VALUES ($1, $1, '2025-06-07T00:00:00Z')`, id)
		exec(`INSERT INTO subscriptions (tenant_id, plan, status, created_at, updated_at) VALUES ($1, 'pro', 'active', $2, now())`, id, anchors[id])
	}
	// Abonelik satiri olmayan: capa = tenants.created_at. "keep": simdiki donem satiri zaten var.
	anchors["ten_norow"] = time.Date(2026, 2, 17, 9, 0, 0, 0, time.UTC)
	anchors["ten_keep"] = time.Date(2026, 2, 19, 9, 0, 0, 0, time.UTC)
	exec(`INSERT INTO tenants (id, slug, created_at) VALUES ('ten_norow','ten_norow',$1), ('ten_keep','ten_keep',$2), ('ten_idle','ten_idle',now())`,
		anchors["ten_norow"], anchors["ten_keep"])
	key := func(id string) string { k, _, _ := store.QuotaPeriod(anchors[id], now); return k }
	for id := range anchors {
		exec(`INSERT INTO tenant_bandwidth (tenant_id, period, bytes_in, bytes_out) VALUES ($1,$2,10,20)`, id, month)
	}
	exec(`INSERT INTO tenant_bandwidth (tenant_id, period, bytes_in, bytes_out) VALUES ('ten_keep',$1,777,0)`, key("ten_keep"))
	exec(`INSERT INTO tenant_bandwidth (tenant_id, period, bytes_in, bytes_out) VALUES ('ten_idle','2025-01',5,5)`)

	dump := func() map[string][2]int64 {
		t.Helper()
		rows, err := s.pool.Query(ctx, `SELECT tenant_id || ' ' || period, bytes_in, bytes_out FROM tenant_bandwidth`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string][2]int64{}
		for rows.Next() {
			var k string
			var v [2]int64
			if err := rows.Scan(&k, &v[0], &v[1]); err != nil {
				t.Fatal(err)
			}
			out[k] = v
		}
		return out
	}
	run()
	got := dump()
	want := map[string][2]int64{"ten_idle 2025-01": {5, 5}, "ten_keep " + key("ten_keep"): {777, 0}}
	for id := range anchors {
		want[id+" "+month] = [2]int64{10, 20}
		if id != "ten_keep" {
			want[id+" "+key(id)] = [2]int64{10, 20}
		}
	}
	if len(got) != len(want) {
		t.Errorf("satir sayisi %d, %d beklenir: %v", len(got), len(want), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %v, %v beklenir", k, got[k], v)
		}
	}
	var diff int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM subscriptions WHERE quota_anchor_at IS DISTINCT FROM created_at`).Scan(&diff); err != nil || diff != 0 {
		t.Errorf("geri doldurma: %d %v", diff, err)
	}

	// Ikinci calisma: hicbir sey degismez; silinmis bir donem satiri da yeniden tohumlanmaz.
	exec(`UPDATE tenant_bandwidth SET bytes_in = 999 WHERE period = $1`, month)
	exec(`DELETE FROM tenant_bandwidth WHERE tenant_id = 'ten_d15' AND period = $1`, key("ten_d15"))
	before := dump()
	run()
	after := dump()
	if len(after) != len(before) {
		t.Errorf("ikinci calisma satir ekledi: %v", after)
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("ikinci calisma %s degisti: %v -> %v", k, v, after[k])
		}
	}
}

// Capa: her plan yazma yolunda plan kimligi degisince yenilenir, aksi halde korunur.
func TestQuotaAnchorFollowsPlan(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	old := time.Date(2026, 3, 7, 5, 0, 0, 0, time.UTC)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	tn, err := s.CreateTenant(ctx, "capa")
	if err != nil {
		t.Fatal(err)
	}
	anchor := func() time.Time {
		t.Helper()
		sub, err := s.GetSubscription(ctx, tn.ID)
		if err != nil {
			t.Fatal(err)
		}
		return sub.QuotaAnchorAt
	}
	// Yeni Free satiri: capa = kurulus tarihi.
	if a := anchor(); !a.Equal(tn.CreatedAt.Truncate(time.Microsecond)) && a.Sub(tn.CreatedAt).Abs() > time.Millisecond {
		t.Fatalf("yeni kiraci capasi %v, %v beklenir", a, tn.CreatedAt)
	}
	reset := func() { exec(`UPDATE subscriptions SET quota_anchor_at = $2 WHERE tenant_id = $1`, tn.ID, old) }
	keep := func(name string) {
		t.Helper()
		if a := anchor(); !a.Equal(old) {
			t.Errorf("%s: capa degisti (%v)", name, a)
		}
		reset()
	}
	moved := func(name string) {
		t.Helper()
		if a := anchor(); time.Since(a).Abs() > time.Minute {
			t.Errorf("%s: capa yenilenmedi (%v)", name, a)
		}
		reset()
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	reset()
	must(s.UpsertSubscription(ctx, DefaultSubscriptionForPlan(tn.ID, store.PlanFree)))
	keep("ayni plan (upsert)")
	exec(`UPDATE subscriptions SET current_period_end = now() WHERE tenant_id = $1`, tn.ID)
	keep("abonelik alani guncellemesi")
	must(s.UpsertSubscription(ctx, DefaultSubscriptionForPlan(tn.ID, store.PlanHobby)))
	moved("upsert ile plan degisimi")
	exec(`UPDATE subscriptions SET plan = 'team' WHERE tenant_id = $1`, tn.ID)
	moved("SQL ile plan degisimi")

	// Satiri olmayan kiraci: capa = kurulus tarihi (okuyunca yazilan Free satiri dahil).
	born := time.Date(2026, 4, 23, 10, 0, 0, 0, time.UTC)
	exec(`INSERT INTO tenants (id, slug, created_at) VALUES ('ten_x','ten-x',$1), ('ten_y','ten-y',$1), ('ten_z','ten-z',$1)`, born)
	sub, err := s.GetSubscription(ctx, "ten_x")
	if err != nil || !sub.QuotaAnchorAt.Equal(born) {
		t.Fatalf("satirsiz: %v %v", sub.QuotaAnchorAt, err)
	}
	if sub, _ = s.GetSubscription(ctx, "ten_x"); !sub.QuotaAnchorAt.Equal(born) {
		t.Errorf("yazilan satir: %v", sub.QuotaAnchorAt)
	}
	// Satirsiz kiraciya ucretli plan yazmak plan degisimidir; free yazmak degildir.
	must(s.UpsertSubscription(ctx, DefaultSubscriptionForPlan("ten_y", store.PlanPro)))
	if sub, _ = s.GetSubscription(ctx, "ten_y"); time.Since(sub.QuotaAnchorAt).Abs() > time.Minute {
		t.Errorf("satirsiz -> pro: %v", sub.QuotaAnchorAt)
	}
	must(s.UpsertSubscription(ctx, DefaultSubscriptionForPlan("ten_z", store.PlanFree)))
	if sub, _ = s.GetSubscription(ctx, "ten_z"); !sub.QuotaAnchorAt.Equal(born) {
		t.Errorf("satirsiz -> free: %v", sub.QuotaAnchorAt)
	}
}

// Abonelik satiri olmayan kiraci: GetTenantUsage donemi kurulus tarihinden alir.
func TestQuotaPeriodWithoutSubscriptionRow(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	born := time.Date(2026, 4, 23, 10, 0, 0, 0, time.UTC)
	if _, err := s.pool.Exec(ctx, `INSERT INTO tenants (id, slug, created_at) VALUES ('ten_n','ten-n',$1)`, born); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM subscriptions WHERE tenant_id = 'ten_n'`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("abonelik satiri olmamali: %d %v", rows, err)
	}
	u, err := s.GetTenantUsage(ctx, "ten_n")
	_, start, end := store.QuotaPeriod(born, time.Now())
	if err != nil || start.Day() != 23 || !u.QuotaPeriodStart.Equal(start) || !u.QuotaPeriodEnd.Equal(end) {
		t.Fatalf("donem kurulus tarihinden: %v - %v %v", u.QuotaPeriodStart, u.QuotaPeriodEnd, err)
	}
}

// GetTenantUsage kiracinin kendi donemini okur.
func TestQuotaPeriodReaders(t *testing.T) {
	s := freshStore(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`TRUNCATE tenant_bandwidth`)
	now := time.Now().UTC()
	// Capa gunu yarin: simdiki donem gecen ay basladi, takvim ayi anahtarindan farkli.
	anchor := time.Date(2026, 1, now.AddDate(0, 0, 1).Day(), 8, 0, 0, 0, time.UTC)
	tn, err := s.CreateTenant(ctx, "okur")
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE subscriptions SET quota_anchor_at = $2 WHERE tenant_id = $1`, tn.ID, anchor)
	key, start, end := store.QuotaPeriod(anchor, now)
	month := now.Format("2006-01")
	for period, n := range map[string]int64{key: 100, month: 7} {
		if err := s.FlushBandwidthDeltas(ctx, period, map[string][2]int64{tn.ID: {n, n}}); err != nil {
			t.Fatal(err)
		}
	}
	u, err := s.GetTenantUsage(ctx, tn.ID)
	if err != nil || u.BandwidthUsedBytes != 200 || !u.QuotaPeriodStart.Equal(start) || !u.QuotaPeriodEnd.Equal(end) {
		t.Fatalf("kullanim: %+v %v", u, err)
	}
}
