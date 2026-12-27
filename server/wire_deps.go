package main

// serve komutunun paylasilan baslatma durumu. Eskiden serveCmd icindeki tek bir closure'un yerel
// degiskenleriydi; simdi tek bir serverDeps'te toplanir ve wire_*.go dosyalarindaki adimlar
// (func (app *serverDeps) wireX() error) bunu sirayla doldurur. Adim sirasi serveCmd'dedir ve
// DAVRANIS GEREGIDIR (log satirlari, arka plan isi baslatma sirasi, kapanis sirasi); bkz.
// docs/mimari-baslatma.md. Yeni bir alt sistem eklerken: wire_<ad>.go olustur, alanlarini
// asagiya yorumlu ekle, adimi serveCmd'deki listeye bagimliliklarindan sonra ekle.

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"github.com/tkodcumpeg4/zorven/server/accesslog"
	"github.com/tkodcumpeg4/zorven/server/api"
	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/bandwidth"
	"github.com/tkodcumpeg4/zorven/server/captcha"
	"github.com/tkodcumpeg4/zorven/server/door"
	"github.com/tkodcumpeg4/zorven/server/entitlements"
	"github.com/tkodcumpeg4/zorven/server/events"
	"github.com/tkodcumpeg4/zorven/server/ingress"
	"github.com/tkodcumpeg4/zorven/server/ipfilter"
	"github.com/tkodcumpeg4/zorven/server/mail"
	"github.com/tkodcumpeg4/zorven/server/mcpserver"
	"github.com/tkodcumpeg4/zorven/server/netctl"
	"github.com/tkodcumpeg4/zorven/server/oauthas"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/portpool"
	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/rawproxy"
	"github.com/tkodcumpeg4/zorven/server/reqlog"
	"github.com/tkodcumpeg4/zorven/server/session"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
	"github.com/tkodcumpeg4/zorven/server/tlscert"
	"github.com/tkodcumpeg4/zorven/server/tunnel"
	"github.com/tkodcumpeg4/zorven/server/visitorauth"
)

