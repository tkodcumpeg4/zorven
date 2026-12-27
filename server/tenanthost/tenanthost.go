// Package tenanthost, kiraciya verilen adlarin (tunel, kapi) ikinci bir
// "icerik alan adi" altinda da yanit vermesini ve orada GOSTERILMESINI saglar (ZORVEN_TUNNEL_DOMAIN).
//
// Model: depoda (hostnames tablosu) tek bir ad saklanir ve HER ZAMAN platform alan adi altindadir
// (<etiket>.<platform>). Icerik alan adi (<etiket>.<icerik>) bir ESLEME kuralidir, ayri satir degildir:
// yonlendirici icerik alan adindaki tek etiketli bir adi platform adina cevirip ayni rotayi bulur.
// Boylece geri alma (degiskeni silmek) veri gerektirmez ve mevcut adlar hicbir zaman durmaz.
//
// Tum kod "bu host bizim mi / kiraci hostu mu" sorularini bu paketin tek islevleriyle sorar.
package tenanthost

import (
	"errors"
	"strings"
	"time"
)

// Mapper, platform ve icerik alan adi eslemesidir. nil Mapper = ozellik kapali (tum yontemler guvenli).
// Alanlar kurulumdan sonra DEGISTIRILMEZ (okumalar kilitsizdir); Reserved kurulumda atanir.
type Mapper struct {
	platform string
	content  string

	// Reserved: "<etiket>.<platform>" platformun kendi hostu mu (panel, api, mail, kontrol hostlari ...).
	// nil = yalniz sabit liste.
	Reserved func(platformHost string) bool

	// legacy: kiraci adlarinin PLATFORM alanindaki karsiligina ne yapilacagi (bkz. LegacyMode). Kurulumda
	// SetLegacy ile atanir. keepBefore: bu andan ONCE olusturulan adlar muaftir (her zaman sunulur).
	legacy     LegacyMode
	keepBefore time.Time
	// keepUntil: keepBefore muafiyetinin BITTIGI an (tam kesim). Sifir = muafiyet suresiz (elle kaldirilana kadar).
	// Bu sayede duyurulan kesim gunu sunucu yeniden baslatilmadan kendiliginden uygulanir.
	keepUntil time.Time
	// keepTenants: adlari platform alaninda HER ZAMAN sunulan kiracilar (kesimden de muaf). Anahtar kiraci kimligi.
	keepTenants map[string]bool
	// now: saat (testte degistirilir).
	now func() time.Time
}

// LegacyMode, kiraci adinin platform alanindaki karsiligina ("foo.zorven.app") gelen istege ne yapilir.
type LegacyMode int

const (
	// LegacyServe: bugunku davranis; iki ad ayni yaniti verir (varsayilan).
	LegacyServe LegacyMode = iota
	// LegacyRedirect: HTTP istekleri icerik alanindaki ada kalici (308) yonlendirilir; ham (SNI) baglanti kapanir.
	LegacyRedirect
	// LegacyOff: platform alanindaki ad cozulmez (404 / baglanti kapanir).
	LegacyOff
)

func (l LegacyMode) String() string {
	switch l {
	case LegacyRedirect:
		return "redirect"
	case LegacyOff:
		return "off"
	}
	return "serve"
}

// ParseLegacyMode, ZORVEN_TUNNEL_LEGACY_MODE degerini cozer. Bos = serve.
func ParseLegacyMode(v string) (LegacyMode, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "serve", "on":
		return LegacyServe, nil
	case "redirect":
		return LegacyRedirect, nil
	case "off":
		return LegacyOff, nil
	}
	return LegacyServe, errors.New("ZORVEN_TUNNEL_LEGACY_MODE gecersiz: serve | redirect | off olmali")
}

// ParseLegacyKeepBefore, ZORVEN_TUNNEL_LEGACY_KEEP_BEFORE degerini cozer: RFC3339 ya da YYYY-AA-GG (UTC gun basi).
// Bos = muafiyet yok (sifir zaman).
func ParseLegacyKeepBefore(v string) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, errors.New("ZORVEN_TUNNEL_LEGACY_KEEP_BEFORE gecersiz: RFC3339 ya da YYYY-AA-GG olmali")
}

