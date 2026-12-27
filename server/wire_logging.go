package main

// Baslatma adimi: istek/erisim/MCP kayit hatlari (bkz. docs/mimari-baslatma.md).

import (
	"context"
	"os"

	"github.com/tkodcumpeg4/zorven/server/accesslog"
	"github.com/tkodcumpeg4/zorven/server/events"
	"github.com/tkodcumpeg4/zorven/server/ingress"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/reqlog"
)

// wireRequestLogs, istek/erisim/MCP kayit hatlarini kurar: bellek halkasi, govde yakalama deposu,
// olay yayincisi ve toplu yazicilar (persister'lar kapanista persistWG ile beklenir).
func (app *serverDeps) wireRequestLogs() error {
	ctx := app.ctx
	app.requests = reqlog.New(5000)
	app.captures = reqlog.NewCaptureStore(0)                     // FAZ 2: opt-in istek yakalama deposu
	setupCaptures(ctx, app.captures, app.st, os.Getenv, app.log) // K2: kalici govde yakalama
	app.broker = events.New()

	// Kalici istek loglari: batch persister Postgres'e yazar. Store
	// desteklemiyorsa ( or. ileride farkli backend) nil kalir.

	app.logPersister = reqlog.NewPersister(func(pctx context.Context, batch []reqlog.Entry) error {
		return app.st.InsertRequestLogs(pctx, batch)
	}, app.log)
	obs.RegisterCounter("zorven_reqlog_persist_dropped_total",
		"kalici yazilamadan atilan istek logu sayisi (kuyruk dolu ya da DB yeniden denemeleri tukendi; artan sayac)",
		func() float64 { return float64(app.logPersister.Dropped()) })
	app.goPersist("reqlog_persister", app.logPersister.Run)

	// MCP tunel modu cagri loglari (yalniz ust veri), toplu yazim.
	app.mcpLogger = ingress.NewMCPLogger(app.st.InsertMCPCalls, app.log)
	app.goPersist("mcp_logger", app.mcpLogger.Run)

	// Ziyaretci erisim olaylari (Basic/OAuth giris istatistikleri): istek
	// yolunu bloklamadan toplu yazilir.
	app.accessPersister = accesslog.NewPersister(func(pctx context.Context, batch []accesslog.Event) error {
		return app.st.InsertAccessEvents(pctx, batch)
	}, app.log)
	app.goPersist("access_persister", app.accessPersister.Run)
	return nil
}
