package main

// Baslatma adimlari: yonlendirici ve ingress (tunel trafigi) isleyicisi (bkz. docs/mimari-baslatma.md).

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/ingress"
	"github.com/tkodcumpeg4/zorven/server/obs"
)

// wireRouter, yonlendiriciyi (router) kurar; Geo/IP veritabanlarini ve IP listelerini yukler, ilk
// yonlendirme tablosunu okur ve aktif saglik denetleyicisini baslatir.
func (app *serverDeps) wireRouter() error {
	ctx := app.ctx
	app.router = ingress.NewRouter(app.st)
	if err := app.wireTenantHosts(); err != nil {
		return err
	}
	app.router.Hosts = app.tenantHosts

	// Geo/IP (FAZ 1 Part 2 / F03a). Zorven veritabani DAGITMAZ; yol
	// isletmeciden gelir. Tanimsizsa ozellik kapali kalir ve Geo kosullari
	// eslesmez — istek normal akisina devam eder.
	// ZTNA Z3: yol ZORVEN_GEOIP_DB (vars. /app/data/GeoLite2-Country.mmdb).
	// Dosya yoksa hata degildir: ulke "unknown" sayilir ve dosya sonradan
	// konursa/degisirse (mtime) yeniden baslatmadan yuklenir. Ag cagrisi YOK.
	geoPath := firstNonEmpty(strings.TrimSpace(os.Getenv("ZORVEN_GEOIP_DB")), defaultGeoIPPath)
	if app.router.SetGeoPath(geoPath) {
		app.log.Info("geoip veritabani yuklendi", "yol", geoPath)
	} else {
		app.log.Info("geoip veritabani yok, ulke 'unknown' sayilacak (dosya konunca otomatik yuklenir)", "yol", geoPath)
	}
	// IP listeleri (F03b/c/d): tor_exit, hosting, reputation. Zorven liste
	// DAGITMAZ; kaynaklar isletmeciden gelir. Tanimsizsa kosullar eslesmez.
	ipCfg := ingress.IPIntelConfig{
		Tor:        ingress.SplitSources(os.Getenv("ZORVEN_IPSET_TOR")),
		Hosting:    ingress.SplitSources(os.Getenv("ZORVEN_IPSET_HOSTING")),
		Reputation: ingress.ParseReputationSources(os.Getenv("ZORVEN_IPSET_REPUTATION")),
		CacheDir:   strings.TrimSpace(os.Getenv("ZORVEN_IPSET_CACHE")),
	}
	if v := strings.TrimSpace(os.Getenv("ZORVEN_IPSET_REFRESH")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			app.log.Warn("ZORVEN_IPSET_REFRESH cozulemedi, varsayilan kullanilacak", "deger", v)
		} else {
			ipCfg.Refresh = d
		}
	}
	if n := app.router.SetupIPIntel(app.cmd.Context(), ipCfg, app.log); n > 0 {
		app.log.Info("ip listeleri etkin", "saglayici_sayisi", n)
	}

	if err := app.router.Reload(app.cmd.Context()); err != nil {
		return fmt.Errorf("tunel eslestirmeleri yuklenemedi: %w", err)
	}

	// Aktif saglik denetleyicisi (FAZ 4 / F21): yalnizca yuk dengeleme
	// kaydinda saglik denetimi acik tunellere istek atar.
	healthChecker := &ingress.HealthChecker{Router: app.router, Hub: app.hub, Log: app.log}
	obs.GoRestart(ctx, app.log, "health_checker", func(ctx context.Context) { healthChecker.Run(ctx) })
	return nil
}

// wireProxy, tunel trafigini isleyen ingress.Handler'i kurar.
func (app *serverDeps) wireProxy() error {
	app.proxy = &ingress.Handler{
		Router: app.router, Hub: app.hub, Log: app.log, ReqLimiter: app.reqLimiter,
		IPFilter:          app.ipFilter,
		ReqLog:            app.requests,
		Events:            app.broker,
		LogPersister:      app.logPersister,
		BandwidthRecorder: app.bandwidthRecorder,
		BandwidthTracker:  app.bandwidthRecorder,
		PlatformDomain:    app.apiSrv.PlatformDomain,
		Captures:          app.captures,
		AbuseReports:      app.st,
		PortHost:          app.portCfg.Host,
		MCPLog:            app.mcpLogger,
	}
	app.apiSrv.Captures = app.captures
	app.apiSrv.MCPProbe = app.proxy.MCPProbe
	return nil
}

// defaultGeoIPPath, ZORVEN_GEOIP_DB tanimsizken aranan MaxMind/DB-IP Country mmdb yolu.
const defaultGeoIPPath = "/app/data/GeoLite2-Country.mmdb"
