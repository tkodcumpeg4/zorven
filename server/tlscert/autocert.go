package tlscert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tkodcumpeg4/zorven/server/ingress"
	"github.com/tkodcumpeg4/zorven/server/store"
	"golang.org/x/crypto/acme/autocert"
)

// DualCertManager, platform sertifikasi ile on-demand custom domain sertifikalarini
// tek bir GetCertificate icinde birlestirir.
type DualCertManager struct {
	DefaultCert     *tls.Certificate // dogrudan okuma yerine currentDefault() kullanilir
	PlatformDomain  string
	ControlHosts    []string
	Store           store.Store
	AutocertManager *autocert.Manager

	// ContentDomain: kiraci icerik alan adi (ZORVEN_TUNNEL_DOMAIN; tunel adlari).
	// SetContentCert ile yuklenen ikinci joker sunulur. Hicbir durumda platform sertifikasi bu adlara verilmez ve bu adlar icin
	// ad basina ACME yapilmaz.
	ContentDomain string
	contentCert   atomic.Pointer[tls.Certificate]

	mu       sync.RWMutex
	devCerts map[string]*tls.Certificate

	// extraACME, platform alani altinda olup wildcard sertifikanin KAPSAMADIGI
	// (iki+ seviyeli) ve acikca izin verilmis hostlar; kendi Let's Encrypt
	// sertifikalarini alirlar. Ornek: autoconfig.mail.<platform> (mail istemcisi
	// otomatik ayari). *.<platform> yalniz tek seviyeyi kapsar.
	extraACME map[string]bool

	// reloaded, SetDefaultCert ile atomik olarak degistirilen varsayilan sertifika;
	// doluysa DefaultCert alanina gore onceliklidir (kesintisiz yeniden yukleme).
	reloaded atomic.Pointer[tls.Certificate]
	// cacheOnly, edge rolunde ACME baslatmadan yalniz onbellekten sertifika okur.
	cacheOnly autocert.Cache
	cacheMu   sync.Mutex
	cacheHit  map[string]cachedCert
}

// SetExtraACMEHosts, wildcard'in kapsamadigi platform alt hostlarini ACME'ye acar.
// Yalniz PlatformDomain altindaki ve en az iki seviyeli hostlar kabul edilir;
// digerleri sessizce atlanir (tek seviyeliler zaten wildcard'la sunulur).
func (m *DualCertManager) SetExtraACMEHosts(hosts []string) {
	set := make(map[string]bool)
	for _, h := range hosts {
		h = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
		if m.PlatformDomain == "" || !strings.HasSuffix(h, "."+m.PlatformDomain) {
			continue
		}
		if strings.Contains(strings.TrimSuffix(h, "."+m.PlatformDomain), ".") {
			set[h] = true
		}
	}
	m.mu.Lock()
	m.extraACME = set
	m.mu.Unlock()
}

func (m *DualCertManager) isExtraACME(host string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.extraACME[host]
}

func NewDualCertManager(defaultCert *tls.Certificate, platformDomain string, controlHosts []string, st store.Store, acmeEmail string, cache autocert.Cache) *DualCertManager {
	m := &DualCertManager{
		DefaultCert:    defaultCert,
		PlatformDomain: strings.ToLower(strings.TrimSuffix(platformDomain, ".")),
		ControlHosts:   controlHosts,
		Store:          st,
		devCerts:       make(map[string]*tls.Certificate),
	}

	if acmeEmail != "" {
		m.AutocertManager = &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: m.HostPolicy,
			Email:      acmeEmail,
			Cache:      cache,
		}
	}

	return m
}

// HostPolicy, autocert'in yalnizca veritabaninda dogrulanmis custom domainler icin
// sertifika talep etmesini saglar.
func (m *DualCertManager) HostPolicy(ctx context.Context, host string) error {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if m.isExtraACME(host) {
		return nil
	}
	if m.Store == nil {
		return fmt.Errorf("store tanimli degil")
	}
	h, err := m.Store.GetHostnameByFQDN(ctx, host)
	if err != nil || !h.Verified {
		return fmt.Errorf("alan adi dogrulanmadi: %s", host)
	}
	return nil
}

