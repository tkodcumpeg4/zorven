package main

// Baslatma adimlari: periyodik arka plan isleri (saklama, uyari, gecici tunel, yoklama).

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/retention"
	"github.com/tkodcumpeg4/zorven/server/store"
)

// wireRetention, plan bazli log saklama temizligini baslatir (acilistan 1 dk sonra, saatlik).
func (app *serverDeps) wireRetention() error {
	ctx := app.ctx
	// Plan bazli log saklama temizligi (acilistan 1 dk sonra, sonra saatlik).
	if pr, ok := app.st.(retention.Pruner); ok {
		obs.GoRestart(ctx, app.log, "retention", func(ctx context.Context) {
			retention.Run(ctx, pr, app.log, time.Minute, time.Hour)
		})
	}
	return nil
}

// wireAPIJobs, API'ye bagli periyodik isleri baslatir: metrik uyari degerlendirici ve kopuk ajan alarmi.
func (app *serverDeps) wireAPIJobs() error {
	ctx := app.ctx
	// FAZ 6.4: metrik uyarı değerlendiricisi (arka planda periyodik).
	app.apiSrv.JobGate = app.jobOK
	obs.GoRestart(ctx, app.log, "alert_evaluator", func(ctx context.Context) { app.apiSrv.RunAlertEvaluator(ctx, time.Minute) })
	// Kopuk ajan operator alarmi (2026-11-07 olayi). ZORVEN_OFFLINE_ALERT_MIN=0 kapatir.
	if w := agentOfflineWatchFromEnv(false, app.hub); w != nil {
		obs.GoRestart(ctx, app.log, "agent_offline_watch", func(ctx context.Context) { app.apiSrv.RunAgentOfflineWatch(ctx, w, time.Minute) })
	}
	return nil
}

// wireEphemeralSweeper, suresi dolan gecici tunelleri isaretleyip silen supurucuyu baslatir.
func (app *serverDeps) wireEphemeralSweeper() error {
	ctx := app.ctx
	// Gecici tunel supurucusu (FAZ 2 / F07): suresi dolan tunelleri
	// dakikada bir kaldirir. Yalnizca gercekten silme olduysa yan etkiler
	// yayilir — bos tur hicbir sey yapmaz. Yan etkiler panelden silmeyle
	// aynidir (apiSrv.TunnelsExpired): router + ham TCP/UDP dinleyicileri
	// tazelenir (suresi dolan ham tunelin portu kapanir), kiraciya
	// tunnel.deleted olayi gider, bagli istemciye guncel config_update itilir.
	// Saklama suresi: ZORVEN_EPHEMERAL_RETAIN (Go suresi, or. 24h; varsayilan 24 saat).
	if v := strings.TrimSpace(os.Getenv("ZORVEN_EPHEMERAL_RETAIN")); v != "" {
		if d, perr := time.ParseDuration(v); perr == nil && d >= 0 {
			store.EphemeralRetain = d
		} else {
			app.log.Warn("ZORVEN_EPHEMERAL_RETAIN gecersiz, varsayilan kullaniliyor", "deger", v)
		}
	}
	// Veri yolu suresi dolmus bir gecici tuneli gordugunde supurucuyu durtar
	// (tamponlu, bloklamaz); pes pese durtmeler tek tura birlesir ve en fazla
	// 2 saniyede bir tur calisir (istek seli supurucuyu DB'ye yuklemesin).
	sweepKick := make(chan struct{}, 1)
	app.proxy.OnExpiredSeen = func() {
		select {
		case sweepKick <- struct{}{}:
		default:
		}
	}
	obs.GoRestart(ctx, app.log, "ephemeral_sweeper", func(ctx context.Context) {
		tk := time.NewTicker(time.Minute)
		defer tk.Stop()
		var lastKick time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			case <-sweepKick:
				if d := 2*time.Second - time.Since(lastKick); d > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(d):
					}
				}
				lastKick = time.Now()
			}
			if !app.jobOK() {
				continue
			}
			// 1) Suresi yeni dolanlar trafige kapanir (silinmez).
			expiredNow, eerr := app.st.ExpireEphemeralTunnels(ctx)
			if eerr != nil {
				app.log.Warn("gecici tunel sureleri isaretlenemedi", "hata", eerr)
			}
			if len(expiredNow) > 0 {
				app.log.Info("gecici tunelin suresi doldu, saklaniyor", "adet", len(expiredNow), "saklama", store.EphemeralRetain.String())
				app.apiSrv.TunnelsExpiredNow(expiredNow)
			}
			// 2) Saklama suresi dolanlar (ve otomatik adlari) silinir.
			deleted, err := app.st.DeleteExpiredTunnels(ctx)
			if err != nil {
				app.log.Warn("gecici tunel supurucusu hata verdi", "hata", err)
			}
			// Hata kismi sonuc dondurmus olabilir: silinmis satirlarin yan
			// etkileri yine de yayilmali (kalan satirlar bir sonraki turda).
			if len(deleted) == 0 {
				continue
			}
			app.log.Info("saklama suresi dolan gecici tunel silindi", "adet", len(deleted))
			app.apiSrv.TunnelsExpired(deleted)
		}
	})
	return nil
}

// wireRoutePoll, yonlendirmeyi 30 sn'de bir yoklayan isi baslatir (ayri surecteki `tunnel add` icin).
func (app *serverDeps) wireRoutePoll() error {
	ctx := app.ctx
	// Tunel eslestirmeleri artik yonetim API'si tarafindan degistigi anda
	// tazeleniyor (api.Server.OnTunnelChange). Yine de dusuk sikliktali bir
	// yoklama tutuluyor: `rpshell-server tunnel add` AYRI bir surecte
	// calisir ve dogrudan veritabanina yazar; o degisikligi yalnizca yoklama
	// yakalar. SQLite WAL es zamanli okuyucu/yaziciya izin verdigi icin guvenli.
	obs.GoRestart(ctx, app.log, "route_poll", func(ctx context.Context) {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := app.router.Reload(ctx); err != nil {
					app.log.Warn("tunel eslestirmeleri yenilenemedi", "hata", err)
				}
			}
		}
	})
	return nil
}
