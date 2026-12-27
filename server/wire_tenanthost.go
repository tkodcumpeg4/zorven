package main

// Kiraci icerik alan adi (ZORVEN_TUNNEL_DOMAIN): tunel ve kapi adlarinin ikinci bir
// alan adi altinda da yanit vermesi ve orada gosterilmesi (docs/tunel-alan-adi-gecisi.md). Varsayilan BOS =
// bugunku davranis. Ad deposu degismez (adlar platform alani altinda saklanir); esleme tenanthost paketindedir.
//
// Ortam degiskenleri / bayrak:
//
//	ZORVEN_TUNNEL_DOMAIN (--tunnel-domain)  icerik alan adi (ornek: zorven.dev).
//	ZORVEN_TUNNEL_TLS_CERT / _KEY           *.<alan> jokerinin dosya yollari (ikisi birlikte; yoksa sunucu baslamaz).

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
	"github.com/tkodcumpeg4/zorven/server/tlscert"
)

// wireTenantHosts, ZORVEN_TUNNEL_DOMAIN'i okur ve esleyiciyi kurar (kapaliysa nil). wireRouter'dan once cagrilir.
func (app *serverDeps) wireTenantHosts() error {
	plat := firstNonEmpty(app.platformDomain, os.Getenv("ZORVEN_PLATFORM_DOMAIN"))
	m, err := tenanthost.New(plat, firstNonEmpty(app.tunnelDomain, os.Getenv("ZORVEN_TUNNEL_DOMAIN")))
	if err != nil {
		return err
	}
	app.tenantHosts = m
	// Platform alanindaki kiraci adlarini emekliye ayirma (docs/tunel-alan-adi-gecisi.md bolum 12). Gecersiz
	// deger sunucuyu BASLATMAZ: yanlis yazilmis bir politika sessizce "serve" sayilmasin.
	mode, err := tenanthost.ParseLegacyMode(os.Getenv("ZORVEN_TUNNEL_LEGACY_MODE"))
	if err != nil {
		return err
	}
	keep, err := tenanthost.ParseLegacyKeepBefore(os.Getenv("ZORVEN_TUNNEL_LEGACY_KEEP_BEFORE"))
	if err != nil {
		return err
	}
	keepUntil, err := tenanthost.ParseLegacyKeepUntil(os.Getenv("ZORVEN_TUNNEL_LEGACY_KEEP_UNTIL"))
	if err != nil {
		return err
	}
	keepTenants, err := tenanthost.ParseLegacyKeepTenants(os.Getenv("ZORVEN_TUNNEL_LEGACY_KEEP_TENANTS"))
	if err != nil {
		return err
	}
	if !m.Enabled() {
		if mode != tenanthost.LegacyServe {
			app.log.Warn("ZORVEN_TUNNEL_LEGACY_MODE yok sayildi: ZORVEN_TUNNEL_DOMAIN kapali")
		}
		return nil
	}
	m.SetLegacy(mode, keep)
	m.SetLegacyExemptions(keepUntil, keepTenants)
	if mode == tenanthost.LegacyServe {
		app.log.Info("Kiraci icerik alan adi ACIK (adlar iki alan adinda yanit verir)", "icerik_alan_adi", m.Content(), "platform_alan_adi", m.Platform())
		return nil
	}
	muaf := "yok"
	if !keep.IsZero() {
		muaf = keep.Format("2006-01-02T15:04:05Z") + " oncesi olusturulan adlar"
	}
	if !keep.IsZero() && !keepUntil.IsZero() {
		muaf += " (" + keepUntil.Format("2006-01-02T15:04:05Z") + " anina kadar; sonra tam kesim)"
	}
	app.log.Info("Kiraci icerik alan adi ACIK; platform alanindaki kiraci adlari EMEKLI", "icerik_alan_adi", m.Content(),
		"platform_alan_adi", m.Platform(), "kip", mode.String(), "muaf", muaf, "muaf_kiraci_sayisi", len(keepTenants))
	return nil
}

// wireTunnelCert, icerik alani jokerini baglar: ZORVEN_TUNNEL_TLS_CERT/KEY zorunludur.
func (app *serverDeps) wireTunnelCert() error {
	m := app.tenantHosts
	if !m.Enabled() || app.dualCertMgr == nil {
		return nil
	}
	app.dualCertMgr.ContentDomain = m.Content()
	certFile, keyFile := strings.TrimSpace(os.Getenv("ZORVEN_TUNNEL_TLS_CERT")), strings.TrimSpace(os.Getenv("ZORVEN_TUNNEL_TLS_KEY"))
	if certFile == "" && keyFile == "" {
		return errors.New("ZORVEN_TUNNEL_DOMAIN icin ZORVEN_TUNNEL_TLS_CERT ve ZORVEN_TUNNEL_TLS_KEY (joker sertifika) zorunlu")
	}
	if certFile == "" || keyFile == "" {
		return errors.New("ZORVEN_TUNNEL_TLS_CERT ve ZORVEN_TUNNEL_TLS_KEY birlikte verilmeli")
	}
	c, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return fmt.Errorf("icerik alani sertifikasi yuklenemedi: %w", err)
	}
	app.dualCertMgr.SetContentCert(&c)
	rl := &tlscert.FileReloader{CertFile: certFile, KeyFile: keyFile, Apply: app.dualCertMgr.SetContentCert, Log: app.log}
	rl.Prime()
	obs.GoRestart(app.ctx, app.log, "tls_reloader_content", func(ctx context.Context) { rl.Run(ctx, 30*time.Second) })
	app.log.Info("Icerik alani joker sertifikasi yuklendi", "alan_adi", m.Content(), "sertifika", certFile)
	return nil
}
