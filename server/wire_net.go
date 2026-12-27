package main

// Baslatma adimi: Zorven Net (WireGuard) kontrol duzlemi.

import (
	"context"
	"os"

	"github.com/tkodcumpeg4/zorven/server/api"
	"github.com/tkodcumpeg4/zorven/server/netctl"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
)

// wireNet, Zorven Net (WireGuard Mod A) kontrol duzlemini ve STUN/P2P koordinasyonunu kurar.
func (app *serverDeps) wireNet() error {
	ctx := app.ctx
	// Zorven Net (WireGuard Mod A) kontrol duzlemi. Kalicilik Postgres'te
	// (migration 0077); baska depoda bellek ici calisir.
	var netStore netctl.Store = netctl.NewMemStore()
	if pgSt, ok := app.st.(*pgstore.Store); ok {
		netStore = pgSt.Net()
	}
	app.netMgr = netctl.New(netStore, api.NewNetDirectory(app.st), nil, app.log)
	app.netMgr.Usage = app.bandwidthRecorder
	// Ozel ag yoneticisi (WireGuard esleri, IPAM) durumludur: panikte kontrollu cikis.
	obs.GoFatal(ctx, app.log, "net_manager", func(ctx context.Context) { app.netMgr.Run(ctx) })
	setupNetDirect(ctx, app.netMgr, os.Getenv, app.log) // W2: STUN + dogrudan P2P yol koordinasyonu
	return nil
}