// serverDeps, serve komutunun adimlari arasinda paylasilan durumdur. Alanlar, onu ilk dolduran
// adimin dosyasi belirtilerek gruplanmistir. Bir alan, onu dolduran adimdan ONCE okunmamalidir
// (nil); kapanislar yalniz onExit ile kaydedilir.
type serverDeps struct {
	serveFlags // komut satiri bayraklari (wire_flags.go): app.addr, app.platformDomain, ...

	// --- baslatma / yasam dongusu (wire_store.go, wire_lifecycle.go) ---

	// cmd, serve komutu; cmd.Context() depo/yonlendirme ilk yuklemesinde kullanilir.
	cmd *cobra.Command
	// log, surecin ana gunlukcusu.
	log *slog.Logger
	// st, depo (Postgres).
	st store.Store
	// useTLS, --tls-cert ve --tls-key ikisi de verildi mi (wire_tls.go requireTLS).
	useTLS bool
	// sigCtx, sinyalde iptal olur (yalniz dinleyicilerin kapanisini tetikler); ctx, arka plan isleri
	// baglami (ana sunucu bitince cancelBG ile iptal edilir). Y6: iki ayri baglam.
	sigCtx   context.Context
	stop     context.CancelFunc
	ctx      context.Context
	cancelBG context.CancelFunc
	// persistWG, kapanista havuz kapanmadan bitmesi beklenen son toplu yazimlar (goPersist).
	persistWG sync.WaitGroup
	// exits, onExit ile kaydedilen kapanis islevleri; runExit TERS sirada calistirir (defer gibi).
	exits []func()
	// exitSites: her cikis islevinin kaydedildigi yer (dosya:satir); yavas olan gunluge bununla yazilir.
	exitSites []string

	// --- cekirdek servisler (wire_core.go, wire_ingress.go) ---

	// hub, bagli ajan oturumlarinin tunel merkezi.
	hub *tunnel.Hub
	// jobOK, periyodik isler icin kapi (acik surum tek dugumdur: hep true).
	jobOK func() bool
	// authLimiter: tunel istemcisi kimlik denemeleri; reqLimiter: tunel istekleri; adminLimiter:
	// yonetim API'si; publicLimiter: kimliksiz public uclar (IP basina).
	authLimiter, reqLimiter, adminLimiter, publicLimiter *ratelimit.Limiter
	// router, host -> tunel yonlendirme tablosu (Geo/IP listeleri dahil).
	router *ingress.Router
	// entitlementSvc, plan/kota/ozellik kapilari; bandwidthRecorder, bant genisligi kayitcisi.
	entitlementSvc    *entitlements.Service
	bandwidthRecorder *bandwidth.LocalUsageRecorder

	// --- kayit hatlari (wire_logging.go) ---

	// requests, bellek ici canli istek halkasi; captures, opt-in govde yakalama deposu;
	// broker, panel olay yayincisi.
	requests *reqlog.Ring
	captures *reqlog.CaptureStore
	broker   *events.Broker
	// logPersister, istek loglarini toplu yazar; mcpLogger, MCP tunel cagrilari; accessPersister, ziyaretci erisim olaylari.
	logPersister    *reqlog.Persister
	mcpLogger       *ingress.MCPLogger
	accessPersister *accesslog.Persister

	// --- oturum / kimlik (wire_auth.go) ---

	// github, GitHub OAuth ayari; sessions, imzali panel oturum yoneticisi.
	github   api.GitHubAuth
	sessions *session.Manager
	// key, yonetici anahtari (bayrak > env > DB > yeni uret).
	key api.AdminKey
	// betterAuthVerifier, Better Auth oturum dogrulayicisi (yalniz Postgres depoda; yoksa nil).
	betterAuthVerifier *auth.BetterAuthVerifier

	// --- ozel ag (wire_net.go) ---

	// netMgr, Zorven Net (WireGuard) yoneticisi.
	netMgr *netctl.Manager

	// --- yonetim API'si (wire_api.go) ---

	// apiSrv, yonetim API'si; apiRoutes, API rota tablosu; guarded, kimlik dogrulama ara katmani;
	// ipFilter, IP izin listesi motoru.
	apiSrv    *api.Server
	apiRoutes *http.ServeMux
	guarded   *api.Middleware
	ipFilter  *ipfilter.Engine
	// mcpIdent, /mcp isleyicisi (API token iptalinde kimlik onbellegini bosaltmak icin API'ye
	// bir kanca olarak verilir; mcpHandler kurulunca doldurulur).
	mcpIdent atomic.Pointer[mcpserver.Handler]

	// --- tunel / ingress (wire_tunnel.go, wire_ingress.go, wire_door.go, wire_visitor.go) ---

	// portCfg, rezerve TCP/UDP port havuzu yapilandirmasi.
	portCfg *portpool.Config
	// tunnelHandler, ajan WSS uc noktasi; control, yalniz kontrol hostlarinda gecerli rota tablosu.
	tunnelHandler *tunnel.Handler
	control       *http.ServeMux
	// proxy, tunel trafigini isleyen ingress; proxyObs, obs.Instrument ile sarilmis hali (wireVisitor).
	proxy    *ingress.Handler
	proxyObs http.Handler
	// doorSvc, web ile kapi acma servisi; doorV4Host/doorV6Host, diger IP ailesi yan kanal hostlari.
	doorSvc    *door.Service
	doorV4Host string
	doorV6Host string
	// visitorSecret, ziyaretci/basic/bot/captcha/duyuru anahtarlarinin turetildigi ana sir;
	// visitorHost, ziyaretci OAuth callback hostu; visitorMgr, ziyaretci OAuth yoneticisi.
	visitorSecret string
	visitorHost   string
	visitorMgr    *visitorauth.Manager
	// rawMgr, ham TCP/UDP rezerve-port dinleyici yoneticisi. API/door kancalari onu nil-guard ile
	// ISTEK ANINDA okur (wireRawProxy'den once kurulan closure'lar): alanin canli okunmasi sarttir.
	rawMgr *rawproxy.Manager

	// --- posta (wire_mail.go) ---

	// mailDomain, webmail alan adi (bos: webmail kapali).
	mailDomain string
	// mailSender, giden gonderici; mailSysLocalParts, sistem posta kutusu yerel parcalari.
	mailSender        *mail.Sender
	mailSysLocalParts []string
	// mailAuto, istemci otomatik yapilandirma isleyicisi (IMAP/SMTP sunulunca wireMailClient doldurur).
	mailAuto *mail.AutoConfigHandler
	// inboundCertMgr, gelen SMTP (:25) STARTTLS sertifika kaynagi (wireTLS doldurur).
	inboundCertMgr atomic.Pointer[tlscert.DualCertManager]

	// --- hostlar / MCP (wire_web.go, wire_captcha.go, wire_mcp.go) ---

	// authProxy / analyticsProxy, Better Auth ve Umami upstream proxy'leri (yapilandirilmadiysa nil);
	// analyticsHosts, analytics host adlari.
	authProxy      http.Handler
	analyticsProxy http.Handler
	analyticsHosts []string
	// captchaSvc, Zorven CAPTCHA servisi.
	captchaSvc *captcha.Service
	// dash, panel SPA'si; marketing, tanitim sitesi.
	dash      http.Handler
	marketing http.Handler
	// platformHostList, platformun kendi hostlari (hicbir kiraci tuneline gitmez); wireMailClient
	// sonradan ekleme yapar, o yuzden isPlatformHost listeyi CANLI okur.
	platformHostList []string
	isPlatformHost   func(host string) bool
	// tenantHosts: kiraci icerik alani esleyicisi (ZORVEN_TUNNEL_DOMAIN; nil = kapali; wire_tenanthost.go).
	tenantHosts *tenanthost.Mapper
	// oauthSrv / oauthVerifier, OAuth 2.1 yetkilendirme sunucusu (yalniz Postgres'te; yoksa nil);
	// mcpHandler, /mcp isleyicisi.
	oauthSrv      *oauthas.Server
	oauthVerifier mcpserver.TokenVerifier
	mcpHandler    *mcpserver.Handler

	// --- HTTP (wire_http.go, wire_tls.go) ---

	// cspMode, kontrol hostlari CSP kipi; controlAPIObs, /api/* icin obs.InstrumentAPI ile sarilmis
	// dagitici; rootHandler, ana sunucunun isleyicisi.
	cspMode       string
	controlAPIObs http.Handler
	rootHandler   http.Handler
	// srv, ana http.Server; dualCertMgr, dosya + ACME sertifika yoneticisi (TLS yoksa nil);
	// serve, sunucuyu calistiran islev (buildServe kurar).
	srv         *http.Server
	dualCertMgr *tlscert.DualCertManager
	serve       func() error
}

