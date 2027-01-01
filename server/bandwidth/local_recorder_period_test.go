package bandwidth

import (
	"context"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/server/store"
)

// periodStore: kiraci basina capa/plan ve (kiraci, donem) sayaclari.
type periodStore struct {
	store.Store
	subs  map[string]store.Subscription
	total map[[2]string]int64 // {kiraci, donem} -> bayt
}

func (s *periodStore) GetSubscription(_ context.Context, id string) (store.Subscription, error) {
	return s.subs[id], nil
}
func (s *periodStore) GetBandwidthUsage(_ context.Context, id, period string) (int64, int64, error) {
	return s.total[[2]string{id, period}], 0, nil
}
func (s *periodStore) FlushBandwidthDeltas(_ context.Context, period string, d map[string][2]int64) error {
	for id, v := range d {
		s.total[[2]string{id, period}] += v[0] + v[1]
	}
	return nil
}

func newPeriodStore() *periodStore {
	return &periodStore{subs: map[string]store.Subscription{}, total: map[[2]string]int64{}}
}

func (s *periodStore) add(id, plan string, day int) {
	s.subs[id] = store.Subscription{TenantID: id, Plan: plan, QuotaAnchorAt: time.Date(2026, 3, day, 17, 0, 0, 0, time.UTC)}
}

func newClockRecorder(st store.Store, clock *time.Time) *LocalUsageRecorder {
	r := NewLocalRecorder(st)
	r.now = func() time.Time { return *clock }
	return r
}

func used(t *testing.T, r *LocalUsageRecorder, id string) int64 {
	t.Helper()
	s, err := r.GetOrCreateState(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s.BytesUsedThisMonth.Load()
}

func TestLocalRecorder_PerTenantRollover(t *testing.T) {
	ctx := context.Background()
	st := newPeriodStore()
	st.add("ten_a", "free", 10)
	st.add("ten_b", "free", 20)
	clock := time.Date(2027, 1, 9, 23, 59, 59, 0, time.UTC)
	r := newClockRecorder(st, &clock)
	defer r.Close()

	for _, id := range []string{"ten_a", "ten_b"} {
		if err := r.Record(ctx, UsageEvent{TenantID: id, BytesIn: 1500}); err != nil {
			t.Fatal(err)
		}
	}
	b1, _ := r.GetOrCreateState(ctx, "ten_b")

	// ten_a'nin donemi devreder (TTL dolmadan); ten_b etkilenmez.
	clock = time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	if n := used(t, r, "ten_a"); n != 0 {
		t.Fatalf("devirde sayac sifirlanmali: %d", n)
	}
	if b2, _ := r.GetOrCreateState(ctx, "ten_b"); b2 != b1 || b2.BytesUsedThisMonth.Load() != 1500 {
		t.Fatal("ten_b degismemeli")
	}
	_ = r.Record(ctx, UsageEvent{TenantID: "ten_a", BytesOut: 70})
	_ = r.Record(ctx, UsageEvent{TenantID: "ten_b", BytesOut: 5})
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[[2]string]int64{
		{"ten_a", "2026-12-10"}: 1500, {"ten_a", "2027-01-10"}: 70,
		{"ten_b", "2026-12-20"}: 1505,
	}
	if len(st.total) != len(want) {
		t.Fatalf("yazilan anahtarlar: %v", st.total)
	}
	for k, v := range want {
		if st.total[k] != v {
			t.Errorf("%v = %d, %d beklenir", k, st.total[k], v)
		}
	}
}

// Devirden sonraki ILK cagri Record ise de anahtar yeni doneme aittir.
func TestLocalRecorder_RolloverOnRecordAndClockBackwards(t *testing.T) {
	ctx := context.Background()
	st := newPeriodStore()
	st.add("ten_a", "free", 10)
	clock := time.Date(2027, 1, 9, 23, 59, 59, 0, time.UTC)
	r := newClockRecorder(st, &clock)
	defer r.Close()
	_ = r.Record(ctx, UsageEvent{TenantID: "ten_a", BytesIn: 1})
	clock = clock.Add(time.Second)
	_ = r.Record(ctx, UsageEvent{TenantID: "ten_a", BytesIn: 2})
	// Saat geri giderse onceki donem yeniden yuklenir; cokme olmaz, bekleyen sayilir.
	clock = clock.Add(-time.Hour)
	if n := used(t, r, "ten_a"); n != 1 {
		t.Fatalf("saat geri: %d", n)
	}
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if st.total[[2]string{"ten_a", "2026-12-10"}] != 1 || st.total[[2]string{"ten_a", "2027-01-10"}] != 2 {
		t.Fatalf("anahtarlar: %v", st.total)
	}
}

func TestLocalRecorder_PlanChangeMovesAnchor(t *testing.T) {
	ctx := context.Background()
	st := newPeriodStore()
	st.add("ten_a", "free", 10)
	clock := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)
	r := newClockRecorder(st, &clock)
	defer r.Close()
	_ = r.Record(ctx, UsageEvent{TenantID: "ten_a", BytesIn: 1500})

	// Plan degisti: depo capayi bugune cekti. Onbellek en gec bir tazelemede yeni capayi alir.
	st.add("ten_a", "pro", 15)
	clock = clock.Add(stateRefreshInterval + time.Second)
	s, _ := r.GetOrCreateState(ctx, "ten_a")
	if s.PlanID != "pro" || s.BytesUsedThisMonth.Load() != 0 {
		t.Fatalf("yeni donem sifirdan baslamali: plan=%s used=%d", s.PlanID, s.BytesUsedThisMonth.Load())
	}
	_ = r.Record(ctx, UsageEvent{TenantID: "ten_a", BytesIn: 40})
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if st.total[[2]string{"ten_a", "2027-01-10"}] != 1500 || st.total[[2]string{"ten_a", "2027-01-15"}] != 40 {
		t.Fatalf("anahtarlar: %v", st.total)
	}
}

// Tazeleme araliginda olmayan sicak yolda bellek ayirma yok (donem anahtari her olayda uretilmez).
func TestLocalRecorder_HotPathAllocFree(t *testing.T) {
	ctx := context.Background()
	st := newPeriodStore()
	st.add("ten_a", "free", 10)
	clock := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)
	r := newClockRecorder(st, &clock)
	defer r.Close()
	ev := UsageEvent{TenantID: "ten_a", BytesIn: 10}
	_ = r.Record(ctx, ev)
	if n := testing.AllocsPerRun(100, func() { _ = r.Record(ctx, ev) }); n != 0 {
		t.Errorf("Record: %v ayirma", n)
	}
}
