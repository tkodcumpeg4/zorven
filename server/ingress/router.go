// Package ingress, internetten gelen HTTP isteklerini tunele yonlendirir.
package ingress

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
	"github.com/tkodcumpeg4/zorven/server/tunsec"
)

// Router, hostname -> tunel eslestirmesini BELLEKTE tutar.
//
// Neden onbellek: bu sicak yoldur — her HTTP istegi icin calisir.
// Her istekte DB'ye gitmek gereksiz; eslestirmeler nadiren degisir
// (yalnizca admin islemiyle), bu yuzden degisiklikte Reload cagrilir.
type Router struct {
	st store.Store

	mu     sync.RWMutex
	byHost map[string]store.HostRoute // tam eslesme
	wild   map[string]store.HostRoute // "*.example.com" -> ".example.com" anahtariyla

	// traffic (FAZ 6): FQDN -> parse edilmis trafik politikasi. Reload'da BIR KEZ
	// parse edilir; ingress hot-path'i yalnizca hazir struct'i uygular.
	// Yalnizca TrafficEnabled tuneller icin doldurulur.
	traffic map[string]*trafficPolicy

	// paths (FAZ 6.5): host -> yol kurallari (en uzun on-ek once sirali).
	// LookupPath, path bir kurala uyarsa o kuralin route'unu doner; degilse
	// varsayilan (byHost/wild) route'a duser.
	paths map[string][]pathRule

	// mtls (FAZ 6.6): host -> istemci sertifikasi CA havuzu. Yalnizca mTLS etkin
	// hostlar icin doldurulur. TLS GetConfigForClient bu haritayi kullanip ClientAuth
	// ister; diger hostlar etkilenmez.
	mtls map[string]*x509.CertPool

	// policies (FAZ 1 / F04): host -> ona bagli etkin policy'ler (priority artan
	// sirali). Reload'da BIR KEZ derlenir; ingress hot-path yalnizca uygular.
	policies map[string][]*compiledPolicy
	// geo, Geo/IP cozumleyicisi (FAZ 1 Part 2 / F03a). nil ise ozellik kapali;
	// Geo kosullari eslesmez ama istek normal akisina devam eder.
	geo geoLookuper

	// lb (FAZ 4 / F21): saglik tablosu + acik istek sayaclari. Deger alani:
	// router tek sefer kurulur ve pointer ile paylasilir.
	lb lbState
	// lbEntries: tunnelID -> yuk dengeleme gorunumu. Reload'da kurulur; kaydi
	// olmayan tunel eski davranisla (round-robin, saglik denetimi yok) calisir.
	lbEntries map[string]*lbEntry

	// intel, liste tabanli IP bilgisi (tor/hosting/reputation) — F03b-d.
	// nil ise ilgili kosullar eslesmez, istek normal akar.
	intel *ipIntel

	// policyLimiters, mevcut snapshot'in rate_limit limiter'lari. Reload swap'inda
	// artik kullanilmayanlar Close edilir (goroutine sizintisi olmasin).
	policyLimiters []*ratelimit.Limiter

	// limiterCache (O1): host|policy|kural|ozet -> limiter. Reload'lar arasi
	// AYNI kuralin limiter'i (ve sayaclari) korunur; aksi halde her 30 sn'lik
	// yoklama veya herhangi bir kiracinin degisikligi rate_limit'i sifirlardi.
	// Yalnizca Reload icinde (reloadMu altinda) okunur/yazilir.
	limiterCache map[string]*ratelimit.Limiter

	// tunnelPolicies (O4): tunele (tunnel_id ile) baglanmis policy'ler. Yol
	// yonlendirmesiyle baska bir tunele giden istekte hedef tunelin policy'leri
	// de uygulanir.
	tunnelPolicies map[string][]*compiledPolicy

	// mtlsByTunnel: tunnelID -> CA havuzu (mTLS etkin tuneller). Ingress, route
	// mTLS istiyorsa istemci sertifikasini BU havuza gore yeniden dogrular (yol
	// yonlendirmesinde hedef tunelin CA'si host'unkinden farkli olabilir).
	mtlsByTunnel map[string]*x509.CertPool

	// mcp (MCP M3): tunelID -> parse edilmis MCP ayari. Yalniz etkin tuneller.
	mcp map[string]*mcpRoute

	// sec (ZTNA Z3): tunelID -> derlenmis WAF/Geo ayari. Yalniz bir sey acik olan
	// tuneller icin doldurulur; Reload'da BIR KEZ derlenir.
	sec map[string]*tunsec.Compiled
	// SecurityGate, planin WAF block / Geo hakki var mi (Pro+). nil = kapi yok
	// (open core): hicbir sey kisitlanmaz. main.go baslangicta ayarlar.
	SecurityGate func(plan string) bool

	// Hosts (ZORVEN_TUNNEL_DOMAIN): icerik alan adindaki tek etiketli adlari platform adina esler
	// (bkz. tenanthost). nil = kapali (bugunku davranis). Kurulumda bir kez atanir, sonra degismez.
	Hosts *tenanthost.Mapper

	// OnReload (opsiyonel): her Reload denemesinin suresi ve sonucu (gozlemlenebilirlik
	// ve yonlendirme goruntusu icin). main.go bir kez ayarlar; Reload'dan once atanmali.
	OnReload func(d time.Duration, err error)

	// reloadMu, Reload'lari serilestirir (O8): es zamanli iki Reload'dan eski
	// olanin yenisini ezmesi ve limiter onbelleginin yarismasi engellenir.
	reloadMu sync.Mutex

	// Birlestirme: es zamanli Reload isteklerini tek yuklemeye dusurur (O4; bkz. Reload).
	coalesceMu      sync.Mutex
	reloadRunning   bool
	reloadPending   *reloadCall
	reloadLoadCount atomic.Int64 // yapilan tam yukleme sayisi (test/gozlem)
}