// newServerDeps, bayraklar ve komutla bos bir serverDeps olusturur (adimlar doldurur).
func newServerDeps(cmd *cobra.Command, f *serveFlags) *serverDeps {
	return &serverDeps{serveFlags: *f, cmd: cmd}
}

// onExit, kapanista (ters sirada, defer gibi) calisacak bir islev kaydeder.
func (app *serverDeps) onExit(fn func()) {
	_, file, line, _ := runtime.Caller(1)
	app.exits = append(app.exits, fn)
	app.exitSites = append(app.exitSites, filepath.Base(file)+":"+strconv.Itoa(line))
}

// runExit, kayitli kapanis islevlerini ters sirada calistirir (serveCmd'de defer edilir).
func (app *serverDeps) runExit() {
	start := time.Now()
	for i := len(app.exits) - 1; i >= 0; i-- {
		t := time.Now()
		app.exits[i]()
		// Yavas kapanis islevi gunluge dusulur (hangi dosya/satirda kaydedildigiyle): kapanis butcesini kimin yedigi gorunsun.
		if d := time.Since(t); d >= 300*time.Millisecond && app.log != nil && i < len(app.exitSites) {
			app.log.Warn("kapanis: yavas cikis islevi", "kayit", app.exitSites[i], "sure_ms", d.Milliseconds())
		}
	}
	if app.log != nil && len(app.exits) > 0 {
		app.log.Info("kapanis: cikis islevleri tamam", "adet", len(app.exits), "sure_ms", time.Since(start).Milliseconds())
	}
}

// goPersist, kapanista persistWG ile beklenen bir arka plan yazicisi baslatir. Persister bellek ici
// tampon tutar; panikte tutarlilik garanti edilemez: loglayip sayar ve sureci kontrollu sonlandirir
// (compose yeniden baslatir).
func (app *serverDeps) goPersist(name string, run func(context.Context)) {
	app.persistWG.Add(1)
	obs.GoFatal(app.ctx, app.log, name, func(ctx context.Context) { defer app.persistWG.Done(); run(ctx) })
}
