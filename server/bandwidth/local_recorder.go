package bandwidth

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/tkodcumpeg4/zorven/server/store"
)

// LocalUsageRecorder, tek sunucu node'u icin bellek ici atomik sayac
// ve periyodik veritabani aktarimi (10 saniye batch flush) saglayan kayitci.
type LocalUsageRecorder struct {
	st store.Store

	statesMu sync.RWMutex
	states   map[string]*cachedState

	deltasMu sync.Mutex
	// deltas: donem anahtari (store.QuotaPeriod) -> tenantID -> [bytesIn, bytesOut].
	// Anahtar, devirden once biriken trafigin yeni doneme yazilmasini onler.
	deltas       map[string]map[string][2]int64
	logMu        sync.Mutex
	lastFlushLog time.Time

	stopChan chan struct{}
	once     sync.Once

	// refreshEvery, onbellekteki kiraci durumunun DB'den (plan, kota, kullanim)
	// yeniden yuklenme araligi. Plan/kota degisimi ve deneme bitisi en gec bu
	// sure sonra uygulanir; kiracinin donem devri ise aninda (periodEnd gecilince).
	refreshEvery time.Duration
	// now, testlerde saati sabitlemek icin.
	now func() time.Time
}

// stateRefreshInterval, varsayilan periyodik tazeleme araligi.
const stateRefreshInterval = time.Minute

// cachedState, kiracinin canli durumu + ne zaman/hangi donem icin yuklendigi.
// Yayinlandiktan sonra degistirilmez (yenisi konur); kilitsiz okunabilir.
type cachedState struct {
	state *TenantRuntimeState
	// period/start/end: yuklendigi andaki capaya gore kiracinin kota donemi.
	period     string
	start, end time.Time
	loadedAt   time.Time
}

// covers, now'in yuklu donemin icinde olup olmadigi.
func (c *cachedState) covers(now time.Time) bool {
	return c != nil && !now.Before(c.start) && now.Before(c.end)
}

func NewLocalRecorder(st store.Store) *LocalUsageRecorder {
	r := &LocalUsageRecorder{
		st:       st,
		states:   make(map[string]*cachedState),
		deltas:   make(map[string]map[string][2]int64),
		stopChan: make(chan struct{}),

		refreshEvery: stateRefreshInterval,
		now:          time.Now,
	}
	go r.flushLoop()
	return r
}

// fresh, onbellek kaydinin hala gecerli olup olmadigini soyler.
func (r *LocalUsageRecorder) fresh(c *cachedState, now time.Time) bool {
	return c.covers(now) && now.Sub(c.loadedAt) < r.refreshEvery
}

// Invalidate, kiracinin onbellekteki durumunu atar; bir sonraki istek planı,
// kotayi ve kullanimi DB'den yeniden yukler (plan degisimi sonrasi aninda etki).
func (r *LocalUsageRecorder) Invalidate(tenantID string) {
	r.statesMu.Lock()
	delete(r.states, tenantID)
	r.statesMu.Unlock()
}

// GetOrCreateState, kiracinin bellek ici durumunu doner; yoksa ya da bayatsa
// (refreshEvery doldu / kota donemi devretti) DB'den yeniden yukler.
func (r *LocalUsageRecorder) GetOrCreateState(ctx context.Context, tenantID string) (*TenantRuntimeState, error) {
	c, err := r.load(ctx, tenantID, r.now().UTC())
	if err != nil {
		return nil, err
	}
	return c.state, nil
}

// load, GetOrCreateState'in donem bilgisini de veren hali. Onbellek tazeyse kilit okumasi disinda
// is yapmaz (donem anahtari her olayda yeniden hesaplanmaz).
func (r *LocalUsageRecorder) load(ctx context.Context, tenantID string, now time.Time) (*cachedState, error) {
	r.statesMu.RLock()
	c := r.states[tenantID]
	r.statesMu.RUnlock()
	if r.fresh(c, now) {
		return c, nil
	}

	r.statesMu.Lock()
	defer r.statesMu.Unlock()

	// Double-check lock
	c = r.states[tenantID]
	if r.fresh(c, now) {
		return c, nil
	}

	sub, err := r.st.GetSubscription(ctx, tenantID)
	if err != nil {
		// DB gecici olarak erisilemezse ayni donem icindeki eski durumu koru
		// (fail-stale); bir sonraki denemeyi refreshEvery kadar ertele.
		if c.covers(now) {
			stale := *c
			stale.loadedAt = now
			r.states[tenantID] = &stale
			return &stale, nil
		}
		return nil, err
	}

	period, start, end := store.QuotaPeriod(sub.QuotaAnchorAt, now)
	bytesIn, bytesOut, _ := r.st.GetBandwidthUsage(ctx, tenantID, period)
	usedSoFar := bytesIn + bytesOut
	// Henuz DB'ye aktarilmamis (10 sn tamponu) tuketim de sayilir; yoksa
	// tazeleme kullanimi geriye sarar ve kota gec uygulanir.
	r.deltasMu.Lock()
	pending := r.deltas[period][tenantID]
	r.deltasMu.Unlock()
	usedSoFar += pending[0] + pending[1]

	// Open-core / self-host varsayilani SINIRSIZ: acik bir plan (PlanDetails)
	// tanimli degilse 0 gecilir -> NewTenantRuntimeState throttle uygulamaz.
	// Boylece plan tablosu seed edilmemis bir self-host kurulumu sessizce
	// yavaslatilmaz. Yalnizca gercek bir plan hiz siniri tanimlarsa throttle olur.
	normalMbps := int64(0)
	throttledMbps := int64(0)

	if sub.PlanDetails != nil {
		normalMbps = int64(sub.PlanDetails.BandwidthNormalMbps)
		throttledMbps = int64(sub.PlanDetails.BandwidthThrottledMbps)
	}

	s := NewTenantRuntimeState(tenantID, sub.Plan, 0 /* acik surum: aylik trafik limiti yok */, usedSoFar, normalMbps, throttledMbps)
	c = &cachedState{state: s, period: period, start: start, end: end, loadedAt: now}
	r.states[tenantID] = c
	return c, nil
}

