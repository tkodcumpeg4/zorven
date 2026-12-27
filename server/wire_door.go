package main

// Baslatma adimi: web ile kapi acma (ham TCP/UDP) servisi.

import (
	"context"
	"errors"
	"os"

	"github.com/tkodcumpeg4/zorven/server/door"
	"github.com/tkodcumpeg4/zorven/server/entitlements"
	"github.com/tkodcumpeg4/zorven/server/obs"
)

// wireDoor, web ile kapi acma servisini (ham TCP/UDP) ve door4/door6 yan kanal hostlarini kurar.
func (app *serverDeps) wireDoor() error {
	ctx := app.ctx
	// Web ile kapi acma (ham TCP/UDP tunelleri): grant onbellegi + reddedilen
	// baglanti sayaclari. Plan kapisi Pro+; rawMgr asagida kurulur, iptalde
	// o IP'nin acik baglantilari kesilir.
	app.doorSvc = door.New(app.st, app.accessPersister, app.log)
	app.doorSvc.Gate = func(gctx context.Context, tenantID string) error {
		err := app.entitlementSvc.CheckFeature(gctx, tenantID, entitlements.FeatureWebDoor)
		var ee *entitlements.EntitlementError
		if errors.As(err, &ee) {
			// Plan reddi (gecici DB hatasindan ayirt edilir).
			return door.ErrNotAvailable
		}
		return err
	}
	app.doorSvc.OnChange = func() {
		if err := app.router.Reload(ctx); err != nil {
			app.log.Warn("tunel eslestirmeleri tazelenemedi", "hata", err)
		}
		if app.rawMgr != nil {
			app.rawMgr.Reload()
		}
	}
	app.doorSvc.OnRevoke = func(tunnelID, ip string) {
		if app.rawMgr != nil {
			app.rawMgr.CloseDoorConns(tunnelID, ip)
		}
	}
	obs.GoRestart(ctx, app.log, "door", func(ctx context.Context) { app.doorSvc.Run(ctx) })
	// Diger IP ailesi yan kanali (door4/door6): tokeni imzalama anahtari asagida
	// (visitorSecret cozuldukten sonra) verilir; hostlar env ile ayarlanir.
	app.doorV4Host, app.doorV6Host = doorAddrHosts(app.apiSrv.PlatformDomain,
		os.Getenv("ZORVEN_DOOR_V4_HOST"), os.Getenv("ZORVEN_DOOR_V6_HOST"))
	app.doorSvc.V4Host, app.doorSvc.V6Host = app.doorV4Host, app.doorV6Host
	app.apiSrv.Door = app.doorSvc
	app.proxy.Door = app.doorSvc
	return nil
}
