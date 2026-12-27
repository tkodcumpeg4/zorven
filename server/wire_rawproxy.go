package main

// Baslatma adimlari: ham TCP/UDP rezerve-port dinleyicileri ve istatistik yazicilari.

import (
	"context"
	"errors"
	"time"

	"github.com/tkodcumpeg4/zorven/server/entitlements"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/rawproxy"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tunsec"
)

// wireRawProxy, ham TCP/UDP rezerve-port dinleyici yoneticisini (rawproxy.Manager) kurar ve baslatir.
func (app *serverDeps) wireRawProxy() error {
	ctx := app.ctx
	// Ham TCP/UDP rezerve-port dinleyici yoneticisi (FAZ 3 / D2, Mod A).
	rawproxy.SetUDPDefaultPPS(envIntDefault("ZORVEN_UDP_FLOW_PPS", rawproxy.DefaultUDPFlowPPS),
		envIntDefault("ZORVEN_UDP_TUNNEL_PPS", rawproxy.DefaultUDPTunnelPPS))
	app.rawMgr = rawproxy.New(app.hub, app.ipFilter, app.log, func(lctx context.Context) ([]rawproxy.TunnelInfo, error) {
		tuns, err := app.st.ListReservedPortTunnels(lctx)
		if err != nil {
			return nil, err
		}
		// Z3: tunel ulke kurallari (SNI-modu ham tuneller dahil, hepsi tek sorgu).
		// Plan kapisi (Pro+) kiraci basina bir kez sorulur; gecici hatada onceki
		// harita korunur (fail-stale) — bos haritaya gecmek korumayi kaldirirdi.
		if secs, serr := app.st.ListTunnelSecurities(lctx); serr == nil {
			planOK := map[string]bool{}
			next := map[string]*tunsec.Compiled{}
			stale := false
			for id, ts := range secs {
				c := tunsec.Compile(tunsec.Parse(ts.Config))
				if !c.GeoActive() {
					continue
				}
				ok, seen := planOK[ts.TenantID]
				if !seen {
					ferr := app.entitlementSvc.CheckFeature(lctx, ts.TenantID, entitlements.FeatureTunnelSecurity)
					var ee *entitlements.EntitlementError
					switch {
					case ferr == nil:
						ok = true
					case errors.As(ferr, &ee):
						ok = false
					default:
						stale = true
					}
					planOK[ts.TenantID] = ok
				}
				if ok {
					next[id] = c
				}
			}
			if !stale {
				app.rawMgr.SetSecurity(next)
			}
		} else {
			app.log.Warn("rawproxy: tunel guvenligi okunamadi, onceki ayar korunuyor", "hata", serr)
		}
		// UDP sinirlari (F24) ayni yenilemede tek sorguyla okunur; hata olursa
		// dinleyiciler varsayilan sinirlarla calismaya devam eder.
		udpCfg := map[string]store.TunnelUDP{}
		if cfgs, uerr := app.st.ListTunnelUDPs(lctx); uerr == nil {
			for _, c := range cfgs {
				udpCfg[c.TunnelID] = c
			}
		} else {
			app.log.Warn("rawproxy: UDP sinirlari okunamadi, varsayilanlar kullaniliyor", "hata", uerr)
		}
		// Replikalar (FAZ 5 / HA): ham TCP/UDP de HTTP gibi birincil + replikalar
		// arasinda dagitilir. Tek sorgu; okunamazsa Reload iptal edilir ve ONCEKI
		// durum korunur (bos haritaya gecmek replikalara yapisik UDP flow'larini keserdi).
		replicas, rerr := app.st.ListAllTunnelReplicas(lctx)
		if rerr != nil {
			return nil, rerr
		}
		out := make([]rawproxy.TunnelInfo, 0, len(tuns))
		for _, tn := range tuns {
			// O5: dondurulmus tunelin ham portu da acilmaz (freeze -> Reload kapatir).
			if !tn.Enabled || tn.Frozen || tn.Exposure != store.ExposurePort || tn.PublicPort == 0 {
				continue
			}
			if tn.Proto != store.ProtoTCP && tn.Proto != store.ProtoUDP {
				continue
			}
			bind, lport, ok := app.portCfg.Listen(tn.PublicIP, tn.PublicPort)
			if !ok {
				app.log.Warn("rawproxy: tunelin IP yuvasi artik ZORVEN_TCP_BIND_IPS icinde degil, port acilmadi",
					"tunnel", tn.ID, "public_ip", tn.PublicIP, "port", tn.PublicPort)
				continue
			}
			out = append(out, rawproxy.TunnelInfo{
				TunnelID: tn.ID, ClientID: tn.ClientID, TenantID: tn.TenantID,
				Proto: tn.Proto, Port: tn.PublicPort,
				BindAddr: bind, ListenPort: lport,
				UDP:      udpLimitsOf(udpCfg[tn.ID]),
				Replicas: replicas[tn.ID],
			})
		}
		return out, nil
	})
	app.rawMgr.Door = app.doorSvc
	app.rawMgr.Usage = app.bandwidthRecorder
	// Z3: ham TCP/UDP icin tunel ulke kurali (ayni mmdb cozumleyicisi).
	app.rawMgr.Geo = app.router
	// FAZ 5 / HA: replikali ham TCP/UDP tunelleri icin aday secimi HTTP ile
	// ayni algoritma ve saglik tablosuyla (strateji, agirlik, saglik, panik modu).
	app.rawMgr.Balancer = app.router
	// Z2: yetki/politika/posture/guvenlik ayari degisince ham akislar ve
	// acik ziyaretci WebSocket'leri yeniden degerlendirilir.
	app.apiSrv.OnAuthzChange = func(tenantID string) {
		app.rawMgr.Reevaluate(tenantID)
		app.proxy.ReevaluateVisitors(tenantID)
	}
	app.apiSrv.GeoDBLoaded = app.router.GeoLoaded
	obs.GoRestart(ctx, app.log, "visitor_reevaluator", func(ctx context.Context) { app.proxy.RunVisitorReevaluator(ctx, time.Minute) })
	app.rawMgr.Start(ctx)
	return nil
}