// hasCachedCert, autocert onbelleginde host icin sertifika var mi (RSA/ECDSA anahtarlari).
func (m *DualCertManager) hasCachedCert(ctx context.Context, host string) bool {
	if m.AutocertManager == nil || m.AutocertManager.Cache == nil {
		return false
	}
	for _, k := range []string{host, host + "+rsa"} {
		if _, err := m.AutocertManager.Cache.Get(ctx, k); err == nil {
			return true
		}
	}
	return false
}

// GetCertificate, TLS el sikismasinda SNI'a gore dogru sertifikayi doner.
func (m *DualCertManager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	sni := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hello.ServerName), "."))

	// 1. SNI yoksa, IP ise veya kontrol hostlarindan biri ise varsayilan sertifika:
	if sni == "" || ingress.IsIPHost(sni) || ingress.HostMatchesAny(sni, m.ControlHosts) {
		return m.currentDefault(), nil
	}

	// 2a. Wildcard'in kapsamadigi izinli platform hostu (or. autoconfig.mail.<platform>):
	// ACME varsa kendi sertifikasi; yoksa (gelistirme) on-the-fly self-signed.
	if m.isExtraACME(sni) {
		if m.AutocertManager != nil {
			return m.AutocertManager.GetCertificate(hello)
		}
		return m.getOrCreateDevCert(sni)
	}

	// 2a'. Kiraci icerik alani: ZORVEN_TUNNEL_TLS_CERT/KEY jokeri.
	if c := m.contentCert.Load(); c != nil && m.ContentDomain != "" && coversOneLevel(sni, m.ContentDomain) {
		return c, nil
	}
	// Icerik alani adlari icin ACME / platform sertifikasi / ozel alan adi yolu YOK: joker yoksa el sikisma reddedilir.
	if m.ContentDomain != "" && (sni == m.ContentDomain || strings.HasSuffix(sni, "."+m.ContentDomain)) {
		return nil, fmt.Errorf("icerik alani icin joker sertifika yuklu degil: %s", sni)
	}

	// 2. Platform domaini veya platform alt alani ise varsayilan (wildcard) sertifika:
	if m.PlatformDomain != "" {
		if sni == m.PlatformDomain || strings.HasSuffix(sni, "."+m.PlatformDomain) {
			return m.currentDefault(), nil
		}
	}

	// 3. Aksi halde bu bir CUSTOM DOMAIN'dir:
	if m.Store == nil {
		return nil, fmt.Errorf("custom domain sertifikasi icin store bulunamadi")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	h, err := m.Store.GetHostnameByFQDN(ctx, sni)
	if err != nil || !h.Verified {
		return nil, fmt.Errorf("ozel alan adi bulunamadi veya henuz dogrulanmadi: %s", sni)
	}

	// 4. ACME manager varsa gercek Let's Encrypt sertifikasi uret/al
	// (askidaki domainlerde HostPolicy yalnizca onbellekteki sertifikaya izin verir):
	if m.AutocertManager != nil {
		return m.AutocertManager.GetCertificate(hello)
	}

	// 4b. Edge: ACME baslatilmaz; yalniz birincilin yazdigi veritabani onbelleginden okunur.
	if m.cacheOnly != nil {
		return m.cachedCertFor(ctx, sni)
	}

	// 5. ACME email yapilandirilmamissa (or. lokal test veya gelistirme):
	// On-the-fly self-signed sertifika uret ve onbellekle.
	return m.getOrCreateDevCert(sni)
}

func coversOneLevel(host, domain string) bool {
	if domain == "" || !strings.HasSuffix(host, "."+domain) {
		return false
	}
	return !strings.Contains(strings.TrimSuffix(host, "."+domain), ".")
}

// SetContentCert, icerik alani jokerini (ZORVEN_TUNNEL_TLS_CERT/KEY) baglantilari kesmeden degistirir.
func (m *DualCertManager) SetContentCert(c *tls.Certificate) {
	if c != nil {
		m.contentCert.Store(c)
	}
}

func (m *DualCertManager) getOrCreateDevCert(host string) (*tls.Certificate, error) {
	m.mu.RLock()
	if c, ok := m.devCerts[host]; ok {
		m.mu.RUnlock()
		return c, nil
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()

	if c, ok := m.devCerts[host]; ok {
		return c, nil
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Organization: []string{"Reverse Proxy Shell Custom Domain (Dev)"},
			CommonName:   host,
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(30 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{host},
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}

	cert := &tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
	m.devCerts[host] = cert
	return cert, nil
}
