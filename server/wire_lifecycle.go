package main

// Baslatma adimlari: sinyal/arka plan baglamlari, sunucunun calistirilmasi ve kapanis (Y6).

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// wireLifecycle, sinyal ve arka plan baglamlarini kurar (Y6: iki ayri baglam; kapanis sirasi icin bkz. runServer).
func (app *serverDeps) wireLifecycle() error {
	// Ctrl+C / SIGTERM ile duzgun kapanis. Iki ayri baglam (Y6):
	//   sigCtx: sinyal geldigi an iptal olur; yalniz dinleyicilerin kapanisini tetikler.
	//   ctx:    arka plan isleri (persister, job, reload, mail). Ana HTTP sunucusu
	//           yoldaki istekleri BITIRDIKTEN sonra iptal edilir; havuz (st.Close,
	//           en ilk defer) en son kapanir. Eskiden tek baglam vardi: sinyalde
	//           isler ve OnTunnelChange'in router.Reload'u hemen olur, RunE donup
	//           havuz kapanir, yoldaki istekler "closed pool" ile 401/403/500 alirdi.
	app.sigCtx, app.stop = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	app.onExit(app.stop)
	app.ctx, app.cancelBG = context.WithCancel(context.Background())
	app.onExit(app.cancelBG)
	// Yerinde guncelleme (SIGUSR2) ve kapanis bekcisi: bkz. reexec.go.
	watchReexec(app.sigCtx, app.stop, app.log)
	watchShutdownDeadline(app.sigCtx, shutdownHardLimit(os.Getenv), app.log)
	return nil
}

// runServer, sunucuyu calistirir ve kapanisi yonetir. Y6 kapanis sirasi: (1) sinyal -> Shutdown, (2) arka plan
// isleri durur ve son toplu yazimlar beklenir, (3) onExit'ler (sinirlayicilar, bant genisligi, EN SON depo).
func (app *serverDeps) runServer() error {
	app.log.Info("sunucu basliyor", "adres", app.addr, "tls", app.useTLS, "depolama", "postgres",
		"control_hosts", app.controlHosts, "surum", buildVersion, "protokol", protocol.Version, "ikili", activeBinary())
	if !app.useTLS {
		app.log.Warn("TLS KAPALI (--allow-insecure) — tunel trafigi SIFRELENMEMIS. " +
			"Yalnizca lokal gelistirme icin.")
	}
	app.log.Info("hiz sinirlari",
		"auth_sn", app.authRate, "auth_burst", app.authBurst,
		"istek_sn", app.reqRate, "istek_burst", app.reqBurst,
		"admin_sn", app.adminRate, "admin_burst", app.adminBurst,
		"argon2_kapasite", auth.GateCapacity())

	if err := app.buildServe(); err != nil {
		return err
	}
	// Y6 kapanis sirasi: (1) sinyal -> Shutdown (yeni baglanti yok, yoldaki istekler
	// biter; 10 sn sonra kalanlar zorla kapanir), (2) arka plan isleri durur ve son
	// toplu yazimlar beklenir, (3) defer'ler: sinirlayicilar, bant genisligi, EN SON
	// havuz (st.Close ilk defer oldugu icin en son calisir).
	go func() {
		<-app.sigCtx.Done()
		obs.SetDraining(true) // /readyz kapanis boyunca 503: dis izleme/yuk dengeleyici trafigi ceker
		// Canli olay akislari (acik panel sekmeleri) hemen sonlansin: Shutdown onlari "yoldaki istek" sayip
		// kapanis suresinin tamamini bekliyordu (yerelde tek acik sekmeyle olculen: 10 sn).
		if app.broker != nil {
			app.broker.Shutdown()
		}
	}()
	srvErr := serveGraceful(app.sigCtx, app.srv, app.serve, shutdownGrace, app.log)
	t0 := time.Now()
	if app.sigCtx.Err() != nil {
		closeAgentSessions(app.hub, 3*time.Second, app.log)
	}
	app.cancelBG()
	t1 := time.Now()
	drained := waitTimeout(&app.persistWG, persistDrainTimeout)
	// Kapanis asamalarinin suresi: uzun kapanisin (canlida 30 sn'yi asip zorla oldurme) hangi asamada gectigini gosterir.
	app.log.Info("kapanis: arka plan yazicilari", "zamaninda", drained, "sure_ms", time.Since(t1).Milliseconds(), "ajan_kapanisi_ms", t1.Sub(t0).Milliseconds())
	return srvErr
}