// SetLegacy, platform alanindaki kiraci adlarinin politikasini atar (kurulumda, bir kez). nil guvenli.
func (m *Mapper) SetLegacy(mode LegacyMode, keepBefore time.Time) {
	if m == nil {
		return
	}
	m.legacy, m.keepBefore = mode, keepBefore
}

// ParseLegacyKeepUntil, ZORVEN_TUNNEL_LEGACY_KEEP_UNTIL degerini cozer (bicim KEEP_BEFORE ile ayni). Bos = sifir.
func ParseLegacyKeepUntil(v string) (time.Time, error) {
	t, err := ParseLegacyKeepBefore(v)
	if err != nil {
		return time.Time{}, errors.New("ZORVEN_TUNNEL_LEGACY_KEEP_UNTIL gecersiz: RFC3339 ya da YYYY-AA-GG olmali")
	}
	return t, nil
}

// ParseLegacyKeepTenants, ZORVEN_TUNNEL_LEGACY_KEEP_TENANTS degerini cozer: virgulle ayrilmis kiraci kimlikleri.
// Bosluk iceren ya da bos kalan oge hatadir (yanlis yazilan bir kimlik sessizce yok sayilmasin).
func ParseLegacyKeepTenants(v string) ([]string, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSpace(p)
		if p == "" || strings.ContainsAny(p, " \t") {
			return nil, errors.New("ZORVEN_TUNNEL_LEGACY_KEEP_TENANTS gecersiz: virgulle ayrilmis kiraci kimlikleri olmali")
		}
		out = append(out, p)
	}
	return out, nil
}

// SetLegacyExemptions, emeklilik politikasinin iki istisnasini atar (kurulumda, bir kez). nil guvenli.
// keepUntil: keepBefore muafiyeti bu andan itibaren uygulanmaz (sifir = suresiz). tenants: adlari her zaman
// sunulan kiracilar (kesimden sonra da).
func (m *Mapper) SetLegacyExemptions(keepUntil time.Time, tenants []string) {
	if m == nil {
		return
	}
	m.keepUntil = keepUntil
	m.keepTenants = nil
	if len(tenants) > 0 {
		m.keepTenants = make(map[string]bool, len(tenants))
		for _, t := range tenants {
			m.keepTenants[t] = true
		}
	}
}

// LegacyExemptions, gecerli istisnalar (gunluk ve tani icin).
func (m *Mapper) LegacyExemptions() (keepUntil time.Time, tenants int) {
	if m == nil {
		return time.Time{}, 0
	}
	return m.keepUntil, len(m.keepTenants)
}

// Legacy, gecerli politika ve muafiyet ani (kapaliysa serve, sifir zaman).
func (m *Mapper) Legacy() (LegacyMode, time.Time) {
	if !m.Enabled() {
		return LegacyServe, time.Time{}
	}
	return m.legacy, m.keepBefore
}

// LegacyAction, platform alanindaki saklanan ad (fqdn, kucuk harf) icin karar: sunulsun mu, yonlendirilsin mi,
// kapali mi. createdAt adin olusturulma ani; SIFIR ise (bilinmiyor: bellek ici rota, kenar dugumu esitlemesi)
// ad muaf sayilir (hata durumunda calisan adres kesilmez). primary yonlendirme hedefinin hostudur.
// Ozellik kapali, ad platform altinda tek etiketli degil ya da etiket rezerve ise
// her zaman LegacyServe doner (o adin icerik alaninda karsiligi yoktur).
func (m *Mapper) LegacyAction(fqdn string, createdAt time.Time) (action LegacyMode, primary string) {
	return m.LegacyActionFor(fqdn, createdAt, "")
}

// LegacyActionFor, LegacyAction'in kiraciyi da bilen hali. Iki istisna daha uygular: tenantID muaf kiracilar
// listesindeyse (SetLegacyExemptions) ad her zaman sunulur; keepBefore muafiyeti keepUntil aninda sona erer
// (o andan sonra eski adlar da politikaya girer). tenantID bos ise kiraci istisnasi uygulanmaz.
func (m *Mapper) LegacyActionFor(fqdn string, createdAt time.Time, tenantID string) (action LegacyMode, primary string) {
	if !m.Enabled() || m.legacy == LegacyServe {
		return LegacyServe, ""
	}
	p, also := m.Primary(fqdn)
	if also == "" && p == fqdn {
		return LegacyServe, ""
	}
	if createdAt.IsZero() || (tenantID != "" && m.keepTenants[tenantID]) {
		return LegacyServe, ""
	}
	if !m.keepBefore.IsZero() && createdAt.Before(m.keepBefore) {
		now := time.Now
		if m.now != nil {
			now = m.now
		}
		if m.keepUntil.IsZero() || now().Before(m.keepUntil) {
			return LegacyServe, ""
		}
	}
	return m.legacy, p
}

