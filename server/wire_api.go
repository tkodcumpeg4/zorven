package main

// Baslatma adimlari: yonetim API'si, rotalari ve kimlik dogrulama ara katmani.

import (
	"os"
	"strings"

	"github.com/tkodcumpeg4/zorven/server/api"
	"github.com/tkodcumpeg4/zorven/server/ipfilter"
	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/rawproxy"
)

// wireAPIServer, yonetim API'sinin (api.Server) kendisini ve tunel-degisim kancalarini kurar.
func (app *serverDeps) wireAPIServer() error {
	ctx := app.ctx
	app.apiSrv = &api.Server{
		OnAPITokenRevoked: mcpIdentityInvalidator(&app.mcpIdent),
		Net:               app.netMgr,
		Store:             app.st, Hub: app.hub, Log: app.requests, Events: app.broker,
		Logger: app.log, Version: buildVersion,
		GitHub: app.github, Sessions: app.sessions,
		Tickets:      api.NewTicketStore(),
		Entitlements: app.entitlementSvc,
		PlatformDomain: strings.ToLower(strings.TrimSpace(
			firstNonEmpty(app.platformDomain, os.Getenv("ZORVEN_PLATFORM_DOMAIN")))),
		PanelHosts:  app.controlHosts,
		TenantHosts: app.tenantHosts,
		// Tunel degisikliginde yonlendirmeyi HEMEN tazele; yonetim API'si
		// artik ayni surecte oldugu icin 10sn yoklamayi beklemeye gerek yok.
		OnTunnelChange: func() {
			if err := app.router.Reload(ctx); err != nil {
				app.log.Warn("tunel eslestirmeleri tazelenemedi", "hata", err)
			}
			if app.rawMgr != nil {
				app.rawMgr.Reload()
			}
		},
		// Plan degisince bant genisligi kota/hiz durumunu hemen yeniden yukle.
		OnPlanChange: app.bandwidthRecorder.Invalidate,
		// FAZ 4 / F21: panel icin canli backend saglik durumu.
		LBHealth: app.router.HealthStatus,
		// FAZ 4 / F24: canli UDP istatistikleri. rawMgr asagida kurulur;
		// istek aninda okunur, o yuzden kapanis nil kontrolu yapar.
		UDPStats: func(tunnelID string) (rawproxy.UDPLiveStats, bool) {
			if app.rawMgr == nil {
				return rawproxy.UDPLiveStats{}, false
			}
			return app.rawMgr.UDPStats(tunnelID)
		},
		TCPStats: func(tunnelID string) (rawproxy.TCPLiveStats, bool) {
			if app.rawMgr == nil {
				return rawproxy.TCPLiveStats{}, false
			}
			return app.rawMgr.TCPStats(tunnelID)
		},
	}
	return nil
}

// wireAPIRoutes, API rotalarini olusturur ve kontrol mux'ina baglar.
func (app *serverDeps) wireAPIRoutes() error {
	app.apiRoutes = app.apiSrv.Routes()
	app.control.Handle("/api/v1/", app.apiRoutes)
	app.control.Handle("/install.sh", app.apiRoutes)
	app.control.Handle("/install.ps1", app.apiRoutes)
	app.control.Handle("/bin/", app.apiRoutes)
	return nil
}

// wireGuardedAPI, IP izin listesi motorunu ve kimlik dogrulama ara katmanini (api.Middleware) kurar.
func (app *serverDeps) wireGuardedAPI() error {
	app.ipFilter = ipfilter.NewEngine(app.st, app.entitlementSvc)
	if err := app.ipFilter.Reload(app.cmd.Context()); err != nil {
		app.log.Warn("ip izin listesi kurallari ilk yuklemede okunamadi", "hata", err)
	}
	app.apiSrv.IPFilter = app.ipFilter

	// /api/v1/* admin anahtariyla korunur; /health ve auth uclari public kalir.
	// GitHub oturum cerezi ve zrv_api_ tokenlari da kabul edilir.
	// apiLimiter, programatik API token'lari icin kiraci basina comert bir
	// hiz siniri (30 rps, burst 60). Normal kullanimi engellemez; kotuye
	// kullanimi ve kazara sonsuz donguleri sinirlar.
	apiLimiter := ratelimit.New(30, 60)
	// Basarisiz (argon2 gerektiren) kimlik denemeleri icin IP basina kota (K1):
	// 20 deneme, sonra 6 sn'de bir. Middleware nil'de ayni varsayilani kendi
	// kurardi; burada acik kurulur ki Close kapanista cagrilsin ve deger tek
	// yerden okunsun.
	authFailLimiter := ratelimit.New(1.0/6, 20)
	app.onExit(func() { authFailLimiter.Close() })

	app.guarded = &api.Middleware{
		Key:            app.key,
		Limiter:        app.adminLimiter,
		APILimiter:     apiLimiter,
		FailLimiter:    authFailLimiter,
		Log:            app.log,
		Next:           app.control,
		Store:          app.st,
		Entitlements:   app.entitlementSvc,
		Sessions:       app.sessions,
		BetterAuth:     app.betterAuthVerifier,
		TrustedHosts:   api.TrustedOriginHosts(app.apiSrv.PlatformDomain, app.controlHosts),
		PlatformDomain: app.apiSrv.PlatformDomain,
		PublicPaths: map[string]bool{
			"/api/v1/health":                 true,
			"/api/v1/status":                 true,
			api.PublicUpdatesPath:            true,
			"/api/v1/openapi.yaml":           true,
			"/api/v1/openapi.en.yaml":        true,
			"/api/v1/auth/config":            true,
			"/api/v1/auth/github/login":      true,
			"/api/v1/auth/github/callback":   true,
			"/api/v1/auth/logout":            true,
			"/api/v1/internal/account/purge": true,
		},
	}
	return nil
}
