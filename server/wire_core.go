package main

// Baslatma adimlari: tunel merkezi, hiz sinirlayicilari, plan/yetki servisi (bkz. docs/mimari-baslatma.md).

import (
	"github.com/tkodcumpeg4/zorven/server/bandwidth"
	"github.com/tkodcumpeg4/zorven/server/entitlements"
	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/tunnel"
)

// wireCore, tunel merkezini (hub), periyodik is kapisini (jobOK) ve IP basina hiz sinirlayicilarini kurar.
func (app *serverDeps) wireCore() error {
	app.hub = tunnel.NewHub()

	// Periyodik isler (acik surum tek dugumdur): kapi hep acik.
	app.jobOK = func() bool { return true }

	app.authLimiter = ratelimit.New(app.authRate, app.authBurst)
	app.onExit(func() { app.authLimiter.Close() })
	app.reqLimiter = ratelimit.New(app.reqRate, app.reqBurst)
	app.onExit(func() { app.reqLimiter.Close() })

	// Yonetim API'si AYRI bir sinirlayici kullanir.
	//
	// Neden auth sinirlayicisi paylasilmaz: o, tunel istemcisinin
	// baglanti denemeleri icin dakikada 10'a ayarli. Dashboard ise
	// sayfa gezinmesi, listeler ve yenilemelerle bundan cok daha fazla
	// istek yapar; paylasilsaydi normal kullanimda 429 alirdi.
	// Yine de sinirsiz degil: admin anahtari da argon2 ile dogrulaniyor.
	app.adminLimiter = ratelimit.New(app.adminRate, app.adminBurst)
	app.onExit(func() { app.adminLimiter.Close() })

	// Public kontrol uclari icin (kimlik dogrulamasiz): masaustu cihaz
	// eslestirme (device code/token) ve kurulum scripti/ikili indirmeleri.
	// IP basina comert ama sinirli: device polling ~3sn'de bir, indirmeler
	// seyrek. Amac user_code brute-force ve indirme selini engellemek.
	app.publicLimiter = ratelimit.New(20, 60)
	app.onExit(func() { app.publicLimiter.Close() })
	return nil
}

// wireEntitlements, plan/yetki servisini ve bant genisligi kayitcisini kurar.
func (app *serverDeps) wireEntitlements() error {
	app.entitlementSvc = entitlements.NewService(app.st)
	// WAF engelleme/Geo/bot tam kipi 2026-12-25'ten beri her planda acik: SecurityGate baglanmaz (nil = kapi yok).
	app.bandwidthRecorder = bandwidth.NewLocalRecorder(app.st)
	app.onExit(func() { app.bandwidthRecorder.Close() })
	return nil
}