// staticReserved, her iki alan adinda da asla kiraci icerigine cozulmeyen etiketler.
// Altyapi/hesap/guven sozcukleri; "edge*", "ns*" onek kurallariyla da denetlenir.
var staticReserved = map[string]bool{
	"www": true, "panel": true, "mail": true, "api": true, "app": true, "admin": true, "login": true,
	"signin": true, "auth": true, "account": true, "billing": true, "pay": true, "payment": true,
	"secure": true, "security": true, "support": true, "help": true, "status": true, "docs": true,
	"blog": true, "cdn": true, "static": true, "assets": true, "analytics": true, "smtp": true,
	"imap": true, "pop": true, "mx": true, "ns": true, "ns1": true, "ns2": true, "ftp": true,
	"ssh": true, "vpn": true, "zorven": true, "root": true, "test": true, "staging": true,
	"dev": true, "localhost": true,
	"cname": true, "autoconfig": true, "autodiscover": true, "mta-sts": true, "door4": true, "door6": true,
	"tunnel": true, "access": true, "hosting": true, "sites": true, "download": true, "downloads": true,
	"install": true, "updates": true, "cluster": true, "node": true, "origin": true, "primary": true,
}

// New, ZORVEN_TUNNEL_DOMAIN degerini dogrular ve esleyiciyi kurar. Bos deger = kapali (nil, nil).
// Gecersiz: platform alan adiyla ayni, ona ait alt/ust alan adi, yol/port/bosluk iceren ya da noktasiz deger.
func New(platform, content string) (*Mapper, error) {
	c := clean(content)
	if c == "" {
		return nil, nil
	}
	p := clean(platform)
	if p == "" {
		return nil, errors.New("ZORVEN_TUNNEL_DOMAIN icin platform alan adi (ZORVEN_PLATFORM_DOMAIN) gerekli")
	}
	if strings.ContainsAny(c, "/: \t*@_") || !strings.Contains(c, ".") || strings.HasPrefix(c, "-") {
		return nil, errors.New("ZORVEN_TUNNEL_DOMAIN gecersiz: yalniz bir alan adi olmali (ornek: zorven.dev)")
	}
	if c == p {
		return nil, errors.New("ZORVEN_TUNNEL_DOMAIN platform alan adiyla ayni olamaz")
	}
	if strings.HasSuffix(c, "."+p) || strings.HasSuffix(p, "."+c) {
		return nil, errors.New("ZORVEN_TUNNEL_DOMAIN platform alan adinin alt ya da ust alan adi olamaz")
	}
	return &Mapper{platform: p, content: c}, nil
}

func clean(s string) string { return strings.ToLower(strings.Trim(strings.TrimSpace(s), ".")) }

// Enabled, ozellik acik mi (nil guvenli).
func (m *Mapper) Enabled() bool { return m != nil && m.content != "" }

// Content, icerik alan adi ("" = kapali).
func (m *Mapper) Content() string {
	if m == nil {
		return ""
	}
	return m.content
}

// Platform, platform alan adi.
func (m *Mapper) Platform() string {
	if m == nil {
		return ""
	}
	return m.platform
}

// ReservedLabel, etiket her iki alan adinda da kiraci icerigine cozulmemeli mi: sabit liste, "edge*" ve "door4/6" benzeri onekler, ve platform hostlari.
func (m *Mapper) ReservedLabel(label string) bool {
	l := strings.ToLower(label)
	if l == "" || staticReserved[l] {
		return true
	}
	if strings.HasPrefix(l, "edge") || (strings.HasPrefix(l, "ns") && len(l) <= 4) {
		return true
	}
	if m != nil && m.Reserved != nil && m.platform != "" && m.Reserved(l+"."+m.platform) {
		return true
	}
	return false
}

