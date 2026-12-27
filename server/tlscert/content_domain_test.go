package tlscert

import (
	"crypto/tls"
	"testing"

	"github.com/tkodcumpeg4/zorven/server/store"
)

// Kiraci icerik alani (ZORVEN_TUNNEL_DOMAIN) sertifika secimi (docs/tunel-alan-adi-gecisi.md).

func hello(m *DualCertManager, sni string) (*tls.Certificate, error) {
	return m.GetCertificate(&tls.ClientHelloInfo{ServerName: sni})
}

func contentMgr(t *testing.T) (*DualCertManager, *tls.Certificate) {
	t.Helper()
	def := dummyCert("*.zorven.app")
	return NewDualCertManager(def, "zorven.app", []string{"localhost"}, &mockCertStore{hostnames: map[string]store.Hostname{}}, "", nil), def
}

// Icerik alani: ZORVEN_TUNNEL_TLS_* jokeri SNI ile secilir; platform sertifikasi hicbir zaman verilmez.
func TestContentTLS_UsesOwnWildcard(t *testing.T) {
	m, def := contentMgr(t)
	content := dummyCert("*.tenants.example.test")
	m.ContentDomain = "tenants.example.test"
	m.SetContentCert(content)
	for _, sni := range []string{"kisa.tenants.example.test", "api--acme.tenants.example.test", "KISA.tenants.example.test."} {
		if c, err := hello(m, sni); err != nil || c != content {
			t.Errorf("%s icerik jokerini almali: %v", sni, err)
		}
	}
	if c, _ := hello(m, "x.zorven.app"); c != def {
		t.Error("platform adi platform sertifikasini almali")
	}
	if c, err := hello(m, "a.b.tenants.example.test"); err == nil && c != nil {
		t.Error("iki seviyeli icerik adi sertifika almamali")
	}
	// sicak yeniden yukleme
	c2 := dummyCert("*.tenants.example.test")
	m.SetContentCert(c2)
	if c, _ := hello(m, "kisa.tenants.example.test"); c != c2 {
		t.Error("yeniden yuklenen icerik sertifikasi sunulmali")
	}
}

// Icerik alani sertifikasi YUKLU DEGILKEN: ACME/gelistirme sertifikasi ya da platform sertifikasi uretilmez, el sikisma reddedilir.
func TestContentTLS_NoCertRefusesHandshake(t *testing.T) {
	m, def := contentMgr(t)
	m.ContentDomain = "tenants.example.test"
	c, err := hello(m, "kisa.tenants.example.test")
	if err == nil || c != nil {
		t.Fatalf("sertifikasiz icerik alani adi reddedilmeli: %v %v", c, err)
	}
	if c == def {
		t.Fatal("platform sertifikasi verilmemeli")
	}
}

// Ozellik kapaliyken (ContentDomain bos) davranis degismez: bilinmeyen alan adi eski yolda (ozel alan adi) reddedilir.
func TestContentTLS_OffUnchanged(t *testing.T) {
	m, def := contentMgr(t)
	if c, _ := hello(m, "x.zorven.app"); c != def {
		t.Error("platform adi")
	}
	if c, err := hello(m, "kisa.zorven.dev"); err == nil && c != nil {
		t.Error("kapaliyken tanimsiz alan adi sertifika almamali (eski davranis)")
	}
}
