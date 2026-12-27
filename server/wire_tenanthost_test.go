package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/server/tlscert"
)

// ZORVEN_TUNNEL_DOMAIN: bayrak/env cozumu ve sertifika baglama kurallari (wire_tenanthost.go).

func writeWildcardPair(t *testing.T, dir, name, dom string) (certFile, keyFile string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<40))
	tmpl := x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "*." + dom}, DNSNames: []string{"*." + dom, dom},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(key)
	certFile, keyFile = filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		t.Fatal(err)
	}
	return
}

func tenantApp(t *testing.T, content string) *serverDeps {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	def, _ := tls.X509KeyPair(nil, nil)
	app := &serverDeps{ctx: ctx, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	app.platformDomain = "zorven.app"
	app.tunnelDomain = content
	if err := app.wireTenantHosts(); err != nil {
		t.Fatal(err)
	}
	app.dualCertMgr = tlscert.NewDualCertManager(&def, "zorven.app", []string{"localhost"}, nil, "", nil)
	return app
}

func TestWireTenantHostsParsing(t *testing.T) {
	t.Setenv("ZORVEN_TUNNEL_DOMAIN", "")
	if app := tenantApp(t, ""); app.tenantHosts != nil {
		t.Error("bos = kapali")
	}
	t.Setenv("ZORVEN_TUNNEL_DOMAIN", "Zorven.DEV")
	if app := tenantApp(t, ""); !app.tenantHosts.Enabled() || app.tenantHosts.Content() != "zorven.dev" {
		t.Error("env okunmali")
	}
	// bayrak env'i yener
	if app := tenantApp(t, "baska.net"); app.tenantHosts.Content() != "baska.net" {
		t.Error("bayrak > env")
	}
	app := &serverDeps{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	app.platformDomain, app.tunnelDomain = "zorven.app", "zorven.app"
	if err := app.wireTenantHosts(); err == nil {
		t.Error("platform alan adiyla ayni icerik alani baslatmayi reddetmeli")
	}
}

func TestWireTunnelCert(t *testing.T) {
	dir := t.TempDir()
	cf, kf := writeWildcardPair(t, dir, "tenants", "tenants.example.test")

	t.Setenv("ZORVEN_TUNNEL_TLS_CERT", "")
	t.Setenv("ZORVEN_TUNNEL_TLS_KEY", "")
	if err := tenantApp(t, "tenants.example.test").wireTunnelCert(); err == nil {
		t.Error("sertifikasiz ayri icerik alani baslamamali")
	}
	t.Setenv("ZORVEN_TUNNEL_TLS_CERT", cf)
	if err := tenantApp(t, "tenants.example.test").wireTunnelCert(); err == nil {
		t.Error("yalniz sertifika (anahtarsiz) reddedilmeli")
	}
	t.Setenv("ZORVEN_TUNNEL_TLS_KEY", filepath.Join(dir, "yok.key"))
	if err := tenantApp(t, "tenants.example.test").wireTunnelCert(); err == nil {
		t.Error("okunamayan cift reddedilmeli")
	}
	t.Setenv("ZORVEN_TUNNEL_TLS_KEY", kf)
	app := tenantApp(t, "tenants.example.test")
	if err := app.wireTunnelCert(); err != nil {
		t.Fatal(err)
	}
	c, err := app.dualCertMgr.GetCertificate(&tls.ClientHelloInfo{ServerName: "kisa.tenants.example.test"})
	if err != nil || c == nil {
		t.Fatalf("SNI ile icerik jokeri: %v", err)
	}
	def, _ := app.dualCertMgr.GetCertificate(&tls.ClientHelloInfo{ServerName: "localhost"})
	if c == def {
		t.Fatal("platform sertifikasi icerik adina verilmemeli")
	}
}
