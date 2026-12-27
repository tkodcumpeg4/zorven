package main

// Gozlemlenebilirlik baglama yardimcilari (acik surum, tek dugum): registerObsGauges, setupObsReadiness
// (/readyz), apiObsKey.

import (
	"os"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/ingress"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
	"github.com/tkodcumpeg4/zorven/server/tunnel"
)

// registerObsGauges: metriklerde kullanilan anlik degerler.
func registerObsGauges(st store.Store, hub *tunnel.Hub, router *ingress.Router) {
	obs.RegisterGauge("zorven_connected_clients", "Bu dugume bagli istemci oturumu sayisi.", func() float64 { return float64(hub.Count()) })
	obs.RegisterGauge("zorven_active_tunnels", "Bellekteki yonlendirme kaydi sayisi (tam + joker host).", func() float64 { return float64(router.RouteCount()) })
	pg, ok := st.(*pgstore.Store)
	if !ok || pg.Pool() == nil {
		return
	}
	stat := func(f func(total, idle, acq, max int32, empty int64) float64) func() float64 {
		return func() float64 { return f(pg.PoolStats()) }
	}
	obs.RegisterGauge("zorven_db_pool_total_conns", "pgx havuzu: acik baglanti.", stat(func(t, _, _, _ int32, _ int64) float64 { return float64(t) }))
	obs.RegisterGauge("zorven_db_pool_idle_conns", "pgx havuzu: bosta baglanti.", stat(func(_, i, _, _ int32, _ int64) float64 { return float64(i) }))
	obs.RegisterGauge("zorven_db_pool_acquired_conns", "pgx havuzu: kullanimdaki baglanti.", stat(func(_, _, a, _ int32, _ int64) float64 { return float64(a) }))
	obs.RegisterGauge("zorven_db_pool_max_conns", "pgx havuzu: izin verilen en fazla baglanti.", stat(func(_, _, _, m int32, _ int64) float64 { return float64(m) }))
	obs.RegisterCounter("zorven_db_pool_empty_acquires_total", "pgx havuzu: bosta baglanti bulunamadigi icin beklenen alim sayisi (sayac).", stat(func(_, _, _, _ int32, e int64) float64 { return float64(e) }))
}

// setupObsReadiness: /readyz girdileri. Tek dugumde API ve kimlik dogrulama DB'siz
// calismaz: RequireDB acik.
func setupObsReadiness(st store.Store) {
	r := obs.Readiness{RequireDB: true}
	if v := strings.TrimSpace(os.Getenv("ZORVEN_READY_MAX_STALE")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			r.MaxStale = d
		}
	}
	if pg, ok := st.(*pgstore.Store); ok && pg.Pool() != nil {
		r.DBPing = pg.Ping
	}
	obs.SetReadiness(r)
}

// apiObsKey, istegin InstrumentAPI sarmalayicisindan bir kez gectigini isaretler
// (ayni dagiticiya geri giriste yeniden sarmayi onler).
type apiObsKey struct{}