// reloadCall, tek bir tam yuklemenin sonucunu bekleyenlerle paylasir.
type reloadCall struct {
	done chan struct{}
	err  error
	ctx  context.Context
}

// pathRule, bir host icin tek bir yol-on-eki -> route eslesmesi.
type pathRule struct {
	prefix string
	route  store.HostRoute
	// traffic, hedef tunelin parse edilmis trafik politikasi (O4); nil olabilir.
	traffic *trafficPolicy
}

func NewRouter(st store.Store) *Router {
	return &Router{
		st:       st,
		byHost:   make(map[string]store.HostRoute),
		wild:     make(map[string]store.HostRoute),
		traffic:  make(map[string]*trafficPolicy),
		paths:    make(map[string][]pathRule),
		mtls:     make(map[string]*x509.CertPool),
		policies: make(map[string][]*compiledPolicy),

		limiterCache:   make(map[string]*ratelimit.Limiter),
		tunnelPolicies: make(map[string][]*compiledPolicy),
		mtlsByTunnel:   make(map[string]*x509.CertPool),
	}
}

// SetGeoResolver, mmdb tabanli Geo cozumleyicisini baglar. Yol bos ise ozellik
// kapali kalir ve nil hata doner — bu bir hata durumu degildir.
// Zorven veritabani DAGITMAZ; yol isletmeciden (ZORVEN_GEOIP_DB) gelir.
func (r *Router) SetGeoResolver(path string) error {
	g, err := newGeoResolver(path)
	if err != nil {
		return err
	}
	r.swapGeo(g)
	return nil
}

// SetGeoPath, ZTNA Z3 icin otomatik yenilenen Geo cozumleyicisini baglar. Dosya
// henuz yoksa hata vermez: belirince (mtime denetimiyle) yuklenir, o zamana dek
// ulke "unknown" sayilir. Dosya yuklu mu bilgisi donerek log'a yazilabilir.
func (r *Router) SetGeoPath(path string) (loaded bool) {
	g := newAutoGeoResolver(path)
	r.swapGeo(g)
	return g.loaded()
}

func (r *Router) swapGeo(g *geoResolver) {
	r.mu.Lock()
	old := r.geo
	if g == nil {
		r.geo = nil
	} else {
		r.geo = g
	}
	r.mu.Unlock()
	if og, ok := old.(*geoResolver); ok {
		og.close()
	}
}

// geoLookup, istemci IP'si icin Geo bilgisini doner (cozucu yoksa ok=false).
func (r *Router) geoLookup(ip string) ipInfo {
	r.mu.RLock()
	g := r.geo
	r.mu.RUnlock()
	if g == nil {
		return ipInfo{}
	}
	return g.lookup(ip)
}

// GeoLoaded, Geo veritabani (mmdb) su an yuklu mu.
func (r *Router) GeoLoaded() bool {
	r.mu.RLock()
	g := r.geo
	r.mu.RUnlock()
	gr, ok := g.(*geoResolver)
	return ok && gr.loaded()
}

// Country, tunsec.CountryResolver uygulamasi: ulke cozulemezse ok=false ("unknown").
func (r *Router) Country(ip string) (string, bool) {
	info := r.geoLookup(ip)
	if !info.ok || info.country == "" {
		return "", false
	}
	return info.country, true
}