// Record, bir bant genisligi tuketim olayini isler.
func (r *LocalUsageRecorder) Record(ctx context.Context, event UsageEvent) error {
	if event.TenantID == "" {
		return nil
	}

	c, err := r.load(ctx, event.TenantID, r.now().UTC())
	if err != nil {
		return err
	}

	// 1. Bellek sayacini atomik guncelle ve kota asimini kontrol et
	c.state.Record(event.BytesIn, event.BytesOut)

	// 2. 10 saniyelik DB flush tamponuna ekle. Anahtar, sayacin ait oldugu donemdir.
	period := c.period
	r.deltasMu.Lock()
	byTenant := r.deltas[period]
	if byTenant == nil {
		byTenant = make(map[string][2]int64)
		r.deltas[period] = byTenant
	}
	cur := byTenant[event.TenantID]
	cur[0] += event.BytesIn
	cur[1] += event.BytesOut
	byTenant[event.TenantID] = cur
	r.deltasMu.Unlock()

	return nil
}

// Flush, bellekte biriken trafik farklarini veritabanina yazar.
func (r *LocalUsageRecorder) Flush(ctx context.Context) error {
	r.deltasMu.Lock()
	if len(r.deltas) == 0 {
		r.deltasMu.Unlock()
		return nil
	}
	batchCopy := r.deltas
	r.deltas = make(map[string]map[string][2]int64)
	r.deltasMu.Unlock()

	var firstErr error
	for period, byTenant := range batchCopy {
		if err := r.st.FlushBandwidthDeltas(ctx, period, byTenant); err != nil {
			// Yazilamayan farklar kaybolmasin (kota/fatura dogrulugu): bellek
			// sayaclarina geri EKLE (yeni gelen artislarin uzerine yazmadan).
			r.restoreDeltas(period, failedDeltas(err, byTenant))
			r.logFlushFailure(err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// failedDeltas, kismi basarisizlikta (store.FlushError) yalniz yazilamayan
// kiracilarin farklarini, aksi halde tumunu doner.
func failedDeltas(err error, all map[string][2]int64) map[string][2]int64 {
	var fe *store.FlushError
	if errors.As(err, &fe) {
		return fe.Failed
	}
	return all
}

// restoreDeltas, basarisiz bir flush'in farklarini canli tampona toplar.
func (r *LocalUsageRecorder) restoreDeltas(period string, byTenant map[string][2]int64) {
	r.deltasMu.Lock()
	defer r.deltasMu.Unlock()
	dst := r.deltas[period]
	if dst == nil {
		dst = make(map[string][2]int64, len(byTenant))
		r.deltas[period] = dst
	}
	for tenantID, d := range byTenant {
		cur := dst[tenantID]
		cur[0] += d[0]
		cur[1] += d[1]
		dst[tenantID] = cur
	}
}

// logFlushFailure, tekrarlayan flush hatalarini dakikada en fazla bir kez loglar.
func (r *LocalUsageRecorder) logFlushFailure(err error) {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	now := r.now()
	if !r.lastFlushLog.IsZero() && now.Sub(r.lastFlushLog) < time.Minute {
		return
	}
	r.lastFlushLog = now
	slog.Warn("bandwidth: trafik farklari veritabanina yazilamadi; bellekte tutulup tekrar denenecek", "hata", err)
}

func (r *LocalUsageRecorder) flushLoop() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.stopChan:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = r.Flush(ctx)
			cancel()
		}
	}
}

// Close, toplayiciyi durdurur ve bekleyen son verileri DB'ye aktarir.
func (r *LocalUsageRecorder) Close() error {
	var err error
	r.once.Do(func() {
		close(r.stopChan)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = r.Flush(ctx)
	})
	return err
}