// singleLabel, host "<etiket>.<alan>" bicimindeyse etiketi doner (tek seviye, bos degil).
func singleLabel(host, domain string) (string, bool) {
	if domain == "" || !strings.HasSuffix(host, "."+domain) {
		return "", false
	}
	l := strings.TrimSuffix(host, "."+domain)
	if l == "" || strings.Contains(l, ".") {
		return "", false
	}
	return l, true
}

// ToPlatform, icerik alanindaki tek etiketli ve rezerve olmayan bir adi platform adina cevirir
// ("foo.zorven.dev" -> "foo.zorven.app"). Kapali, baska alan adi, cok seviyeli ya da rezerve etiket icin ok=false.
// host onceden kucuk harfe cevrilmis ve portsuz olmalidir (yonlendirici normalizeHost).
func (m *Mapper) ToPlatform(host string) (string, bool) {
	if !m.Enabled() {
		return "", false
	}
	l, ok := singleLabel(host, m.content)
	if !ok || m.ReservedLabel(l) {
		return "", false
	}
	return l + "." + m.platform, true
}

// IsContentHost, host icerik alani altinda (apex haric) bir ad mi; rezerve olsa da true doner.
// Panel/CSRF/cerez denetimleri "bu bir kiraci alan adi" sorusunu bununla sorar.
func (m *Mapper) IsContentHost(host string) bool {
	if !m.Enabled() {
		return false
	}
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return strings.HasSuffix(h, "."+m.content)
}

// Primary, saklanan adin (platform altinda) kullaniciya gosterilecek birincil adresini ve (varsa) ikincil
// adresini doner: ozellik aciksa, ad platform altinda tek etiketliyse, etiket rezerve degilse
// birincil "<etiket>.<icerik>", ikincil saklanan ad olur.
// Aksi halde (ozel alan adi, kapali) birincil = ad, ikincil = "".
func (m *Mapper) Primary(fqdn string) (primary, also string) {
	if !m.Enabled() {
		return fqdn, ""
	}
	f := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(fqdn), "."))
	l, ok := singleLabel(f, m.platform)
	if !ok || m.ReservedLabel(l) {
		return fqdn, ""
	}
	return l + "." + m.content, fqdn
}

// Display, Primary gibidir ama API/panel GOSTERIMI icindir: platform alanindaki adlar emekliye ayrilirken
// (LegacyMode serve degilken) ikincil adres gosterilmez; muaf adlar calismaya devam eder ama duyurulmaz.
func (m *Mapper) Display(fqdn string) (primary, also string) {
	primary, also = m.Primary(fqdn)
	if also != "" && m.legacy != LegacyServe {
		also = ""
	}
	return primary, also
}

// PrimaryOnly, Primary'nin yalniz birincil degeri.
func (m *Mapper) PrimaryOnly(fqdn string) string {
	p, _ := m.Primary(fqdn)
	return p
}

// Entry, ad raporu girdisi: saklanan bir ad.
type Entry struct {
	FQDN   string `json:"fqdn"`
	Type   string `json:"type,omitempty"`
	Tenant string `json:"tenant,omitempty"`
}

// Report, ZORVEN_TUNNEL_DOMAIN acilmadan once denetlenecek durumlar.
type Report struct {
	Content string `json:"content_domain"`
	// Reserved: platform adlariyla (rezerve etiket) ayni etikete sahip tunel adlari; icerik alaninda
	// ASLA cozulmez ve gosterimde platform adi kalir.
	Reserved []Entry `json:"reserved"`
	Checked  int     `json:"checked"`
}

// BuildReport, saklanan adlar uzerinden raporu uretir. Ozel alan adlari (platform altinda olmayanlar) atlanir.
func (m *Mapper) BuildReport(names []Entry) Report {
	rep := Report{Content: m.Content(), Reserved: []Entry{}}
	plat := m.Platform()
	if plat == "" {
		return rep
	}
	for _, n := range names {
		f := strings.ToLower(strings.TrimSuffix(n.FQDN, "."))
		l, ok := singleLabel(f, plat)
		if !ok {
			continue
		}
		rep.Checked++
		if m.ReservedLabel(l) {
			rep.Reserved = append(rep.Reserved, n)
		}
	}
	return rep
}