// SecurityFor, tunelin derlenmis WAF/Geo ayarini doner (nil = hicbir sey acik degil).
// Plan kapisi (SecurityGate) Reload'da uygulanmistir.
func (r *Router) SecurityFor(tunnelID string) *tunsec.Compiled {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sec[tunnelID]
}

// gateSecurity, planin izin vermedigi kisimlari kapatir: Pro altinda WAF block kipi
// log'a duser, Geo kapanir, bot always -> suspicious, hiz siniri kapanir (log kipi herkese acik). SecurityGate nil ise (open core
// veya kapi yok) hicbir sey kisitlanmaz.
func (r *Router) gateSecurity(plan string, c tunsec.Config) tunsec.Config {
	if r.SecurityGate == nil || r.SecurityGate(plan) {
		return c
	}
	if c.WAF.Mode == tunsec.WAFBlock {
		c.WAF.Mode = tunsec.WAFLog
	}
	c.Geo = tunsec.GeoConfig{}
	// Bot: always -> suspicious; hiz siniri uygulanmaz (ayar silinmez).
	if c.Bot.Mode == tunsec.BotAlways {
		c.Bot.Mode = tunsec.BotSuspicious
	}
	c.Rate.Enabled = false
	return c
}

// SetIPIntel, liste tabanli IP bilgi saglayicilarini baglar.
// Zorven liste DAGITMAZ; kaynaklar isletmeciden gelir.
func (r *Router) SetIPIntel(x *ipIntel) {
	r.mu.Lock()
	r.intel = x
	r.mu.Unlock()
}

