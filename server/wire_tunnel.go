package main

// Baslatma adimlari: rezerve port havuzu ve ajan tunel isleyicisi.

import (
	"fmt"
	"net/http"

	"github.com/tkodcumpeg4/zorven/server/tunnel"
)

// wirePortPool, rezerve TCP/UDP port havuzunu (ZORVEN_TCP_* env) yukler ve API'ye baglar.
func (app *serverDeps) wirePortPool() error {
	// K3: rezerve TCP/UDP port havuzu (ZORVEN_TCP_* env).
	var perr error
	app.portCfg, perr = loadPortPool(app.apiSrv.PlatformDomain)
	if perr != nil {
		return perr
	}
	app.apiSrv.PortPool = app.portCfg
	for _, sl := range app.portCfg.Slots {
		app.log.Info("rezerve port havuzu yuvasi", "fqdn", sl.Host, "ip", sl.IP,
			"port_araligi", fmt.Sprintf("%d-%d", app.portCfg.Min, app.portCfg.Max),
			"joker_bind", sl.Wildcard, "kaydirma", sl.Offset)
	}
	return nil
}

// wireTunnelHandler, ajan WSS uc noktasini (tunnel.Handler) ve kontrol duzlemi mux'ini kurar.
func (app *serverDeps) wireTunnelHandler() error {
	app.tunnelHandler = &tunnel.Handler{
		Events:         app.broker,
		Store:          app.st,
		Hub:            app.hub,
		Log:            app.log,
		AuthLimiter:    app.authLimiter,
		PlatformDomain: app.apiSrv.PlatformDomain,
		TenantHosts:    app.tenantHosts,
		Entitlements:   app.entitlementSvc,
		OnTunnelChange: app.apiSrv.OnTunnelChange,
		Net:            app.netMgr,
	}

	// Kontrol duzlemi: yalnizca control_hostname uzerinden.
	app.control = http.NewServeMux()
	app.control.Handle("/_tunnel/v1/connect", app.tunnelHandler)
	return nil
}
