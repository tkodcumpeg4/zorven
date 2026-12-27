package main

// Baslatma adimlari: TLS fail-closed denetimi ve sertifika yoneticisi (bkz. docs/mimari-baslatma.md).

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
	"github.com/tkodcumpeg4/zorven/server/tlscert"
	"golang.org/x/crypto/acme/autocert"
)

// requireTLS, TLS FAIL-CLOSED denetimini yapar: sertifika yoksa ve --allow-insecure verilmediyse
// sunucu baslamaz. useTLS'i de burada hesaplar.
func (app *serverDeps) requireTLS() error {
	app.useTLS = app.tlsCert != "" && app.tlsKey != ""

	// TLS FAIL-CLOSED: sertifika verilmediyse sunucu BASLAMAZ.
	//
	// Neden varsayilan olarak zorunlu: tunel trafigi kullanicinin
	// tum HTTP istek/yanitlarini tasir. TLS'siz calismak sessizce
	// guvenli olmayan bir kuruluma yol acardi; hata vermek, kazara
	// sifresiz calismaktan iyidir.
	if !app.useTLS && !app.allowInsecure {
		return errors.New(`TLS yapilandirilmadi.

  Sertifika uretin : rpshell-server cert
  Sonra calistirin : rpshell-server serve --tls-cert certs/server.crt --tls-key certs/server.key

Yalnizca lokal gelistirme icin --allow-insecure ile bu kontrolu atlayabilirsiniz.`)
	}
	return nil
}

// wireTLS, sertifika yoneticisini (dosya + ACME), sertifika yenileyiciyi ve srv.TLSConfig'i kurar.
// Mail istemci sunuculari sertifika yoneticisi hazir olunca burada baslatilir.
func (app *serverDeps) wireTLS() error {
	ctx := app.ctx
	if app.useTLS {
		defaultCert, err := tls.LoadX509KeyPair(app.tlsCert, app.tlsKey)
		if err != nil {
			return fmt.Errorf("TLS sertifikasi yuklenemedi: %w", err)
		}
		if len(defaultCert.Certificate) > 0 {
			if leaf, perr := x509.ParseCertificate(defaultCert.Certificate[0]); perr == nil {
				obs.SetCertNotAfter(leaf.NotAfter)
			}
		}
		var autocertCache autocert.Cache
		if pgSt, ok := app.st.(*pgstore.Store); ok {
			autocertCache = pgSt.AutocertCache()
		}
		app.acmeEmail = firstNonEmpty(app.acmeEmail, os.Getenv("ZORVEN_ACME_EMAIL"))
		platDomain := firstNonEmpty(app.platformDomain, os.Getenv("ZORVEN_PLATFORM_DOMAIN"))
		app.dualCertMgr = tlscert.NewDualCertManager(&defaultCert, platDomain, app.controlHosts, app.st, app.acmeEmail, autocertCache)
		if err := app.wireTunnelCert(); err != nil {
			return err
		}
		// Sertifika dosyasi degisince (acme.sh yenilemesi) ya da SIGHUP
		// gelince sunucuyu yeniden baslatmadan yeniden yukle. Tek dugumde de calisir.
		reloader := &tlscert.FileReloader{CertFile: app.tlsCert, KeyFile: app.tlsKey, Apply: app.dualCertMgr.SetDefaultCert, Log: app.log}
		reloader.Prime()
		obs.GoRestart(ctx, app.log, "tls_reloader", func(ctx context.Context) { reloader.Run(ctx, 30*time.Second) })
		app.inboundCertMgr.Store(app.dualCertMgr)

		app.wireMailClient()
		baseNextProtos := []string{"h2", "http/1.1", "acme-tls/1"}
		app.srv.TLSConfig = &tls.Config{
			GetCertificate: app.dualCertMgr.GetCertificate,
			// Custom domain (ozel alan adi) sertifikalari icin TLS-ALPN-01
			// ACME challenge'i: autocert, "acme-tls/1" ALPN'ini gordugunde
			// GetCertificate icinde challenge sertifikasini doner. h2 ve
			// http/1.1 acikca korunur (aksi halde HTTP/2 devre disi kalirdi).
			NextProtos: baseNextProtos,
			// FAZ 6.6 mTLS: yalnizca mTLS ETKIN hostlar icin istemci sertifikasi
			// iste. Diger tum hostlar (panel, marketing, normal tuneller) icin nil
			// doneriz => taban yapilandirma kullanilir, hicbir sey degismez.
			GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
				// B3: ClientHello parmak izi (yalniz tunel hostlari); bot skoru okur.
				if !app.isPlatformHost(hello.ServerName) {
					app.proxy.TLSFP.Record(hello)
				}
				// Platform hostlari (panel vb.) bir kiraci kaydina gore asla
				// istemci sertifikasi istemez (K1: panel DoS / ele gecirme).
				if app.isPlatformHost(hello.ServerName) {
					return nil, nil
				}
				pool, ok := app.router.MTLSFor(hello.ServerName)
				if !ok {
					return nil, nil // taban config: mTLS yok
				}
				return &tls.Config{
					GetCertificate: app.dualCertMgr.GetCertificate,
					NextProtos:     baseNextProtos,
					ClientAuth:     tls.RequireAndVerifyClientCert,
					ClientCAs:      pool,
				}, nil
			},
		}
	}
	return nil
}