// Reload, eslestirmeleri veritabanindan yeniden okur.
// Sunucu acilisinda ve her tunel/ad degisikliginden sonra cagrilir.
//
// Birlestirme (O4): her tunel degisikligi yanittan once TAM tabloyu yukluyor ve tek
// kilit altinda siraya giriyordu; 20 paralel olusturmada 20 tam yukleme siraya dizilip
// bir kismi 120 sn'den fazla bekledi. Simdi: yukleme yokken cagiran hemen yukler; bir
// yukleme surerken gelenler BIR SONRAKI tek yuklemeyi bekler (hepsi ayni sonucu paylasir).
// Garanti korunur: cagiran, degisikligini yazdiktan SONRA baslayan bir yuklemenin
// bitmesini bekler; yani yanit dondugunde degisiklik yonlendirmeye yansimistir.
// N esanli cagri en cok 2 tam yuklemeye (suren + bir sonraki) duser.
//
// ctx yalniz beklemeyi keser; birlestirilmis yukleme ilk bekleyenin baglamindan iptal
// edilmeden (WithoutCancel) calisir ki bir istemcinin vazgecmesi digerlerinin yuklemesini
// bozmasin (sure statement_timeout ile sinirli).
func (r *Router) Reload(ctx context.Context) error {
	r.coalesceMu.Lock()
	if !r.reloadRunning {
		r.reloadRunning = true
		r.coalesceMu.Unlock()
		c := &reloadCall{done: make(chan struct{}), ctx: ctx}
		r.runReload(c)
		return c.err
	}
	c := r.reloadPending
	if c == nil {
		c = &reloadCall{done: make(chan struct{}), ctx: context.WithoutCancel(ctx)}
		r.reloadPending = c
	}
	r.coalesceMu.Unlock()
	select {
	case <-c.done:
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// runReload, c'yi yukler; ardindan bekleyen bir sonraki cagri varsa onu ayri
// goroutine'de baslatir (bu cagiran onun sonucunu beklemeden doner).
func (r *Router) runReload(c *reloadCall) {
	c.err = r.reloadOnce(c.ctx)
	close(c.done)
	r.coalesceMu.Lock()
	next := r.reloadPending
	r.reloadPending = nil
	if next == nil {
		r.reloadRunning = false
		r.coalesceMu.Unlock()
		return
	}
	r.coalesceMu.Unlock()
	go r.runReload(next)
}

// reloadOnce, tek bir tam yukleme.
func (r *Router) reloadOnce(ctx context.Context) (err error) {
	r.reloadLoadCount.Add(1)
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()
	if hook := r.OnReload; hook != nil {
		started := time.Now()
		defer func() { hook(time.Since(started), err) }()
	}

	// TUM kiracilarin yonlendirmeleri: gelen istek yalnizca hostname tasir;
	// hangi kiraciya ait oldugunu ancak bu tablodan ogreniriz.
	routes, err := r.st.ListHostRoutes(ctx)
	if err != nil {
		return err
	}

	next := make(map[string]store.HostRoute, len(routes))
	nextWild := make(map[string]store.HostRoute)
	nextTraffic := make(map[string]*trafficPolicy)
	nextMTLS := make(map[string]*x509.CertPool)
	nextMTLSByTunnel := make(map[string]*x509.CertPool)
	addTunnelCA := func(rt store.HostRoute) *x509.CertPool {
		if !rt.MTLSEnabled || strings.TrimSpace(rt.MTLSCAPem) == "" {
			return nil
		}
		if pool, ok := nextMTLSByTunnel[rt.TunnelID]; ok {
			return pool
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(rt.MTLSCAPem)) {
			return nil
		}
		nextMTLSByTunnel[rt.TunnelID] = pool
		return pool
	}
	nextMCP := make(map[string]*mcpRoute)
	nextSec := make(map[string]*tunsec.Compiled)
	addSec := func(rt store.HostRoute) {
		if len(rt.SecurityConfig) == 0 {
			return
		}
		if _, done := nextSec[rt.TunnelID]; done {
			return
		}
		if c := tunsec.Compile(r.gateSecurity(rt.Plan, tunsec.Parse(rt.SecurityConfig))); c != nil {
			nextSec[rt.TunnelID] = c
		}
	}
	for _, rt := range routes {
		addSec(rt)
		if m := buildMCPRoute(rt); m != nil {
			nextMCP[rt.TunnelID] = m
		}
		h := normalizeHost(rt.FQDN)
		// Trafik politikasini BIR KEZ parse et (yalnizca etkinse).
		if rt.TrafficEnabled {
			if tp := parseTrafficPolicy(rt.TrafficConfig); tp != nil {
				nextTraffic[h] = tp
			}
		}
		// mTLS: CA PEM'i BIR KEZ parse et (yalnizca etkin + gecerli CA ise).
		if pool := addTunnelCA(rt); pool != nil {
			nextMTLS[h] = pool
		}
		if suffix, ok := strings.CutPrefix(h, "*."); ok {
			// "*.example.com" -> ".example.com" olarak saklanir; arama sirasinda
			// aday hostname'in bu son ekle bitip bitmedigine bakilir.
			nextWild["."+suffix] = rt
			continue
		}
		next[h] = rt
	}

	// Web door hostname'leri (ham TCP/UDP tuneli kapilari). Gercek bir kayit ayni
	// adi zaten tasiyorsa o kazanir (kapi adi hicbir zaman bir tuneli golgelemez).
	// Okunamazsa kapilar bu turda yoktur (404); ham port grant'siz zaten kapali kalir.
	if drs, derr := r.st.ListDoorRoutes(ctx); derr == nil {
		for _, rt := range drs {
			h := normalizeHost(rt.FQDN)
			if _, exists := next[h]; !exists {
				next[h] = rt
			}
		}
	}

	// FAZ 6.5: yol kurallari. Her biri hedef tunelin tam HostRoute'u + PathPrefix.
	// En uzun on-ek once eslessin diye host basina uzunluga gore azalan siralanir.
	nextPaths := make(map[string][]pathRule)
	if pr, perr := r.st.ListPathRouteEntries(ctx); perr == nil {
		for _, rt := range pr {
			if rt.PathPrefix == "" {
				continue
			}
			// O4: yol kuralinin hedef tunelinin trafik politikasi kuralla birlikte
			// tasinir; yola gelen istek varsayilan tunelin degil HEDEF tunelin
			// trafik kurallarini alir. mTLS CA'si da tunel haritasina eklenir.
			var tp *trafficPolicy
			if rt.TrafficEnabled {
				tp = parseTrafficPolicy(rt.TrafficConfig)
			}
			addTunnelCA(rt)
			addSec(rt)
			if m := buildMCPRoute(rt); m != nil {
				nextMCP[rt.TunnelID] = m
			}
			h := normalizeHost(rt.FQDN)
			nextPaths[h] = append(nextPaths[h], pathRule{prefix: rt.PathPrefix, route: rt, traffic: tp})
		}
		for h := range nextPaths {
			rules := nextPaths[h]
			sort.SliceStable(rules, func(i, j int) bool {
				return len(rules[i].prefix) > len(rules[j].prefix)
			})
			nextPaths[h] = rules
		}
	}

	// FAZ 1 (F04): policy'ler. Etkin policy'ler host cozumuyle okunur; her host icin
	// priority artan sirali derlenir. rate_limit limiter'lari burada olusur.
	nextPolicies := make(map[string][]*compiledPolicy)
	nextTunnelPolicies := make(map[string][]*compiledPolicy)
	var nextLimiters []*ratelimit.Limiter
	nextLimCache := make(map[string]*ratelimit.Limiter)
	proutes, policyErr := r.st.ListPolicyRoutes(ctx)
	if policyErr == nil {
		// {{secret:ad}} referanslari BURADA, derleme zamaninda cozulur (FAZ 1 Part 2 / S0).
		// Istek basina cozmek DB turu demek olurdu; sicak yol kurali bunu yasakliyor.
		// Ayni kiraci/proje/ad ucusu tekrar sorgulanmasin diye kucuk bir onbellek tutulur.
		secCache := make(map[string]string)
		resolveRefs := func(pol store.Policy) map[string]string {
			refs := policySecretRefs(pol.Config)
			if len(refs) == 0 {
				return nil
			}
			out := make(map[string]string, len(refs))
			for _, name := range refs {
				ck := pol.TenantID + "/" + pol.ProjectID + "/" + name
				if v, ok := secCache[ck]; ok {
					if v != "" {
						out[name] = v
					}
					continue
				}
				v, err := r.st.ResolveSecret(ctx, pol.TenantID, pol.ProjectID, name)
				if err != nil || v == "" {
					// Cozulemeyen referans: onbellege bos yaz, kural compileAction'da dusecek.
					secCache[ck] = ""
					continue
				}
				secCache[ck] = v
				out[name] = v
			}
			return out
		}
		// Ayni policy+tunel bagi birden cok host'a cozulur; tunel haritasina
		// bir kez eklensin.
		seenTunnelPol := make(map[string]bool)
		for _, prt := range proutes {
			h := normalizeHost(prt.Host)
			pol := prt.Policy
			mk := func(idx int, rule rawPolicyRule, perSecond float64, burst int) *ratelimit.Limiter {
				key := limiterCacheKey(h, pol.ID, idx, rule)
				if lim, ok := nextLimCache[key]; ok {
					return lim
				}
				lim, ok := r.limiterCache[key]
				if !ok {
					lim = ratelimit.New(perSecond, burst)
				}
				nextLimCache[key] = lim
				return lim
			}
			cp, _ := compilePolicyWith(pol.Config, pol.Priority, resolveRefs(pol), mk)
			if cp == nil {
				continue
			}
			cp.id = pol.ID
			nextPolicies[h] = append(nextPolicies[h], cp)
			if prt.TunnelID != "" && !seenTunnelPol[prt.TunnelID+"|"+pol.ID] {
				seenTunnelPol[prt.TunnelID+"|"+pol.ID] = true
				nextTunnelPolicies[prt.TunnelID] = append(nextTunnelPolicies[prt.TunnelID], cp)
			}
		}
		// Host/tunel basina priority artan sirala (kucuk once uygulanir).
		for _, m := range []map[string][]*compiledPolicy{nextPolicies, nextTunnelPolicies} {
			for k := range m {
				list := m[k]
				sort.SliceStable(list, func(i, j int) bool { return list[i].priority < list[j].priority })
				m[k] = list
			}
		}
		for _, lim := range nextLimCache {
			nextLimiters = append(nextLimiters, lim)
		}
	}

	// Yuk dengeleme (F21): kayitlar BIR KEZ okunur. Okunamazsa ESKI gorunum
	// korunur (fail-stale): gecici bir DB hatasi saglik denetimini kapatmasin.
	nextLB, lbErr := r.buildLBEntries(ctx, routes)

	r.mu.Lock()
	if lbErr == nil {
		r.lbEntries = nextLB
	}
	r.byHost = next
	r.wild = nextWild
	r.mcp = nextMCP
	r.sec = nextSec
	r.traffic = nextTraffic
	r.paths = nextPaths
	r.mtls = nextMTLS
	r.mtlsByTunnel = nextMTLSByTunnel
	var oldLimiters []*ratelimit.Limiter
	if policyErr == nil {
		r.policies = nextPolicies
		r.tunnelPolicies = nextTunnelPolicies
		oldLimiters = r.policyLimiters
		r.policyLimiters = nextLimiters
	}
	// policyErr != nil: policy tablosu okunamadi. ESKI policy snapshot'i korunur
	// (fail-stale, O8); bos haritaya gecmek tum deny/waf kurallarini sessizce
	// kaldirirdi (fail-open).
	r.mu.Unlock()

	if policyErr == nil {
		// Yalnizca ARTIK kullanilmayan limiter'lari kapat (janitor goroutine'leri
		// dursun); yeni snapshot'a tasinanlar sayaclariyla calismaya devam eder.
		for _, lim := range oldLimiters {
			if !limiterIn(nextLimCache, lim) {
				lim.Close()
			}
		}
		r.limiterCache = nextLimCache
	}
	return nil
}

// limiterCacheKey, rate_limit limiter'inin Reload'lar arasi kimligi:
// host + policy id + kural sirasi + kuralin icerik ozeti. Kural (match/action)
// degisirse ozet degisir ve yeni (sifir sayacli) limiter olusur.
func limiterCacheKey(host, policyID string, ruleIdx int, rule rawPolicyRule) string {
	b, _ := json.Marshal(rule)
	sum := sha256.Sum256(b)
	return host + "|" + policyID + "|" + strconv.Itoa(ruleIdx) + "|" + hex.EncodeToString(sum[:8])
}

func limiterIn(m map[string]*ratelimit.Limiter, lim *ratelimit.Limiter) bool {
	for _, v := range m {
		if v == lim {
			return true
		}
	}
	return false
}

// MTLSFor, verilen hostname icin mTLS etkin mi ve imzalayan CA havuzu nedir.
// TLS GetConfigForClient bunu kullanir. Etkin degilse (nil, false).
func (r *Router) MTLSFor(host string) (*x509.CertPool, bool) {
	h := normalizeHost(host)
	r.mu.RLock()
	defer r.mu.RUnlock()
	h = r.keyLocked(h)
	if pool, ok := r.mtls[h]; ok {
		return pool, true
	}
	return nil, false
}

// LookupPath, Host + istek yoluna gore yonlendirmeyi doner (FAZ 6.5). Once host
// icin tanimli yol kurallari (en uzun eslesen on-ek) denenir; hicbiri uymazsa
// varsayilan route'a (Lookup) duser.
func (r *Router) LookupPath(host, path string) (store.HostRoute, bool) {
	if act, _ := r.Legacy(host); act != tenanthost.LegacyServe {
		return store.HostRoute{}, false
	}
	if rule, ok := r.pathRuleFor(host, path); ok {
		return rule.route, true
	}
	return r.Lookup(host)
}

// pathRuleFor, host+yol icin eslesen yol kuralini doner. Yol once canonicalPath
// ile normalize edilir: "//api/x" veya "/./api" de "/api" kuralina gider
// (backend'in gorecegi yolla ayni karar).
func (r *Router) pathRuleFor(host, path string) (pathRule, bool) {
	h := normalizeHost(host)
	cp := canonicalPath(path)
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, pr := range r.paths[r.keyLocked(h)] {
		if pathMatches(cp, pr.prefix) {
			return pr, true
		}
	}
	return pathRule{}, false
}

// trafficForRoute, istegin gercekte gidecegi route'un trafik politikasi (O4):
// yol kuralindan geldiyse hedef tunelinki, degilse host'unki.
func (r *Router) trafficForRoute(host string, rt store.HostRoute, path string) *trafficPolicy {
	if rt.PathPrefix != "" {
		if rule, ok := r.pathRuleFor(host, path); ok && rule.route.TunnelID == rt.TunnelID {
			return rule.traffic
		}
	}
	return r.trafficFor(host)
}

// tunnelCAPool, mTLS etkin tunelin CA havuzu.
func (r *Router) tunnelCAPool(tunnelID string) (*x509.CertPool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.mtlsByTunnel[tunnelID]
	return p, ok
}

// pathMatches, istek yolunun bir on-ek kuralina uyup uymadigi. Tam segment
// eslesmesi: "/api" kurali "/api" ve "/api/..." ile eslesir, "/apix" ile ESLESMEZ.
func pathMatches(path, prefix string) bool {
	if prefix == "" || prefix == "/" {
		return true
	}
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	// Segment siniri: prefix'ten sonra ya son ya da '/' gelmeli.
	if len(path) == len(prefix) {
		return true
	}
	return path[len(prefix)] == '/'
}

// trafficFor, hostname'e karsilik gelen parse edilmis trafik politikasini doner
// (yoksa nil). Tam eslesme wildcard'i yener (Lookup ile ayni oncelik).
func (r *Router) trafficFor(host string) *trafficPolicy {
	h := normalizeHost(host)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if tp, ok := r.traffic[r.keyLocked(h)]; ok {
		return tp
	}
	return nil
}

// Lookup, Host basligina karsilik gelen yonlendirmeyi doner.
//
// Oncelik: TAM eslesme her zaman wildcard'i yener. Boylece "*.example.com"
// tanimliyken "api.example.com" icin ozel bir tunel eklenebilir.
func (r *Router) Lookup(host string) (store.HostRoute, bool) {
	h := normalizeHost(host)

	r.mu.RLock()
	defer r.mu.RUnlock()

	if rt, ok := r.byHost[h]; ok {
		// Platform alanindaki kiraci adi emekliye ayrildiysa (ZORVEN_TUNNEL_LEGACY_MODE) bu ad cozulmez:
		// HTTP isleyicisi yonlendirmeyi/404'u Legacy ile kendisi uretir, ham (SNI) baglanti kapanir.
		if act, _ := r.legacyLocked(h, rt); act != tenanthost.LegacyServe {
			return store.HostRoute{}, false
		}
		return rt, true
	}
	// Icerik alani (ZORVEN_TUNNEL_DOMAIN): <etiket>.<icerik> -> <etiket>.<platform> ayni rota.
	if alt, ok := r.aliasLocked(h); ok {
		if rt, found := r.byHost[alt]; found {
			return rt, true
		}
	}

	// Wildcard: DNS semantigi geregi "*.example.com" TAM OLARAK BIR etiket
	// esler — "api.example.com" eslesir, "a.b.example.com" ESLESMEZ.
	// Ayrica cipla "example.com" da eslesmez.
	if i := strings.Index(h, "."); i >= 0 {
		if rt, ok := r.wild[h[i:]]; ok {
			return rt, true
		}
	}
	return store.HostRoute{}, false
}

// aliasLocked, h icerik alaninda tek etiketli rezerve olmayan bir adsa ve platform karsiligi bir rotaya
// sahipse karsiligini doner. Cagiran r.mu'yu tutar.
func (r *Router) aliasLocked(h string) (string, bool) {
	if r.Hosts == nil {
		return "", false
	}
	alt, ok := r.Hosts.ToPlatform(h)
	if !ok {
		return "", false
	}
	if _, found := r.byHost[alt]; found {
		return alt, true
	}
	return "", false
}

// keyLocked, host'a bagli tablolarin (yol kurallari, trafik, mTLS, policy) anahtari: tam rota
// varsa host'un kendisi, yoksa icerik alani esleme karsiligi. Cagiran r.mu'yu tutar.
func (r *Router) keyLocked(h string) string {
	if r.Hosts == nil {
		return h
	}
	if _, ok := r.byHost[h]; ok {
		return h
	}
	if alt, ok := r.aliasLocked(h); ok {
		return alt
	}
	return h
}

// Legacy, host platform alanindaki bir kiraci adinin TAM karsiligiysa emeklilik kararini doner
// (tenanthost.LegacyAction): LegacyServe disinda bir deger, bu adin platform alaninda artik sunulmadigini
// soyler; primary yonlendirme hedefidir ("<etiket>.<icerik>"). Rotasi olmayan ya da icerik alanindaki
// hostlar icin her zaman LegacyServe.
func (r *Router) Legacy(host string) (tenanthost.LegacyMode, string) {
	if r.Hosts == nil {
		return tenanthost.LegacyServe, ""
	}
	h := normalizeHost(host)
	r.mu.RLock()
	defer r.mu.RUnlock()
	rt, ok := r.byHost[h]
	if !ok {
		return tenanthost.LegacyServe, ""
	}
	return r.legacyLocked(h, rt)
}

// legacyLocked: cagiran r.mu'yu tutar.
func (r *Router) legacyLocked(h string, rt store.HostRoute) (tenanthost.LegacyMode, string) {
	if r.Hosts == nil {
		return tenanthost.LegacyServe, ""
	}
	return r.Hosts.LegacyActionFor(h, rt.HostCreatedAt, rt.TenantID)
}

// ViaContent, istek kiraci adinin ICERIK alanindaki karsiligindan mi geldi ("foo.zorven.dev" -> kayitli
// "foo.zorven.app"). Istek gunlugu bununla hangi alan adinin kullanildigini kaydeder (emeklilik olcumu).
func (r *Router) ViaContent(host string) bool {
	if r.Hosts == nil {
		return false
	}
	h := normalizeHost(host)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.byHost[h]; ok {
		return false
	}
	_, ok := r.aliasLocked(h)
	return ok
}

// CanonHost, host'un depodaki (platform alani) adini doner: kayitli rotasi olan icerik alani adi icin
// platform karsiligi, aksi halde normalize edilmis host. Gunluk, kotuye kullanim bildirimi ve metrik
// anahtarlari bununla iki adi AYNI ozneye baglar.
func (r *Router) CanonHost(host string) string {
	h := normalizeHost(host)
	if r.Hosts == nil {
		return h
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.keyLocked(h)
}

// normalizeHost, Host basligini karsilastirilabilir hale getirir:
// port atilir, kucuk harfe cevrilir, sondaki nokta silinir.
//
// DNS buyuk/kucuk harf duyarsizdir; "API.Example.com:8443" ile
// "api.example.com" ayni tunele isaret etmelidir.
func normalizeHost(host string) string {
	// CRLF enjeksiyonu veya null byte asla kabul edilmez
	if strings.ContainsAny(host, "\r\n\x00") {
		return ""
	}
	h := strings.ToLower(strings.TrimSpace(host))
	// Iceride bosluk veya tab bulunamaz
	if strings.ContainsAny(h, " \t") {
		return ""
	}

	// IPv6 koseli parantez: [::1]:8443
	if strings.HasPrefix(h, "[") {
		if end := strings.LastIndex(h, "]"); end > 0 {
			return h[:end+1]
		}
	}
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i+1:], ":") {
		h = h[:i]
	}
	return strings.TrimSuffix(h, ".")
}

// DefaultControlHosts, --control-host verilmediginde kontrol duzlemine
// erisim saglayan adresler. Loopback'i varsayilan olarak dahil ediyoruz cunku
// operator sunucuya cogu zaman 127.0.0.1 uzerinden baglanir; aksi halde kendi
// health ucuna erisemez ve istek sessizce ingress'e duserdi.
//
// Uretimde --control-host acikca verilir ve YALNIZCA o deger gecerli olur.
var DefaultControlHosts = []string{"localhost", "127.0.0.1", "[::1]"}

// HostMatchesAny, Host basliginin kontrol hostname'lerinden biriyle eslesip
// eslesmedigini soyler. Port ve buyuk/kucuk harf farklari yok sayilir.
func HostMatchesAny(host string, controlHosts []string) bool {
	h := normalizeHost(host)
	for _, c := range controlHosts {
		if h == normalizeHost(c) {
			return true
		}
	}
	return false
}

// IsIPHost, verilen host veya host:port dizesinin gecerli bir IP adresi (IPv4 veya IPv6)
// olup olmadigini kontrol eder.
func IsIPHost(host string) bool {
	h := normalizeHost(host)
	raw := strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	return net.ParseIP(raw) != nil
}

// buildLBEntries, yuk dengeleme kayitlarini tunel bilgileriyle birlestirir.
// Yonlendirilen (host route'u olan) tuneller icin kayit kurulur; hostname'siz
// rezerve-port ham tuneller rawLBEntries ile eklenir.
func (r *Router) buildLBEntries(ctx context.Context, routes []store.HostRoute) (map[string]*lbEntry, error) {
	cfgs, err := r.st.ListTunnelLBs(ctx)
	if err != nil {
		return nil, err
	}
	if len(cfgs) == 0 {
		return map[string]*lbEntry{}, nil
	}
	byTunnel := make(map[string]store.HostRoute, len(routes))
	for _, rt := range routes {
		if _, ok := byTunnel[rt.TunnelID]; !ok {
			byTunnel[rt.TunnelID] = rt
		}
	}
	out := make(map[string]*lbEntry, len(cfgs))
	var noRoute []store.TunnelLB // host route'u olmayanlar (hostname'siz ham tuneller)
	for _, c := range cfgs {
		rt, ok := byTunnel[c.TunnelID]
		if !ok {
			noRoute = append(noRoute, c)
			continue
		}
		out[c.TunnelID] = &lbEntry{cfg: c, clients: candidateClients(rt), proto: rt.Proto}
	}
	// Hostname'siz rezerve-port TCP/UDP tuneli de replika dagitimi icin ayni
	// ayari kullanir; okunamazsa ESKI gorunum korunur (hata doner).
	if len(noRoute) > 0 {
		raw, err := r.rawLBEntries(ctx, noRoute)
		if err != nil {
			return nil, err
		}
		for id, e := range raw {
			out[id] = e
		}
	}
	return out, nil
}

// lbFor, tunelin yuk dengeleme gorunumu.
func (r *Router) lbFor(tunnelID string) (*lbEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.lbEntries[tunnelID]
	return e, ok
}

// lbSnapshot, saglik denetleyicisi icin tum gorunumlerin kopyasi.
func (r *Router) lbSnapshot() map[string]*lbEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]*lbEntry, len(r.lbEntries))
	for k, v := range r.lbEntries {
		out[k] = v
	}
	return out
}