// wireRawStats, UDP sonda/istatistik ve TCP istatistik yazicilarini baslatir (dakikalik ozet, 7 gun saklama).
func (app *serverDeps) wireRawStats() error {
	ctx := app.ctx
	// UDP istatistikleri (F24): dakikalik ozet yaz, 7 gunden eskiyi sil.
	obs.GoRestart(ctx, app.log, "udp_probes", func(ctx context.Context) { app.rawMgr.RunUDPProbes(ctx) })
	obs.GoRestart(ctx, app.log, "udp_stats", func(ctx context.Context) {
		app.rawMgr.RunUDPStats(ctx, func(sctx context.Context, rows []rawproxy.UDPMinute) {
			out := make([]store.UDPStatMinute, 0, len(rows))
			for _, r := range rows {
				out = append(out, store.UDPStatMinute{
					TunnelID: r.TunnelID, TenantID: r.TenantID, Minute: r.Minute,
					PacketsIn: r.PacketsIn, PacketsOut: r.PacketsOut, BytesIn: r.BytesIn, BytesOut: r.BytesOut,
					FlowsNew: r.FlowsNew, FlowsPeak: r.FlowsPeak,
					DroppedRate: r.DroppedRate, DroppedSize: r.DroppedSize, DroppedFlows: r.DroppedFlows,
					RTTP50Ms: r.RTTP50Ms, RTTP95Ms: r.RTTP95Ms, ProbeLossPct: r.ProbeLossPct,
					DroppedDatagrams: r.DroppedDatagrams,
				})
			}
			if err := app.st.InsertUDPStats(sctx, out); err != nil {
				app.log.Warn("UDP istatistikleri yazilamadi", "hata", err)
			}
			if time.Now().Minute() == 0 {
				if _, err := app.st.PruneUDPStats(sctx, time.Now().Add(-7*24*time.Hour)); err != nil {
					app.log.Warn("eski UDP istatistikleri silinemedi", "hata", err)
				}
			}
		})
	})

	// TCP istatistikleri: dakikalik ozet yaz, 7 gunden eskiyi sil.
	obs.GoRestart(ctx, app.log, "tcp_stats", func(ctx context.Context) {
		app.rawMgr.RunTCPStats(ctx, func(sctx context.Context, rows []rawproxy.TCPMinute) {
			out := make([]store.TCPStatMinute, 0, len(rows))
			for _, r := range rows {
				out = append(out, store.TCPStatMinute{
					TunnelID: r.TunnelID, TenantID: r.TenantID, Minute: r.Minute,
					ConnsNew: r.ConnsNew, ConnsPeak: int(r.ConnsPeak), ConnsRejected: r.Rejected,
					RejectedIP: r.RejectedIP, RejectedDoor: r.RejectedDoor,
					RejectedOffline: r.RejectedOffline, RejectedDial: r.RejectedDial,
					BytesIn: r.BytesIn, BytesOut: r.BytesOut,
					DurSumMs: r.DurSumMs, DurCount: r.DurCount, DurMaxMs: r.DurMaxMs,
				})
			}
			if err := app.st.InsertTCPStats(sctx, out); err != nil {
				app.log.Warn("TCP istatistikleri yazilamadi", "hata", err)
			}
			if time.Now().Minute() == 0 {
				if _, err := app.st.PruneTCPStats(sctx, time.Now().Add(-7*24*time.Hour)); err != nil {
					app.log.Warn("eski TCP istatistikleri silinemedi", "hata", err)
				}
			}
		})
	})
	return nil
}
