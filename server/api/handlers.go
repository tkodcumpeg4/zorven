package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/tkodcumpeg4/zorven/server/accesslog"
	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/captcha"
	"github.com/tkodcumpeg4/zorven/server/domain"
	"github.com/tkodcumpeg4/zorven/server/door"
	"github.com/tkodcumpeg4/zorven/server/entitlements"
	"github.com/tkodcumpeg4/zorven/server/events"
	"github.com/tkodcumpeg4/zorven/server/ingress"
	"github.com/tkodcumpeg4/zorven/server/ipfilter"
	"github.com/tkodcumpeg4/zorven/server/mail"
	"github.com/tkodcumpeg4/zorven/server/netctl"
	"github.com/tkodcumpeg4/zorven/server/portpool"
	"github.com/tkodcumpeg4/zorven/server/rawproxy"
	"github.com/tkodcumpeg4/zorven/server/reqlog"
	"github.com/tkodcumpeg4/zorven/server/session"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
	"github.com/tkodcumpeg4/zorven/server/tunnel"
	"github.com/tkodcumpeg4/zorven/server/visitorauth"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// Server, yonetim REST API'sini karsilar.
type Server struct {
	// JobGate, doluysa periyodik isler (uyari degerlendirici vb.) her tur
	// basinda sorar; false ise tur atlanir. nil = hep calis.
	JobGate func() bool
	Store   store.Store
	Hub     *tunnel.Hub
	Log     *reqlog.Ring
	Events  *events.Broker
	Logger  *slog.Logger
	Version string
	// AccountKey, web servisi (Better Auth) -> Go hesap silme ic ucunun HMAC anahtari
	// (BETTER_AUTH_SECRET'tan HKDF; bos ise ic uc 503). Bkz. account.go.
	AccountKey []byte

	// Captcha, Zorven CAPTCHA servisi (main.go kurar; nil ise public uclar 501).
	Captcha *captcha.Service

	// bugHourly/bugDaily, hata bildirimi ucunun IP basina kotalari (yalniz bellekte).
	bugHourly, bugDaily *ratelimit.Limiter
	// bugMessages, hata bildirimi yazismasinin kullanici basina dakikalik kotasi.
	bugMessages *ratelimit.Limiter

	// screen2Hubs, paylasimli screen2 yayinlari (istemci basina tek yakalama).
	screen2Hubs screen2Registry

	// Captures, FAZ 2 istek inspector deposu (opt-in tam yakalama). nil olabilir.
	Captures *reqlog.CaptureStore

	// DNSVerifier, custom domain dogrulamasi icin DNS istemcisi (nil ise DefaultDNSVerifier).
	DNSVerifier domain.DNSVerifier

	// PlatformDomain, kiraci subdomainlerinin uretilecegi domain
	// (or. "rpshell.app"). BOS ise subdomain tahsisi KAPALIDIR: tek etiket
	// kendi basina bir adres degildir, uydurmaktansa acikca reddediyoruz.
	PlatformDomain string

	// TenantHosts (ZORVEN_TUNNEL_DOMAIN): kiraci icerik alani esleyicisi; nil = kapali (bugunku yanitlar).
	// Adlar platform alani altinda saklanir; bu esleyici gosterilecek birincil adresi uretir.
	TenantHosts *tenanthost.Mapper

	// PortPool (K3), rezerve TCP/UDP port havuzu (IP yuvalari + aralik +
	// karantina). nil ise eski davranis: tek yuva, 10000-10099, host=PlatformDomain.
	PortPool *portpool.Config
	portMu   sync.Mutex // port tahsisini serilestirir

	// PanelHosts, panelin/kontrol duzleminin sunuldugu hostlar (--control-host).
	// WebSocket Origin kontrolu yalnizca bunlara izin verir; kiraci tunel alt
	// alanlari (*.PlatformDomain) panel sayilmaz. Bos ise apex/www/panel/app.
	PanelHosts []string

	// MCP tunel modu (MCP M3/M4). MCPProbe: "baglantiyi sina" (ingress, ag cikisi yok);
	// MCPOAuthReady: OAuth AS bu sunucuda etkin mi; MCPRevokeGrants: bir tunelin
	// OAuth yetkilerini (kaynak anahtarlariyla) iptal eder.
	MCPProbe        func(ctx context.Context, tunnelID string) ingress.MCPProbeResult
	MCPOAuthReady   bool
	MCPRevokeGrants func(ctx context.Context, tenantID string, resourceKeys []string) (int, error)

	// OnAPITokenRevoked, bir API token'i iptal/rotate edildiginde ya da servis hesabi
	// (ve token'lari) silindiginde cagrilir: MCP kimlik onbellegi hemen dusurulur.
	// Cok dugumlu kurulumda yalniz bu dugumun onbellegi temizlenir (dugumler arasi
	// iptal yayini yok); digerleri identityTTL (10 sn) icinde kendiliginden duser. nil olabilir.
	OnAPITokenRevoked func()

	// OnTunnelChange, tunel eklendiginde/degistiginde/silindiginde cagrilir.
	// Ingress router'ini HEMEN tazelemek icin: 10sn yoklamayi beklemeye gerek kalmaz.
	OnTunnelChange func()

	// OnAuthzChange (Z2/Z3), yetki/politika/posture/tunel guvenligi degisince
	// cagrilir: ham TCP/UDP akislari ve ziyaretci WebSocket'leri yeniden
	// degerlendirilir. tenantID bos = tum kiracilar (periyodik tur). nil olabilir.
	OnAuthzChange func(tenantID string)
	// GeoDBLoaded, Geo veritabani (mmdb) yuklu mu (panel uyarisi icin). nil olabilir.
	GeoDBLoaded func() bool

	// OnPlanChange, bir kiracinin plani/aboneligi degisince cagrilir (bant
	// genisligi onbellegini atmak icin). nil olabilir.
	OnPlanChange func(tenantID string)

	// ReservedHost (K1), FQDN platformun kendi hostu mu (control/panel, tanitim,
	// analytics, ziyaretci callback'i). true ise kiraci bu adi alamaz. nil ise
	// yalnizca reserved_names tablosu denetlenir.
	ReservedHost func(fqdn string) bool

	// LBHealth (FAZ 4 / F21), tunelin adaylarinin CANLI saglik durumu.
	// Ingress router'dan saglanir; nil ise saglik bilgisi donulmez.
	LBHealth func(tunnelID string, clients []string) []ingress.BackendStatus

	// Door, web ile kapi acma servisi (grant iptali + onbellek gecersiz kilma). nil olabilir.
	Door *door.Service

	// UDPStats (FAZ 4 / F24), UDP tunelinin canli istatistikleri (rawproxy).
	UDPStats func(tunnelID string) (rawproxy.UDPLiveStats, bool)
	// TCPStats, ham TCP tunelinin canli istatistikleri (rawproxy).
	TCPStats func(tunnelID string) (rawproxy.TCPLiveStats, bool)

	// GitHub, GitHub OAuth ile giris (opsiyonel; yalnizca yapilandirilinca acilir).
	GitHub GitHubAuth
	// Sessions, GitHub ile giren tarayicilarin imzali oturum cerezini yonetir.
	Sessions *session.Manager

	// BetterAuth, Better Auth oturum dogrulayici ve onbellegi.
	BetterAuth *auth.BetterAuthVerifier

	// Tickets, terminal ve ekran WS'leri icin tek kullanimlik biletler.
	Tickets *TicketStore

	// terms, tarayici baglantisindan bagimsiz yasayan terminal oturumlari
	// (sekme sayfa degisince korunur). Ilk kullanimda kurulur.
	terms *termRegistry

	// Entitlements, plan limitlerini ve yetkilerini denetleyen servis.
	Entitlements entitlements.EntitlementService

	// IPFilter, ingress seviyesinde CIDR bazli IP izin listesi motoru.
	IPFilter *ipfilter.Engine

	// Devices, masaustu "tarayicidan giris" (device authorization) akisi icin
	// bekleyen eslesmeleri tutar. Routes() ilk cagrildiginda kurulur.
	Devices *DeviceAuth

	// MailDomain, webmail adreslerinin ureticisi (or. "mail.zorven.app").
	// BOS ise webmail KAPALIDIR (adres uretmez, gonderim reddedilir).
	MailDomain string
	// MailSender, giden e-postalari relay'e teslim eder (nil ise gonderim kapali).
	MailSender *mail.Sender

	// AnnounceKey, duyuru e-postasi abonelikten cikma jetonlarinin HMAC anahtari.
	AnnounceKey []byte
	// SystemMailboxes, platform (site) sistem adresleridir (info@zorven.app,
	// sales@zorven.app ...). YALNIZCA platform admin (owner) bu adreslerden
	// gonderebilir ve bunlara gelenler ten_default'a dusup owner panelinde gorunur.
	SystemMailboxes []string
	// MailClient, mail istemcisi erisimi (IMAP/SMTP gonderim) sunucu ayarlari.
	// nil ise "Mail uygulamalarinda kullan" ozelligi kapalidir.
	MailClient *mail.ClientConfig

	// Net, Zorven Net (WireGuard) kontrol duzlemi; nil ise /api/v1/net/* kapali.
	Net *netctl.Manager
	// NetGate (opsiyonel), plan kapisi kancasi (acik surumde nil = izin ver).
	NetGate func(ctx context.Context, tenantID string) error
}

// WriteEntitlementError, kota/entitlement hatasini API bicimiyle yazar (dis paketler icin).
func WriteEntitlementError(w http.ResponseWriter, err error) { writeEntitlementError(w, err) }

func writeEntitlementError(w http.ResponseWriter, err error) {
	var entErr *entitlements.EntitlementError
	if errors.As(err, &entErr) {
		// api_contract §1 bicimi (writeJSONError ile ayni): panel ve istemciler
		// err.data.error.code / .message okur; limit ayrintilari da error icinde.
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": map[string]any{
				"code":     entErr.Code,
				"message":  entErr.Message,
				"resource": entErr.Resource,
				"limit":    entErr.Limit,
				"current":  entErr.Current,
			},
		})
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		// Abonelik/plan kaydi yok: bir yetki reddi (eski davranis), kesinti degil.
		writeJSONError(w, http.StatusForbidden, "entitlement_denied", "plan kaydi bulunamadi")
		return
	}
	// O2: EntitlementError disindaki hatalar (DB kesintisi, "closed pool", eksik tablo)
	// ham metinle 403 donuyordu: istemci "planiniz desteklemiyor" saniyor ve gercek
	// kesintide metin DSN'deki kullanici/host:port'u sizdirabiliyordu. Artik 500 +
	// genel mesaj + ERROR log (s.fail ile ayni bicim; serbest fonksiyon oldugu icin
	// varsayilan logger, main slog.SetDefault ile ayni ciktiya baglar).
	slog.Default().Error("API hatasi (yetki denetimi)", "hata", err, "request_id", requestIDOf(w))
	writeJSONError(w, http.StatusInternalServerError, "internal", "beklenmeyen hata")
}

// quotaLocker, entitlements.Service.LockQuota (O1). Arayuz uzerinden tip denetimi:
// EntitlementService arayuzunu genisletmek tum test sahtelerini kirardi.
type quotaLocker interface {
	LockQuota(ctx context.Context, tenantID, resource string) (func(), error)
}

// lockQuota, plan limiti denetimi + ekleme bolumunu kiraci basina siraya sokar (O1:
// "say, sonra ekle" yarisi limit 2 iken 5 tunel actiriyordu). Kilit desteklenmiyorsa
// bos unlock doner. Basarisizsa yaniti yazar ve false doner. Donen unlock ekleme
// biter bitmez cagrilmali; yavas isler (yonlendirme tazeleme) kilit disinda kalir.
func (s *Server) lockQuota(w http.ResponseWriter, r *http.Request, tenantID, resource string) (func(), bool) {
	l, ok := s.Entitlements.(quotaLocker)
	if !ok || s.Entitlements == nil {
		return func() {}, true
	}
	unlock, err := l.LockQuota(r.Context(), tenantID, resource)
	if err != nil {
		s.fail(w, err)
		return nil, false
	}
	return unlock, true
}

// lockQuotaOrErr, lockQuota'nin yanit yazmayan sekli (yonlendirme akislari icin).
func (s *Server) lockQuotaOrErr(r *http.Request, tenantID, resource string) (func(), bool) {
	l, ok := s.Entitlements.(quotaLocker)
	if !ok || s.Entitlements == nil {
		return func() {}, true
	}
	unlock, err := l.LockQuota(r.Context(), tenantID, resource)
	if err != nil {
		s.logger().Error("kota kilidi alinamadi", "tenant", tenantID, "kaynak", resource, "hata", err)
		return nil, false
	}
	return unlock, true
}

// GitHubAuth, ESKI Go-tarafi GitHub OAuth yapilandirmasi (yedek yol; panelin asil GitHub girisi ve
// KAYDI Better Auth'tadir: web/server/lib/auth.ts socialProviders). Uc alan da doluysa giris ACIK olur.
//
// Acik kayit (herkesin GitHub ile kaydolmasi) bu yolda BILINCLI olarak yoktur: eskiden
// --github-open-signup bayragi vardi ama hicbir yere baglanmamisti (Ek 1 madde 20) ve baglansaydi
// Better Auth kayit korumalarini (e-posta dogrulama, CAPTCHA, e-posta riski) atlardi. Kaldirildi.
type GitHubAuth struct {
	ClientID     string
	ClientSecret string
	// Allow, izinli GitHub kullanici adlari (kucuk harfe normalize edilmis).
	// Bos ise HIC KIMSE giremez — kazara herkese acik kalmasin diye bilincli.
	Allow map[string]bool
	// BaseURL, callback URL'sini kurmak icin sabit taban (or. https://sunucu:8443).
	// Bos ise gelen istekten (scheme+host) turetilir.
	BaseURL string
}

// Routes, API mux'unu kurar.
func (s *Server) Routes() *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/status", s.statusPublic)
	mux.HandleFunc("GET /api/v1/me", s.me)
	s.registerUpdates(mux)
	s.registerCaptcha(mux)
	s.registerBugReports(mux)
	mux.HandleFunc("GET /api/v1/my-ip", s.myIP)
	mux.HandleFunc("GET /api/v1/openapi.yaml", s.openapiSpec)
	mux.HandleFunc("GET /api/v1/openapi.en.yaml", s.openapiSpecEN)

	// Tek komutla otomatik kurulum scriptleri ve ikili dagitimi (public)
	mux.HandleFunc("GET /install.sh", s.serveInstallSh)
	mux.HandleFunc("GET /install.ps1", s.serveInstallPs1)
	mux.HandleFunc("GET /bin/{filename}", s.serveBinary)

	// Kimlik dogrulama (public; admin anahtari GEREKTIRMEZ).
	mux.HandleFunc("GET /api/v1/auth/config", s.authConfig)
	mux.HandleFunc("GET /api/v1/auth/github/login", s.githubLogin)
	mux.HandleFunc("GET /api/v1/auth/github/callback", s.githubCallback)
	mux.HandleFunc("POST /api/v1/auth/logout", s.logout)

	// Masaustu "tarayicidan giris" (device authorization).
	// code + token PUBLIC'tir (auth'suz istemci cagirir); routing main.go'da.
	if s.Devices == nil {
		s.Devices = NewDeviceAuth()
	}
	mux.HandleFunc("POST /api/v1/device/code", s.deviceCode)
	mux.HandleFunc("POST /api/v1/device/token", s.deviceToken)
	mux.HandleFunc("POST /api/v1/device/approve", s.deviceApprove) // GUARDED

	// FAZ 0 (F00) — Projeler
	mux.HandleFunc("GET /api/v1/projects", s.listProjects)
	mux.HandleFunc("POST /api/v1/projects", s.createProject)
	mux.HandleFunc("DELETE /api/v1/projects/{id}", s.deleteProject)
	mux.HandleFunc("PATCH /api/v1/projects/{id}", s.renameProject)
	// Organizasyon silme: yalnizca oturum acmis owner/admin, API token ile DEGIL.
	mux.HandleFunc("DELETE /api/v1/organization", s.deleteOrganization)
	// Hesap silme: onizleme (oturumlu kullanici) + Better Auth beforeDelete ic ucu (imzali).
	s.registerAccount(mux)

	mux.HandleFunc("GET /api/v1/clients", s.listClients)
	mux.HandleFunc("POST /api/v1/clients", s.createClient)
	mux.HandleFunc("GET /api/v1/clients/{id}", s.getClient)
	mux.HandleFunc("PATCH /api/v1/clients/{id}", s.renameClient)
	mux.HandleFunc("DELETE /api/v1/clients/{id}", s.deleteClient)
	mux.HandleFunc("POST /api/v1/clients/{id}/token", s.rotateToken)
	mux.HandleFunc("POST /api/v1/terminal-ticket", s.issueTerminalTicket)
	mux.HandleFunc("GET /api/v1/clients/{id}/terminal", s.terminalHandler)
	mux.HandleFunc("POST /api/v1/screen-ticket", s.issueScreenTicket)
	mux.HandleFunc("GET /api/v1/clients/{id}/screen", s.screenHandler)
	mux.HandleFunc("POST /api/v1/clients/{id}/screen-files", s.screenFilePut)
	mux.HandleFunc("GET /api/v1/clients/{id}/screen-files", s.screenFileList)
	mux.HandleFunc("GET /api/v1/clients/{id}/screen-files/download", s.screenFileDownload)

	mux.HandleFunc("GET /api/v1/tunnels", s.listTunnels)
	mux.HandleFunc("POST /api/v1/tunnels", s.idempotentFunc(s.createTunnel))
	mux.HandleFunc("GET /api/v1/tunnels/{id}", s.getTunnel)
	// Yuk dengeleme + saglik kontrolu (FAZ 4 / F21)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/lb", s.getTunnelLB)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/lb", s.setTunnelLB)
	// UDP ileri + oyun sunucusu durumu (FAZ 4 / F24)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/udp", s.getTunnelUDP)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/udp", s.setTunnelUDP)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/tcp", s.getTunnelTCP)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/game-status", s.getGameStatus)
	// Web ile kapi acma (ham TCP/UDP tunelleri)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/door", s.getTunnelDoor)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/door", s.setTunnelDoor)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/door/grants", s.listDoorGrants)
	mux.HandleFunc("DELETE /api/v1/tunnels/{id}/door/grants/{grantId}", s.revokeDoorGrant)
	mux.HandleFunc("PATCH /api/v1/tunnels/{id}", s.updateTunnel)
	mux.HandleFunc("DELETE /api/v1/tunnels/{id}", s.deleteTunnel)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/access", s.getTunnelAccess)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/access", s.setTunnelAccess)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/access-events", s.listAccessEvents)
	mux.HandleFunc("POST /api/v1/tunnels/{id}/access/revoke-sessions", s.revokeVisitorSessions)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/access-events/summary", s.accessEventsSummary)
	// FAZ 5 / HA — tünel replikaları (çoklu agent yük dengeleme).
	mux.HandleFunc("GET /api/v1/tunnels/{id}/replicas", s.getTunnelReplicas)
	mux.HandleFunc("POST /api/v1/tunnels/{id}/replicas", s.addTunnelReplica)
	mux.HandleFunc("DELETE /api/v1/tunnels/{id}/replicas/{clientID}", s.removeTunnelReplica)
	// FAZ 6 — trafik politikası (header/redirect kuralları).
	mux.HandleFunc("GET /api/v1/tunnels/{id}/traffic", s.getTunnelTraffic)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/traffic", s.setTunnelTraffic)
	// MCP tunel modu (MCP M3/M4).
	mux.HandleFunc("GET /api/v1/tunnels/{id}/mcp", s.getTunnelMCP)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/mcp", s.setTunnelMCP)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/mcp/calls", s.listMCPCalls)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/mcp/stats", s.getMCPStats)
	mux.HandleFunc("POST /api/v1/tunnels/{id}/mcp/test", s.testTunnelMCP)
	mux.HandleFunc("POST /api/v1/tunnels/{id}/mcp/revoke-sessions", s.revokeMCPSessions)
	mux.HandleFunc("GET /api/v1/tunnels/{id}/mcp/keys", s.listMCPKeys)
	mux.HandleFunc("POST /api/v1/tunnels/{id}/mcp/keys", s.createMCPKey)
	mux.HandleFunc("DELETE /api/v1/tunnels/{id}/mcp/keys/{keyId}", s.deleteMCPKey)
	// FAZ 6.3 — per-tünel metrikler.
	mux.HandleFunc("GET /api/v1/tunnels/{id}/metrics", s.getTunnelMetrics)
	// FAZ 6.4 — metrik uyarıları.
	mux.HandleFunc("GET /api/v1/tunnels/{id}/alert", s.getTunnelAlert)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/alert", s.setTunnelAlert)
	// FAZ 6.6 — mTLS (istemci sertifikası).
	mux.HandleFunc("GET /api/v1/tunnels/{id}/mtls", s.getTunnelMTLS)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/mtls", s.setTunnelMTLS)
	// ZTNA Z3 — tunel seviyesinde WAF + Geo.
	mux.HandleFunc("GET /api/v1/tunnels/{id}/security", s.getTunnelSecurity)
	mux.HandleFunc("PUT /api/v1/tunnels/{id}/security", s.setTunnelSecurity)

	mux.HandleFunc("GET /api/v1/hostnames", s.listHostnames)
	mux.HandleFunc("POST /api/v1/hostnames", s.idempotentFunc(s.createHostname))
	mux.HandleFunc("POST /api/v1/hostnames/custom", s.idempotentFunc(s.createCustomHostname))
	mux.HandleFunc("PATCH /api/v1/hostnames/{id}", s.patchHostname)
	mux.HandleFunc("POST /api/v1/hostnames/{id}/verify", s.verifyHostname)
	mux.HandleFunc("POST /api/v1/hostnames/{id}/dns-check", s.dnsCheckHostname)
	mux.HandleFunc("DELETE /api/v1/hostnames/{id}", s.deleteHostname)
	// FAZ 6.5 — yol tabanlı yönlendirme (hostname bazlı).
	mux.HandleFunc("GET /api/v1/hostnames/{id}/paths", s.listPathRoutes)
	mux.HandleFunc("POST /api/v1/hostnames/{id}/paths", s.addPathRoute)
	mux.HandleFunc("DELETE /api/v1/hostnames/{id}/paths/{routeID}", s.deletePathRoute)

	// Platform yonetimi: YALNIZCA admin anahtariyla (kiraci oturumu yetmez).
	mux.HandleFunc("POST /api/v1/admin/clients/notify-update", s.adminNotifyUpdate)
	mux.HandleFunc("GET /api/v1/admin/stats", s.adminGetStats)
	mux.HandleFunc("GET /api/v1/admin/tcp-pool", s.adminTCPPool)
	mux.HandleFunc("GET /api/v1/admin/tenants", s.adminListTenants)
	mux.HandleFunc("GET /api/v1/admin/clients", s.adminListClients)
	mux.HandleFunc("GET /api/v1/admin/hostnames", s.adminListHostnames)
	s.registerTenantHostRoutes(mux)
	mux.HandleFunc("POST /api/v1/admin/switch-tenant", s.adminSwitchTenant)

	// Kötüye kullanım (FAZ 4). Rapor ucu PUBLIC (main.go public dalinda);
	// dondurma + liste PLATFORM ADMIN.
	mux.HandleFunc("POST /api/v1/abuse", s.reportAbuse)
	mux.HandleFunc("GET /api/v1/admin/abuse-reports", s.adminListAbuseReports)
	mux.HandleFunc("POST /api/v1/admin/abuse/freeze", s.adminFreeze)

	mux.HandleFunc("GET /api/v1/subscription", s.getSubscription)
	mux.HandleFunc("GET /api/v1/plans", s.listPlans)
	mux.HandleFunc("GET /api/v1/requests", s.listRequests)
	// FAZ 2 — İstek inspector: yakalama ayarı + tek istek detayı + replay.
	mux.HandleFunc("GET /api/v1/requests/capture", s.getCaptureSettings)
	mux.HandleFunc("POST /api/v1/requests/capture", s.setCaptureSettings)
	mux.HandleFunc("GET /api/v1/requests/{id}", s.getRequestDetail)
	mux.HandleFunc("POST /api/v1/requests/{id}/replay", s.replayRequest)
	mux.HandleFunc("GET /api/v1/events", s.stream)

	// Ekip ve Uye Yonetimi (Team & Member Tokens)
	mux.HandleFunc("GET /api/v1/team/members", s.listTeamMembers)
	mux.HandleFunc("POST /api/v1/team/members/invite", s.idempotentFunc(s.inviteTeamMember))
	mux.HandleFunc("PATCH /api/v1/team/members/{id}/role", s.updateMemberRole)
	mux.HandleFunc("DELETE /api/v1/team/members/{id}", s.removeTeamMember)
	mux.HandleFunc("GET /api/v1/team/members/{id}/tokens", s.listMemberTokens)
	mux.HandleFunc("POST /api/v1/team/members/{id}/tokens", s.createMemberToken)
	mux.HandleFunc("DELETE /api/v1/team/members/{id}/tokens/{client_id}", s.revokeMemberToken)
	mux.HandleFunc("POST /api/v1/team/members/{id}/resend", s.resendInvitation)

	// Ekip davetleri: davetli kendi hesabiyla kabul/ret eder.
	mux.HandleFunc("GET /api/v1/invitations", s.listMyInvitations)
	mux.HandleFunc("GET /api/v1/invitations/{id}", s.getInvitation)
	mux.HandleFunc("POST /api/v1/invitations/{id}/accept", s.acceptInvitation)
	mux.HandleFunc("POST /api/v1/invitations/{id}/decline", s.declineInvitation)

	// Webmail (org-slug@mail.<domain>)
	mux.HandleFunc("GET /api/v1/mail/info", s.mailInfo)
	mux.HandleFunc("GET /api/v1/mail/messages", s.listMail)
	mux.HandleFunc("POST /api/v1/mail/send", s.sendMail)
	mux.HandleFunc("GET /api/v1/mail/messages/{id}", s.getMail)
	mux.HandleFunc("DELETE /api/v1/mail/messages/{id}", s.deleteMail)
	mux.HandleFunc("POST /api/v1/mail/messages/{id}/move", s.moveMail)
	mux.HandleFunc("GET /api/v1/mail/folders", s.listMailFolders)
	mux.HandleFunc("GET /api/v1/mail/attachments/{id}", s.getMailAttachment)
	// Mail istemcileri (Gmail uygulamasi, Outlook, Apple Mail, Thunderbird) icin
	// uygulama parolalari ve otomatik yapilandirma.
	mux.HandleFunc("GET /api/v1/mail/app-passwords", s.listMailAppPasswords)
	mux.HandleFunc("POST /api/v1/mail/app-passwords", s.createMailAppPassword)
	mux.HandleFunc("DELETE /api/v1/mail/app-passwords/{id}", s.revokeMailAppPassword)
	mux.HandleFunc("GET /api/v1/mail/mobileconfig", s.mailMobileConfig)

	// Programatik REST API Token Yonetimi
	mux.HandleFunc("GET /api/v1/api-tokens", s.listAPITokens)
	mux.HandleFunc("POST /api/v1/api-tokens", s.idempotentFunc(s.createAPIToken))
	mux.HandleFunc("DELETE /api/v1/api-tokens/{id}", s.revokeAPIToken)
	mux.HandleFunc("POST /api/v1/api-tokens/{id}/rotate", s.rotateAPIToken)
	mux.HandleFunc("GET /api/v1/tokens", s.listAPITokens)
	mux.HandleFunc("POST /api/v1/tokens", s.createAPIToken)
	mux.HandleFunc("DELETE /api/v1/tokens/{id}", s.revokeAPIToken)
	mux.HandleFunc("POST /api/v1/tokens/{id}/rotate", s.rotateAPIToken)

	// Secret Vault (FAZ 1 / F06)
	mux.HandleFunc("GET /api/v1/secrets", s.listSecrets)
	mux.HandleFunc("POST /api/v1/secrets", s.createSecret)
	mux.HandleFunc("DELETE /api/v1/secrets/{id}", s.deleteSecret)

	// Cihazlar (FAZ 3 / F14) — istemci kaydi + kalici cihaz bilgisi + canli durum.
	// /clients uclari KALDIRILMADI: mevcut entegrasyonlar bozulmasin.
	// Zorven Network (FAZ 3 / F17): ozel kaynaklar + SOCKS istemcisinin
	// baglandigi WebSocket ucu (yalnizca API token).
	mux.HandleFunc("GET /api/v1/network/resources", s.listNetworkResources)
	mux.HandleFunc("POST /api/v1/network/resources", s.createNetworkResource)
	mux.HandleFunc("GET /api/v1/network/connect", s.connectNetwork)

	// Zorven Net (WireGuard): paylasimlar, dugumler, `zorven access` oturumu.
	mux.HandleFunc("GET /api/v1/net/nodes", s.listNetNodes)
	mux.HandleFunc("DELETE /api/v1/net/nodes/{id}", s.revokeNetNode)
	mux.HandleFunc("GET /api/v1/net/shares", s.listNetShares)
	mux.HandleFunc("POST /api/v1/net/shares", s.createNetShare)
	mux.HandleFunc("PATCH /api/v1/net/shares/{id}", s.updateNetShare)
	mux.HandleFunc("DELETE /api/v1/net/shares/{id}", s.deleteNetShare)
	mux.HandleFunc("GET /api/v1/net/session", s.netSession)
	mux.HandleFunc("GET /api/v1/net/tun/rules", s.listTunRules)
	mux.HandleFunc("POST /api/v1/net/tun/rules", s.createTunRule)
	mux.HandleFunc("DELETE /api/v1/net/tun/rules/{id}", s.deleteTunRule)
	mux.HandleFunc("GET /api/v1/net/network", s.getNetNetwork)
	mux.HandleFunc("PUT /api/v1/net/network", s.putNetNetwork)

	mux.HandleFunc("GET /api/v1/devices", s.listDevices)
	mux.HandleFunc("GET /api/v1/devices/{id}", s.getDevice)

	// Uzaktan ajan yapilandirmasi (FAZ 3 / F15). Burada yazilan izin bir
	// GARANTI degildir: ajan yerel bayraklariyla kesistirir, yerelde kapali
	// olan izin uzaktan ACILAMAZ.
	mux.HandleFunc("GET /api/v1/devices/{id}/config", s.getDeviceConfig)
	mux.HandleFunc("PUT /api/v1/devices/{id}/config", s.setDeviceConfig)

	// Cihaz etiketleri (FAZ 3 / F16). Yazma islemleri yalnizca owner/admin.

	// Birlesik Policy motoru (FAZ 1 / F04)
	mux.HandleFunc("GET /api/v1/policies", s.listPolicies)
	mux.HandleFunc("POST /api/v1/policies", s.createPolicy)
	mux.HandleFunc("GET /api/v1/policies/{id}", s.getPolicy)
	mux.HandleFunc("PUT /api/v1/policies/{id}", s.updatePolicy)
	mux.HandleFunc("DELETE /api/v1/policies/{id}", s.deletePolicy)
	mux.HandleFunc("POST /api/v1/policies/{id}/bind", s.bindPolicy)
	mux.HandleFunc("POST /api/v1/policies/{id}/unbind", s.unbindPolicy)

	// Ingress IP Izin Listesi (IP Allowlist)
	mux.HandleFunc("GET /api/v1/ip-allowlist", s.listIPRules)
	mux.HandleFunc("POST /api/v1/ip-allowlist", s.createIPRule)
	mux.HandleFunc("PATCH /api/v1/ip-allowlist/{id}", s.updateIPRule)
	mux.HandleFunc("DELETE /api/v1/ip-allowlist/{id}", s.deleteIPRule)

	return mux
}

// --- kiraci cozumu ----------------------------------------------------------

// tenantFor, istegin hangi kiraci adina yapildigini soyler.
//
// Kiraci MIDDLEWARE tarafindan context'e konur: oturum cerezinden (GitHub ile
// giren kullanicinin kiracisi) veya admin anahtarindan (varsayilan kiraci).
//
// Kapsamsiz bir istek buraya ULASMAMALIDIR; gelirse programlama hatasidir ve
// cagiran 500 dondurur. Sessizce varsayilan kiraciya dusmek, bir kapsam
// hatasini VERI SIZINTISINA cevirirdi.
func (s *Server) tenantFor(r *http.Request) (string, bool) {
	return tenantFromContext(r.Context())
}

// projectFor, istegin hangi proje adina yapildigini soyler (FAZ 0 / F00).
func (s *Server) projectFor(r *http.Request) (string, bool) {
	return projectFromContext(r.Context())
}

// --- health / me -----------------------------------------------------------

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"status": "ok"}
	// Surum ve istemci sayisi yalniz kimlikli isteklere (F-41); middleware
	// public yolda kimlik gecerliyse baglam doldurur.
	if _, ok := tenantFromContext(r.Context()); ok {
		out["version"] = s.Version
		out["connected_clients"] = s.Hub.Count()
	}
	writeJSON(w, http.StatusOK, out)
}

// serverStartedAt, süreç başlangıcı (uptime hesabı için). Paket yüklenince set edilir
// ki ayrı bir kurulum adımı gerekmesin.
var serverStartedAt = time.Now()

// statusPublic, herkese açık durum sayfasının beslediği JSON (FAZ 6).
//
//	GET /api/v1/status — bileşen sağlığı (api, veritabanı, tünel ingress) + uptime.
//
// Kimlik gerektirmez; status.html bunu çeker. DB ping kısa timeout'la yapılır ki
// veritabanı takılıysa sayfa yine de yanıt versin.
func (s *Server) statusPublic(w http.ResponseWriter, r *http.Request) {
	components := []map[string]any{
		{"name": "api", "status": "operational"},
		{"name": "tunnel_ingress", "status": "operational"},
	}
	overall := "operational"

	dbStatus := "operational"
	if s.Store != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.Store.Ping(ctx); err != nil {
			dbStatus = "down"
			overall = "degraded"
		}
	}
	components = append(components, map[string]any{"name": "database", "status": dbStatus})

	out := map[string]any{
		"status":         overall,
		"uptime_seconds": int(time.Since(serverStartedAt).Seconds()),
		"components":     components,
		"checked_at":     time.Now().UTC().Format(time.RFC3339),
	}
	// Surum ve istemci sayisi yalniz kimlikli isteklere (health ile ayni desen, F-41).
	if _, ok := tenantFromContext(r.Context()); ok {
		out["version"] = s.Version
		out["connected_clients"] = s.Hub.Count()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	// Middleware buraya varmadan once yetkiyi dogruladi. Dashboard'a hem giris
	// yontemini hem de KIRACIYI bildiriyoruz ki kullanici hangi hesapta
	// oldugunu gorebilsin.
	out := map[string]any{"authenticated": true, "method": "key"}

	if u, ok := userFromContext(r.Context()); ok && u != nil {
		out["method"] = "better-auth"
		if s.Sessions != nil {
			// GitHub imzali cerezi de artik kullanici baglami tasir.
			if c, err := r.Cookie(session.CookieName); err == nil {
				if sess, err := s.Sessions.Verify(c.Value); err == nil && sess.Method == "github" && sess.UserID == u.ID {
					out["method"] = "github"
				}
			}
		}
		out["user"] = map[string]any{
			"id":    u.ID,
			"email": u.Email,
			"name":  u.Name,
			"role":  u.Role,
		}
	} else if s.Sessions != nil {
		if c, err := r.Cookie(session.CookieName); err == nil {
			if sess, err := s.Sessions.Verify(c.Value); err == nil {
				out["method"] = "github"
				out["user"] = map[string]any{"github_login": sess.Login}
			}
		}
	}
	if tenantID, ok := s.tenantFor(r); ok {
		if t, err := s.Store.GetTenant(r.Context(), tenantID); err == nil {
			out["tenant"] = map[string]any{"id": t.ID, "slug": t.Slug}
		}
	}
	out["platform_admin"] = isPlatformAdmin(r.Context())
	if isOAuthFull(r.Context()) {
		// OAuth "full" (tam erisim) kimligi: panel oturumuyla ayni yetki; kapsam
		// listesi yerine bu bayrak bildirilir.
		out["oauth_full"] = true
	}
	// API token ile gelindiyse etkin (genisletilmis) kapsamlar da bildirilir:
	// MCP araclari ve istemciler hangi islemlerin calisacagini buradan bilir.
	if granted, ok := apiScopesFromContext(r.Context()); ok {
		eff := effectiveScopes(granted)
		list := make([]string, 0, len(eff))
		for sc := range eff {
			list = append(list, sc)
		}
		sort.Strings(list)
		out["scopes"] = list
	}
	if projID, ok := s.projectFor(r); ok && projID != "" {
		out["project_id"] = projID
	}
	writeJSON(w, http.StatusOK, out)
}

// --- platform admin --------------------------------------------------------

// adminNotifyUpdate, POST /api/v1/admin/clients/notify-update — tum bagli
// istemcilere "yeni surum var, guncelle" sinyali yayinlar (yeni ikili deploy
// edildikten sonra elle veya betikle tetiklenir). Yalnizca platform admin.
func (s *Server) adminNotifyUpdate(w http.ResponseWriter, r *http.Request) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden",
			"bu uc yalnizca admin anahtariyla kullanilabilir")
		return
	}
	if s.Hub == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "no_hub", "hub mevcut degil")
		return
	}
	n := s.Hub.BroadcastUpdateAvailable(r.Context(), "")
	// Platform genelinde yan etkili islem: platform kiracisinin gunlugune yazilir.
	s.auditFor(r, store.DefaultTenantID, "admin.notify_update", "clients", fmt.Sprintf("notified=%d", n))
	writeJSON(w, http.StatusOK, map[string]any{"notified": n})
}

func (s *Server) adminGetStats(w http.ResponseWriter, r *http.Request) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden",
			"bu uc yalnizca admin anahtariyla kullanilabilir")
		return
	}
	stats, err := s.Store.AdminGetGlobalStats(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	stats.OnlineClientsCount = s.Hub.Count()
	writeJSON(w, http.StatusOK, stats)
}

// adminListTenants, tum kiracilari sayilariyla birlikte listeler.
func (s *Server) adminListTenants(w http.ResponseWriter, r *http.Request) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden",
			"bu uc yalnizca admin anahtariyla kullanilabilir")
		return
	}
	pg, ok := pageOf(w, r)
	if !ok {
		return
	}
	list, total, err := s.Store.AdminListTenantsWithCountsPage(r.Context(), pg)
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []store.TenantWithCounts{}
	}
	setPageTotals(w, pg, len(list), total)
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) adminListClients(w http.ResponseWriter, r *http.Request) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden",
			"bu uc yalnizca admin anahtariyla kullanilabilir")
		return
	}
	pg, ok := pageOf(w, r)
	if !ok {
		return
	}
	list, total, err := s.Store.AdminListAllClientsPage(r.Context(), pg)
	if err != nil {
		s.fail(w, err)
		return
	}
	setPageTotals(w, pg, len(list), total)
	for i := range list {
		if st, ok := s.Hub.Statuses()[list[i].ID]; ok {
			list[i].Status = "online"
			list[i].Version = st.Version
			list[i].RemoteAddr = st.RemoteAddr
			ls := st.LastSeen
			list[i].LastSeenAt = &ls
		} else {
			list[i].Status = "offline"
		}
	}
	if list == nil {
		list = []store.ClientWithTenant{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) adminListHostnames(w http.ResponseWriter, r *http.Request) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden",
			"bu uc yalnizca admin anahtariyla kullanilabilir")
		return
	}
	pg, ok := pageOf(w, r)
	if !ok {
		return
	}
	proto := r.URL.Query().Get("proto")
	switch proto {
	case "", store.ProtoHTTP, store.ProtoTCP, store.ProtoUDP:
	default:
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "proto http|tcp|udp olmalidir")
		return
	}
	list, total, err := s.Store.AdminListAllHostnamesPage(r.Context(), proto, pg)
	if err != nil {
		s.fail(w, err)
		return
	}
	for i := range list {
		if list[i].PublicPort > 0 {
			list[i].PublicHost = s.pool().Host(list[i].PublicIP)
		}
	}
	if list == nil {
		list = []store.HostnameWithTenant{}
	}
	setPageTotals(w, pg, len(list), total)
	writeJSON(w, http.StatusOK, list)
}

// adminSwitchTenant, platform admin yetkisine sahip bir kullanicinin secilen kiraciya gecmesini saglar.
// Better Auth oturumu varsa session ve member tablolarini da gunceller.
func (s *Server) adminSwitchTenant(w http.ResponseWriter, r *http.Request) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden",
			"bu uc yalnizca platform admin yetkisiyle kullanilabilir")
		return
	}

	var req struct {
		TenantID string `json:"tenant_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.TenantID) == "" {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "tenant_id gereklidir")
		return
	}

	target := strings.TrimSpace(req.TenantID)

	// Kiraciyi dogrula (ID veya slug ile)
	t, err := s.Store.GetTenant(r.Context(), target)
	if err != nil {
		t, err = s.Store.GetTenantBySlug(r.Context(), target)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, "not_found", "kiraci bulunamadi")
			return
		}
	}

	// Better Auth kullanicisi varsa Postgres'te member ve session kayitlarini guncelle
	if u, ok := userFromContext(r.Context()); ok && u != nil && u.ID != "" {
		if pgSt, ok := s.Store.(*pgstore.Store); ok && pgSt.Pool() != nil {
			// 1. organization tablosunda var mi? Yoksa ekle
			_, _ = pgSt.Pool().Exec(r.Context(), `
				INSERT INTO organization (id, name, slug, "createdAt")
				VALUES ($1, $2, $2, now())
				ON CONFLICT (id) DO NOTHING
			`, t.ID, t.Slug)

			// 2. UYELIK EKLENMEZ: platform admin hedef kiracida "hayalet"tir.
			// Onceden buraya 'owner' rolunde gercek bir member satiri yaziliyordu;
			// bu satir kalici oldugundan admin o kiracinin ekibinde sahip/admin
			// olarak gorunuyor ve uye kotasini tuketiyordu. Yetki zaten
			// middleware'de isDefaultTenantOwner ile verilir; uyelik gerekmez.

			// 3. Kullanicinin aktif oturumlarinda activeOrganizationId guncelle
			_, _ = pgSt.Pool().Exec(r.Context(), `
				UPDATE session SET "activeOrganizationId" = $1 WHERE "userId" = $2
			`, t.ID, u.ID)
		}

		// Onbellegi temizle: yalnizca bu kullanicinin oturumlari degisti;
		// tum kiracilarin onbellegini bosaltmaya gerek yok.
		if s.BetterAuth != nil {
			s.BetterAuth.InvalidateUser(u.ID)
		}
	}

	// Denetim: platform admin'in baska bir kiraciya gecisi HEDEF kiracinin
	// gunlugunde gorunur (kiraci sahibi "kim, ne zaman girdi" sorusunu yanitlayabilsin).
	s.auditFor(r, t.ID, "admin.switch_tenant", t.ID, "slug="+t.Slug)
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"tenant": map[string]string{
			"id":   t.ID,
			"slug": t.Slug,
		},
	})
}

// --- clients ---------------------------------------------------------------

// enrich, DB kaydini canli baglanti durumuyla zenginlestirir.
// status/version/remote_addr/last_seen DB'de TUTULMAZ — bunlar hub'dan gelir.
func (s *Server) enrich(c store.Client) store.Client {
	if sess, ok := s.Hub.Get(c.ID); ok {
		c.Status, c.Version, c.RemoteAddr = "online", sess.Version, sess.RemoteAddr
		ls := sess.LastSeen()
		c.LastSeenAt = &ls
		c.IsService = sess.IsService
		c.AppKind = sess.AppKind
		c.Shells, c.DefaultShell = sess.Shells, sess.DefaultShell
		c.Metrics = sess.Metrics()
		c.Features = sess.Features()
	} else if st, ok := s.Hub.Statuses()[c.ID]; ok {
		c.Status, c.Version, c.RemoteAddr = "online", st.Version, st.RemoteAddr
		c.AppKind = st.AppKind
		c.Shells, c.DefaultShell = st.Shells, st.DefaultShell
		ls := st.LastSeen
		c.LastSeenAt = &ls
	} else {
		c.Status = "offline"
	}
	if c.Features == nil {
		c.Features = []string{}
	}
	// Surum bayragi yalnizca CANLI istemci icin: tur (masaustu/CLI) ancak
	// bagliyken bilinir, offline iken yanlis manifestle karsilastirilmaz.
	if c.Status == "online" {
		if latest := latestClientVersion(manifestFor(c.AppKind)); isOutdated(c.Version, latest) {
			c.UpdateAvailable, c.LatestVersion = true, latest
		}
	}
	return c
}

func (s *Server) listClients(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeClientsRead) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	projID, _ := s.projectFor(r)
	var list []store.Client
	var err error
	if projID != "" {
		list, err = s.Store.ListClientsByProject(r.Context(), tenantID, projID)
	} else {
		list, err = s.Store.ListClients(r.Context(), tenantID)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []store.Client{}
	}
	// F16: cagiranin erisemedigi cihazlar listede HIC gorunmez.
	if list, err = s.filterClientsForCaller(r, tenantID, list); err != nil {
		s.fail(w, err)
		return
	}
	if legacyCursorMode(r) {
		for i := range list {
			list[i] = s.enrich(list[i])
		}
		limit, cursor, _ := parsePage(r)
		page, next, more := paginate(list, func(c store.Client) string { return c.ID }, limit, cursor)
		setPageHeaders(w, r, next, more)
		writeJSON(w, http.StatusOK, page)
		return
	}
	pg, ok := pageOf(w, r)
	if !ok {
		return
	}
	// Yetki suzgeci (politika/etiket) SQL'e indirilemez: kararli sirayla
	// (created_at, id) bellekte dilimlenir; yalniz sayfadaki satirlar zenginlestirilir.
	sort.SliceStable(list, func(a, b int) bool {
		if !list[a].CreatedAt.Equal(list[b].CreatedAt) {
			return list[a].CreatedAt.Before(list[b].CreatedAt)
		}
		return list[a].ID < list[b].ID
	})
	page := slicePage(w, pg, list)
	for i := range page {
		page[i] = s.enrich(page[i])
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) createClient(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeClientsWrite) {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	// Ad verilmezse rastgele bir adla baslar; istemci ilk baglandiginda bilgisayarinin adini alir.
	autoName := strings.TrimSpace(body.Name) == ""
	if autoName {
		n, err := randomClientName()
		if err != nil {
			s.fail(w, err)
			return
		}
		body.Name = n
	}
	if msg := clientNameProblem(body.Name); msg != "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_name", msg)
		return
	}
	// "--" kiraci ayracidir (ad--<slug>); istemci adindan otomatik ad uretildigi
	// icin serbest birakilirsa baska kiracinin ad alani taklit edilebilir (F-15).
	if strings.Contains(body.Name, "--") {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_name",
			"name ardisik tire (--) iceremez; bu ayrac kiraci adlari icin ayrilmistir")
		return
	}

	full, tokenID, hash, err := auth.GenerateClient()
	if err != nil {
		s.fail(w, err)
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	unlock, ok := s.lockQuota(w, r, tenantID, entitlements.QuotaClients)
	if !ok {
		return
	}
	defer unlock()
	if s.Entitlements != nil {
		if err := s.Entitlements.CanCreateClient(r.Context(), tenantID); err != nil {
			writeEntitlementError(w, err)
			return
		}
	}
	projID, _ := s.projectFor(r)
	c, err := s.Store.CreateClientWithProject(r.Context(), tenantID, strings.TrimSpace(body.Name), tokenID, hash, projID)
	unlock()
	if err != nil {
		s.fail(w, err)
		return
	}
	if autoName {
		if ns, ok := s.Store.(store.ClientNamingStore); ok {
			if err := ns.MarkClientNameAuto(r.Context(), c.ID); err != nil {
				slog.Default().Warn("istemci adi otomatik olarak isaretlenemedi", "client", c.ID, "hata", err)
			}
		}
	}
	s.audit(r, "client.create", c.ID, c.Name)

	// Token YALNIZCA burada doner; sunucu bundan sonra sadece hash'ini bilir.
	writeJSON(w, http.StatusCreated, map[string]any{
		"client": s.enrich(c),
		"token":  full,
	})
}

// randomClientName ad verilmeden olusturulan istemcinin gecici adi (ornek: cihaz-k3f9a).
func randomClientName() (string, error) {
	const abc = "abcdefghjkmnpqrstuvwxyz23456789"
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	out := make([]byte, len(b))
	for i, v := range b {
		out[i] = abc[int(v)%len(abc)]
	}
	return "cihaz-" + string(out), nil
}

// clientNameProblem ad gecerli degilse nedenini doner (bos: gecerli).
func clientNameProblem(name string) string {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "name bos olamaz"
	case len(name) > 63:
		return "name en fazla 63 karakter olabilir"
	case strings.Contains(name, "--"):
		return "name ardisik tire (--) iceremez; bu ayrac kiraci adlari icin ayrilmistir"
	}
	return ""
}

// renameClient istemcinin adini degistirir (istege bagli; ad sonradan ayarlardan degistirilebilir).
// Var olan tunel adresleri degismez; yalniz gorunen ad ve bundan sonra uretilecek adresler etkilenir.
func (s *Server) renameClient(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeClientsWrite) {
		return
	}
	id := r.PathValue("id")
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant", "istek kiraci kapsami olmadan ulasti")
		return
	}
	if !s.requireDeviceAccess(w, r, tenantID, id) {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if msg := clientNameProblem(name); msg != "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_name", msg)
		return
	}
	ns, ok := s.Store.(store.ClientNamingStore)
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "not_supported", "bu depo yeniden adlandirmayi desteklemiyor")
		return
	}
	if err := ns.RenameClient(r.Context(), tenantID, id, name); err != nil {
		s.fail(w, err)
		return
	}
	c, err := s.Store.GetClient(r.Context(), tenantID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, "client.rename", c.ID, c.Name)
	writeJSON(w, http.StatusOK, s.enrich(c))
}

func (s *Server) getClient(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeClientsRead) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	c, err := s.Store.GetClient(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !s.requireDeviceAccess(w, r, tenantID, c.ID) {
		return
	}
	writeJSON(w, http.StatusOK, s.enrich(c))
}

func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeClientsWrite) {
		return
	}
	if !s.requirePrivilegedCaller(w, r) {
		return
	}
	id := r.PathValue("id")
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	if !s.requireDeviceAccess(w, r, tenantID, id) {
		return
	}
	if err := s.Store.DeleteClient(r.Context(), tenantID, id); err != nil {
		s.fail(w, err)
		return
	}
	// Canli baglantiyi da kopar: token iptal edildi, oturum surmemeli.
	if sess, ok := s.Hub.Get(id); ok {
		sess.Close("client deleted")
	}
	// A5 #12: cihaz silme denetim kaydina yazilir (token.revoke, tunnel.delete gibi).
	s.audit(r, "client.delete", id, "")
	// Client silinince tunelleri CASCADE ile gitti; yonlendirme tazelenmeli.
	s.tunnelsChanged()
	s.Events.PublishTenant(tenantID, events.TypeClientDisconnected, map[string]string{"client_id": id})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rotateToken(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeClientsWrite) {
		return
	}
	if !s.requirePrivilegedCaller(w, r) {
		return
	}
	id := r.PathValue("id")
	full, tokenID, hash, err := auth.GenerateClient()
	if err != nil {
		s.fail(w, err)
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	if !s.requireDeviceAccess(w, r, tenantID, id) {
		return
	}
	if err := s.Store.RotateClientToken(r.Context(), tenantID, id, tokenID, hash); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, "client.token_rotate", id, "")
	// Eski token artik gecersiz — mevcut oturumu kopar ki yeni tokenla baglansin.
	if sess, ok := s.Hub.Get(id); ok {
		sess.Close("token rotated")
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": full})
}

// --- tunnels ---------------------------------------------------------------

func (s *Server) listTunnels(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeTunnelsRead) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	projID, _ := s.projectFor(r)
	if legacyCursorMode(r) {
		var list []store.Tunnel
		var err error
		if projID != "" {
			list, err = s.Store.ListTunnelsByProject(r.Context(), tenantID, projID)
		} else {
			list, err = s.Store.ListTunnels(r.Context(), tenantID)
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		list, err = s.withHostnames(r, tenantID, list)
		if err != nil {
			s.fail(w, err)
			return
		}
		if list == nil {
			list = []store.Tunnel{}
		}
		s.fillPublicHosts(list)
		limit, cursor, _ := parsePage(r)
		page, next, more := paginate(list, func(t store.Tunnel) string { return t.ID }, limit, cursor)
		setPageHeaders(w, r, next, more)
		writeJSON(w, http.StatusOK, page)
		return
	}
	pg, ok := pageOf(w, r)
	if !ok {
		return
	}
	list, total, err := s.Store.ListTunnelsPage(r.Context(), tenantID, projID, pg)
	if err != nil {
		s.fail(w, err)
		return
	}
	list, err = s.withHostnames(r, tenantID, list)
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []store.Tunnel{}
	}
	s.fillPublicHosts(list)
	setPageTotals(w, pg, len(list), total)
	writeJSON(w, http.StatusOK, list)
}

// Gecici tunel TTL sinirlari (FAZ 2 / F07). Alt sinir, saniyelik omurlu
// kayitlarla supurucuyu mesgul etmemek icin; ust sinir, "gecici" olanin
// kaliciya donusmemesi icin.
const (
	MinTunnelTTLSec = 60
	MaxTunnelTTLSec = 24 * 60 * 60
)

func (s *Server) createTunnel(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeTunnelsWrite) {
		return
	}
	var body struct {
		// Name, tunelin kisa adi (tek DNS etiketi). Tam hostname DEGIL:
		// sunucu bunu platform domainiyle birlestirir.
		Name       string `json:"name"`
		ClientID   string `json:"client_id"`
		Target     string `json:"target"`
		HostnameID string `json:"hostname_id,omitempty"`
		// NoDomain (FAZ 6.5): true ise otomatik domain ATANMAZ. Tünel yalnızca yol
		// tabanlı yönlendirmede hedef olarak kullanılacaksa (kendi adresi olmadan).
		NoDomain bool `json:"no_domain,omitempty"`
		// TTLSec (FAZ 2 / F07): >0 ise tünel GECICIDIR ve süre dolunca arka plan
		// süpürücüsü tarafından kaldırılır. 0 / yok = kalıcı tünel.
		TTLSec int `json:"ttl_sec,omitempty"`
		// Proto / Exposure: http (varsayilan) | tcp | udp; tcp/udp icin port (varsayilan,
		// rezerve genel port) | sni (alan adiyla, yalniz tcp). Verilmezse eski davranis: http.
		Proto    *string `json:"proto,omitempty"`
		Exposure *string `json:"exposure,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	proto, exposure, perr := normalizeProtoExposure(body.Proto, body.Exposure)
	if perr == nil && proto == store.ProtoUDP && exposure == store.ExposureSNI {
		perr = errors.New("udp tunelleri yalniz port ile yayinlanir")
	}
	if perr == nil && exposure == store.ExposureSNI && body.NoDomain {
		perr = errors.New("sni ile yayinlanan tunel bir alan adi ister (no_domain kullanilamaz)")
	}
	if perr != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_proto", perr.Error())
		return
	}
	raw := proto != store.ProtoHTTP
	if body.Name == "" || body.ClientID == "" || body.Target == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "missing_fields",
			"name, client_id ve target zorunlu")
		return
	}
	name := strings.ToLower(strings.TrimSpace(body.Name))
	if err := validateLabel(name); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_name", err.Error())
		return
	}
	// Otomatik kapsamli ad (ad--kiraci) verilecekse marka deseni reddedilir.
	if !body.NoDomain && body.HostnameID == "" && store.ContainsBrandKeyword(name) {
		writeJSONError(w, http.StatusConflict, "name_reserved", brandReservedMsg)
		return
	}
	if raw && !validRawTarget(body.Target) {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_target",
			"tcp/udp tunelinde target host:port biciminde olmali (or. localhost:25565)")
		return
	}
	if !raw && !validTarget(body.Target) {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_target",
			"target http:// veya https:// ile baslamali")
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	// O1: limit denetimi -> tunel + ad ekleme kiraci basina sirali; kilit ad baglama
	// bittikten sonra (tunelsChanged/yonlendirme tazelemesinden ONCE) birakilir.
	unlock, ok := s.lockQuota(w, r, tenantID, entitlements.QuotaTunnels)
	if !ok {
		return
	}
	defer unlock()
	if s.Entitlements != nil {
		if err := s.Entitlements.CanCreateTunnel(r.Context(), tenantID); err != nil {
			writeEntitlementError(w, err)
			return
		}
	}
	if raw && exposure == store.ExposurePort && !isPlatformAdmin(r.Context()) {
		if err := s.checkPortQuota(r.Context(), tenantID); err != nil {
			writeEntitlementError(w, err)
			return
		}
	}
	if _, err := s.Store.GetClient(r.Context(), tenantID, body.ClientID); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "client_not_found",
			"belirtilen client_id bulunamadi")
		return
	}
	// O6 (F16): erisimi kisitli bir cihaza tunel acilamaz.
	if !s.requireDeviceAccess(w, r, tenantID, body.ClientID) {
		return
	}

	projID, _ := s.projectFor(r)
	// Gecici tunel. Ust sinir var cunku "gecici" olan sey uzatilabilir
	// olmamali; daha uzun omur isteyen kalici tunel acar.
	if body.TTLSec > 0 && (body.TTLSec < MinTunnelTTLSec || body.TTLSec > MaxTunnelTTLSec) {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_ttl",
			fmt.Sprintf("ttl_sec %d ile %d saniye arasinda olmali", MinTunnelTTLSec, MaxTunnelTTLSec))
		return
	}

	// Adres hazirligi tunel ACILMADAN yapilir: tunel ya adresiyle birlikte olusur
	// ya da hic olusmaz (adressiz tunel yalniz no_domain=true ile ISTENEREK acilir).
	// hostname_id verildiyse o bos ad, yoksa (no_domain degilse) girilen ada gore
	// otomatik kapsamli ad kullanilir.
	var picked store.Hostname // hostname_id ile secilen ad
	autoFQDN := ""            // otomatik kapsamli ad
	switch {
	case body.HostnameID != "":
		h, err := s.Store.GetHostnameByID(r.Context(), tenantID, body.HostnameID)
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusUnprocessableEntity, "hostname_not_found",
				"belirtilen hostname_id bulunamadi")
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		picked = h
	case !body.NoDomain && s.PlatformDomain != "":
		tenant, err := s.Store.GetTenant(r.Context(), tenantID)
		if err != nil {
			s.fail(w, err)
			return
		}
		autoFQDN = scopedFQDN(name, tenant.Slug, s.PlatformDomain)
	}

	var t store.Tunnel
	var err error
	if body.TTLSec > 0 {
		expires := time.Now().UTC().Add(time.Duration(body.TTLSec) * time.Second)
		t, err = s.Store.CreateEphemeralTunnel(r.Context(), tenantID, body.ClientID, body.Target, projID, expires)
	} else {
		t, err = s.Store.CreateTunnelWithProject(r.Context(), tenantID, body.ClientID, body.Target, projID)
	}
	if err != nil {
		s.fail(w, err)
		return
	}

	// Ham TCP/UDP: tur ve genel port, tunel duyurulmadan ONCE yazilir; port alinamazsa
	// tunel geri alinir (portsuz, erisilemeyen bir tunel kalmasin).
	if raw {
		newID := t.ID
		t, err = s.Store.UpdateTunnel(r.Context(), tenantID, newID, store.TunnelPatch{Proto: &proto, Exposure: &exposure})
		if err != nil {
			s.rollbackNewTunnel(r, tenantID, newID)
			s.fail(w, err)
			return
		}
		if exposure == store.ExposurePort {
			a, aerr := s.allocateTunnelPort(r.Context(), tenantID, t.ID)
			if aerr != nil {
				s.rollbackNewTunnel(r, tenantID, t.ID)
				s.logger().Warn("rezerve port tahsis edilemedi", "tunnel", t.ID, "hata", aerr)
				writeJSONError(w, http.StatusServiceUnavailable, "port_unavailable",
					"su anda bos genel port yok; biraz sonra yeniden deneyin")
				return
			}
			t.PublicPort, t.PublicIP = a.Port, a.Key
		}
		s.fillPublicHost(&t)
	}

	// Ad baglama basarisiz olursa (ayni anda baska biri adi aldiysa, DB hatasi)
	// tunel geri alinir; istemci yaniti aldiginda yarim kalmis tunel kalmaz.
	switch {
	case picked.ID != "":
		if err := s.Store.AttachHostname(r.Context(), tenantID, picked.ID, t.ID); err != nil {
			s.rollbackNewTunnel(r, tenantID, t.ID)
			s.fail(w, err)
			return
		}
		picked.TunnelID = t.ID
		s.decorateHostname(&picked)
		t.Hostnames = []store.Hostname{picked}
	case autoFQDN != "":
		h, err := s.Store.AddHostnameWithProject(r.Context(), tenantID, t.ID, autoFQDN, store.HostTypeScoped, projID)
		if errors.Is(err, store.ErrHostnameTaken) {
			// A4 #15: kalici tunel silinince kapsamli ad kiracida bos (tunnel_id NULL)
			// kaliyor; ayni adla yeniden olusturma 409 aliyordu. Ad AYNI kiracinin bos,
			// askida olmayan kapsamli adiysa yeniden baglanir. Baska kiracinin adi ya da
			// baska tunele bagli ad icin 409 aynen kalir (rezervasyon korunur). Ayni
			// kiracinin esanli olusturmalari kota kilidi altinda sirali.
			if free, ferr := s.reusableScopedHostname(r.Context(), tenantID, autoFQDN); ferr == nil {
				if aerr := s.Store.AttachHostname(r.Context(), tenantID, free.ID, t.ID); aerr == nil {
					free.TunnelID = t.ID
					h, err = free, nil
				}
			}
		}
		if err != nil {
			s.rollbackNewTunnel(r, tenantID, t.ID)
			if errors.Is(err, store.ErrHostnameTaken) {
				writeJSONError(w, http.StatusConflict, "hostname_taken", autoFQDN+" zaten alinmis")
				return
			}
			s.fail(w, err)
			return
		}
		s.decorateHostname(&h)
		t.Hostnames = []store.Hostname{h}
		s.autoScanHostname(r.Context(), autoFQDN)
	}
	unlock()

	s.tunnelsChanged()
	s.pushClientConfig(body.ClientID)
	s.Events.PublishTenant(tenantID, events.TypeTunnelCreated, t)
	s.audit(r, "tunnel.create", t.ID, body.Target)
	writeJSON(w, http.StatusCreated, t)
}

// reusableScopedHostname, fqdn kiracinin KENDI bos (tunele bagli olmayan), askida
// olmayan kapsamli adiysa onu doner; aksi halde ErrNotFound.
func (s *Server) reusableScopedHostname(ctx context.Context, tenantID, fqdn string) (store.Hostname, error) {
	h, err := s.Store.GetHostnameByFQDN(ctx, fqdn)
	if err != nil {
		return store.Hostname{}, err
	}
	if h.TenantID != tenantID || h.TunnelID != "" || h.Type != store.HostTypeScoped {
		return store.Hostname{}, store.ErrNotFound
	}
	return h, nil
}

// rollbackNewTunnel, createTunnel'da ad baglanamayan yeni tuneli siler. Istek
// iptal edilmis olsa bile (istemci baglantiyi kapatmis) silme tamamlanmali ki
// adressiz tunel artigi kalmasin; bu yuzden iptalden bagimsiz baglam kullanir.
func (s *Server) rollbackNewTunnel(r *http.Request, tenantID, tunnelID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := s.Store.DeleteTunnel(ctx, tenantID, tunnelID); err != nil {
		s.logger().Error("adi baglanamayan tunel geri alinamadi", "tunnel", tunnelID, "hata", err)
	}
}

func (s *Server) getTunnel(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeTunnelsRead) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	t, err := s.Store.GetTunnel(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if t.Hostnames, err = s.Store.ListHostnamesByTunnel(r.Context(), tenantID, t.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.decorateHostnames(t.Hostnames)
	s.fillPublicHost(&t)
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) updateTunnel(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeTunnelsWrite) {
		return
	}
	var body struct {
		Target   *string `json:"target"`
		Enabled  *bool   `json:"enabled"`
		ClientID *string `json:"client_id"`
		Proto    *string `json:"proto"`
		Exposure *string `json:"exposure"`
	}
	if !decode(w, r, &body) {
		return
	}
	// Hedef, HTTP tünelinde http(s):// olmalı; ham TCP/UDP'de host:port
	// (opsiyonel tcp://) kabul edilir. Kesin proto burada bilinmeyebilir, bu
	// yüzden iki biçimden birine uyması yeter.
	if body.Target != nil && !validTarget(*body.Target) && !validRawTarget(*body.Target) {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_target",
			"target http(s):// ile başlamalı veya host:port biçiminde olmalı")
		return
	}
	// Protokol / maruziyet doğrulaması + normalizasyon.
	if body.Proto != nil || body.Exposure != nil {
		proto, exposure, err := normalizeProtoExposure(body.Proto, body.Exposure)
		if err != nil {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalid_proto", err.Error())
			return
		}
		body.Proto = &proto
		body.Exposure = &exposure
	}

	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}

	// Ozel kaynak (F17) PATCH ile public yapilamaz ve protokolu degistirilemez:
	// aksi halde exposure=port ile kurum ici bir kaynak internete acilirdi.
	// Hedef ve etkinlik degistirilebilir; public yapmak icin silip yeniden olusturun.
	if body.Proto != nil || body.Exposure != nil {
		if cur, err := s.Store.GetTunnel(r.Context(), tenantID, r.PathValue("id")); err == nil &&
			cur.Exposure == store.ExposurePrivate {
			writeJSONError(w, http.StatusUnprocessableEntity, "private_resource",
				"özel kaynağın protokolü veya maruziyeti değiştirilemez; public yapmak için silip yeniden oluşturun")
			return
		}
	}

	// İstemci değişikliği: yeni istemci bu kiracıya ait mi? Eski istemciyi de
	// öğren ki tüneli ondan düşürecek config_update itebilelim.
	oldClientID := ""
	// O6 (F16): mevcut tunelin bagli oldugu cihaza erisim yoksa guncelleme de yok.
	if cur, err := s.Store.GetTunnel(r.Context(), tenantID, r.PathValue("id")); err == nil {
		if !s.requireDeviceAccess(w, r, tenantID, cur.ClientID) {
			return
		}
		// Suresi dolan gecici tunel yeniden acilamaz (yalniz silinir).
		if cur.ExpiredAt != nil {
			writeJSONError(w, http.StatusConflict, "tunnel_expired",
				"gecici tunelin suresi doldu; yeniden acilamaz, silip yeniden olusturun")
			return
		}
	}
	if body.ClientID != nil {
		if strings.TrimSpace(*body.ClientID) == "" {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalid_client", "client_id boş olamaz")
			return
		}
		if _, err := s.Store.GetClient(r.Context(), tenantID, *body.ClientID); err != nil {
			writeJSONError(w, http.StatusUnprocessableEntity, "client_not_found", "belirtilen client_id bulunamadi")
			return
		}
		if !s.requireDeviceAccess(w, r, tenantID, *body.ClientID) {
			return
		}
		if cur, err := s.Store.GetTunnel(r.Context(), tenantID, r.PathValue("id")); err == nil {
			oldClientID = cur.ClientID
		}
	}

	// K3: port moduna (yeni port gerektirecek sekilde) geciliyorsa kiraci port
	// kotasi UpdateTunnel'dan ONCE denetlenir; platform yoneticisi muaf.
	if body.Exposure != nil && *body.Exposure == store.ExposurePort && body.Proto != nil &&
		(*body.Proto == store.ProtoTCP || *body.Proto == store.ProtoUDP) && !isPlatformAdmin(r.Context()) {
		if cur, gerr := s.Store.GetTunnel(r.Context(), tenantID, r.PathValue("id")); gerr == nil && cur.PublicPort == 0 {
			if qerr := s.checkPortQuota(r.Context(), tenantID); qerr != nil {
				writeEntitlementError(w, qerr)
				return
			}
		}
	}

	t, err := s.Store.UpdateTunnel(r.Context(), tenantID, r.PathValue("id"),
		store.TunnelPatch{Target: body.Target, Enabled: body.Enabled, ClientID: body.ClientID, Proto: body.Proto, Exposure: body.Exposure})
	if err != nil {
		s.fail(w, err)
		return
	}

	// Rezerve port yaşam döngüsü: port modundaysa ve portu yoksa tahsis et;
	// port modundan çıktıysa portu serbest bırak.
	if t.Exposure == store.ExposurePort && (t.Proto == store.ProtoTCP || t.Proto == store.ProtoUDP) {
		if t.PublicPort == 0 {
			if a, aerr := s.allocateTunnelPort(r.Context(), tenantID, t.ID); aerr == nil {
				t.PublicPort, t.PublicIP = a.Port, a.Key
			} else {
				s.Logger.Warn("rezerve port tahsis edilemedi", "tunnel", t.ID, "hata", aerr)
			}
		}
	} else if t.PublicPort != 0 {
		if err := s.Store.SetTunnelPort(r.Context(), tenantID, t.ID, 0); err == nil {
			t.PublicPort, t.PublicIP = 0, ""
		}
	}
	s.fillPublicHost(&t)

	s.tunnelsChanged()
	s.pushClientConfig(t.ClientID)
	if oldClientID != "" && oldClientID != t.ClientID {
		s.pushClientConfig(oldClientID) // eski istemciden tüneli düşür
	}
	s.Events.PublishTenant(tenantID, events.TypeTunnelUpdated, t)
	detail := ""
	if body.Target != nil {
		detail = "target=" + *body.Target
	}
	if body.Enabled != nil {
		detail += fmt.Sprintf(" enabled=%t", *body.Enabled)
	}
	s.audit(r, "tunnel.update", t.ID, strings.TrimSpace(detail))
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) deleteTunnel(w http.ResponseWriter, r *http.Request) {
	if !requireScopeAny(w, r, ScopeTunnelsWrite, ScopeTunnelsDelete) {
		return
	}
	if !s.requirePrivilegedCaller(w, r) {
		return
	}
	id := r.PathValue("id")
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant",
			"istek kiraci kapsami olmadan ulasti")
		return
	}
	// Silmeden ONCE istemciyi ogren; silindikten sonra o istemciye guncel
	// (artik bu tunel olmayan) listeyi config_update ile it.
	clientID := ""
	if t, err := s.Store.GetTunnel(r.Context(), tenantID, id); err == nil {
		clientID = t.ClientID

		if t.Ephemeral {
			// Gecici tunelin otomatik (scoped) adi tunelle birlikte serbest kalir.
			if hs, herr := s.Store.ListHostnamesByTunnel(r.Context(), tenantID, id); herr == nil {
				for _, h := range hs {
					if h.Type == store.HostTypeScoped {
						_ = s.Store.DeleteHostname(r.Context(), tenantID, h.ID)
					}
				}
			}
		}
	}
	if err := s.Store.DeleteTunnel(r.Context(), tenantID, id); err != nil {
		s.fail(w, err)
		return
	}
	s.tunnelsChanged()
	s.pushClientConfig(clientID)
	s.Events.PublishTenant(tenantID, events.TypeTunnelDeleted, map[string]string{"id": id})
	s.audit(r, "tunnel.delete", id, "")
	w.WriteHeader(http.StatusNoContent)
}

// --- tunnel access control (FAZ 1a) ----------------------------------------

// accessConfigOut, politika config'ini panele/istemciye GÜVENLİ döndürür:
// password_hash ASLA dışa verilmez, yerine has_password bilgisi konur.
func accessConfigOut(p store.TunnelAccessPolicy) map[string]any {
	var raw map[string]any
	_ = json.Unmarshal(p.Config, &raw)
	if raw == nil {
		raw = map[string]any{}
	}
	safe := map[string]any{}
	if u, ok := raw["username"]; ok {
		safe["username"] = u
	}
	if _, ok := raw["password_hash"]; ok {
		safe["has_password"] = true
	}
	if v, ok := raw["providers"]; ok {
		safe["providers"] = v
	}
	if v, ok := raw["allowed_emails"]; ok {
		safe["allowed_emails"] = v
	}
	if v, ok := raw["allowed_groups"]; ok {
		safe["allowed_groups"] = v
	}
	pol := visitorauth.PolicyFromConfig(p.Config)
	safe["session_ttl_minutes"] = pol.TTLMinutes // 0 = varsayilan (12 saat)
	safe["session_sliding"] = pol.Sliding
	return map[string]any{
		"tunnel_id": p.TunnelID, "mode": p.Mode, "enabled": p.Enabled, "config": safe,
	}
}

func (s *Server) getTunnelAccess(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeTunnelsRead) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant", "istek kiraci kapsami olmadan ulasti")
		return
	}
	p, err := s.Store.GetTunnelAccessPolicy(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accessConfigOut(p))
}

func (s *Server) setTunnelAccess(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeTunnelsWrite) {
		return
	}
	if !s.requirePrivilegedCaller(w, r) {
		return
	}
	tenantID, ok := s.tenantFor(r)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "no_tenant", "istek kiraci kapsami olmadan ulasti")
		return
	}
	id := r.PathValue("id")
	var body struct {
		Mode    string `json:"mode"`
		Enabled bool   `json:"enabled"`
		Config  struct {
			Username      string   `json:"username"`
			Password      string   `json:"password"` // düz metin — burada hash'lenir
			Providers     []string `json:"providers"`
			AllowedEmails []string `json:"allowed_emails"`
			AllowedGroups []string `json:"allowed_groups"` // Z4: kiraci IdP gruplari
			// Ziyaretci oturumu: nil = mevcut deger korunur; 0 = varsayilan (12 saat).
			SessionTTLMinutes *int  `json:"session_ttl_minutes"`
			SessionSliding    *bool `json:"session_sliding"`
		} `json:"config"`
	}
	if !decode(w, r, &body) {
		return
	}
	var prevPol visitorauth.SessionPolicy
	if cur, err := s.Store.GetTunnelAccessPolicy(r.Context(), tenantID, id); err == nil {
		prevPol = visitorauth.PolicyFromConfig(cur.Config)
	}
	pol := prevPol
	if v := body.Config.SessionTTLMinutes; v != nil {
		if !visitorauth.ValidSessionMinutes(*v) {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalid_session_ttl",
				"session_ttl_minutes 0 (varsayilan) veya 15 ile 43200 (30 gun) arasinda olmalidir")
			return
		}
		pol.TTLMinutes = *v
	}
	if v := body.Config.SessionSliding; v != nil {
		pol.Sliding = *v
	}
	mode := strings.TrimSpace(body.Mode)
	if mode == "" {
		mode = "none"
	}
	if mode != "none" && mode != "basic" && mode != "oauth" {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_mode", "mode none|basic|oauth olmalidir")
		return
	}

	var cfg []byte
	switch mode {
	case "basic":
		if strings.TrimSpace(body.Config.Username) == "" {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalid_config", "basic mod icin username zorunlu")
			return
		}
		hash := ""
		if body.Config.Password != "" {
			h, err := auth.HashSecret(body.Config.Password)
			if err != nil {
				s.fail(w, err)
				return
			}
			hash = h
		} else {
			// Parola verilmediyse mevcut hash'i koru (username/enabled güncellemesi).
			if cur, err := s.Store.GetTunnelAccessPolicy(r.Context(), tenantID, id); err == nil {
				var c struct {
					PasswordHash string `json:"password_hash"`
				}
				_ = json.Unmarshal(cur.Config, &c)
				hash = c.PasswordHash
			}
			if hash == "" {
				writeJSONError(w, http.StatusUnprocessableEntity, "invalid_config", "basic mod icin password zorunlu")
				return
			}
		}
		cfg, _ = json.Marshal(map[string]any{"username": strings.TrimSpace(body.Config.Username), "password_hash": hash,
			"session_ttl_minutes": pol.TTLMinutes, "session_sliding": pol.Sliding})
	case "oauth":
		cfg, _ = json.Marshal(map[string]any{
			"providers": body.Config.Providers, "allowed_emails": body.Config.AllowedEmails,
			"allowed_groups":      body.Config.AllowedGroups,
			"session_ttl_minutes": pol.TTLMinutes, "session_sliding": pol.Sliding,
		})
	default:
		cfg = []byte("{}")
		pol = visitorauth.SessionPolicy{}
	}

	if err := s.Store.SetTunnelAccessPolicy(r.Context(), tenantID, store.TunnelAccessPolicy{
		TunnelID: id, Mode: mode, Config: cfg, Enabled: body.Enabled,
	}); err != nil {
		s.fail(w, err)
		return
	}
	// Router snapshot'ını hemen tazele ki politika beklemeden etkin olsun.
	s.tunnelsChanged()
	s.audit(r, "tunnel.access", id, "mode="+mode)
	if pol != prevPol {
		s.audit(r, "tunnel.access.session", id, fmt.Sprintf("ttl_min=%d sliding=%t (onceki ttl_min=%d sliding=%t)",
			pol.TTLMinutes, pol.Sliding, prevPol.TTLMinutes, prevPol.Sliding))
		s.recordSessionAccessEvent(r, tenantID, id, mode, accesslog.ReasonSessionTTLChanged, "")
	}

	p, err := s.Store.GetTunnelAccessPolicy(r.Context(), tenantID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accessConfigOut(p))
}

// --- requests / events -----------------------------------------------------

func (s *Server) listRequests(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeAnalyticsRead) {
		return
	}
	q := r.URL.Query()
	limit := 200
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = min(n, 1000)
		}
	}

	// Kalici depo (Postgres) varsa gelismis filtreli sorgu; yoksa bellek ring.
	if s.Store != nil {
		f := reqlog.Filter{
			TunnelID: q.Get("tunnel_id"),
			Hostname: q.Get("hostname"),
			Method:   q.Get("method"),
			Query:    q.Get("q"),
			Limit:    limit,
		}
		if v := q.Get("offset"); v != "" {
			f.Offset, _ = strconv.Atoi(v)
		}
		// Status: "2xx"/"4xx" (sinif) veya "404" (kesin).
		if st := q.Get("status"); st != "" {
			if strings.HasSuffix(st, "xx") && len(st) == 3 {
				if d, err := strconv.Atoi(st[:1]); err == nil {
					f.StatusMin, f.StatusMax = d*100, d*100+99
				}
			} else if n, err := strconv.Atoi(st); err == nil {
				f.StatusMin, f.StatusMax = n, n
			}
		}
		// Ingress'in proxy'lemeden reddettigi istekler: ?rejected=true veya ?reason=ip_forbidden.
		f.Reason = q.Get("reason")
		if v := q.Get("rejected"); v == "true" || v == "1" {
			f.Rejected = true
		}
		if v := q.Get("min_dur"); v != "" {
			f.MinDurMS, _ = strconv.ParseInt(v, 10, 64)
		}
		if v := strings.TrimSpace(q.Get("ip")); v != "" && len(v) <= 64 {
			f.ClientIP = v
		}
		if v := q.Get("max_dur"); v != "" {
			f.MaxDurMS, _ = strconv.ParseInt(v, 10, 64)
		}
		if v := q.Get("since"); v != "" {
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				f.Since = t
			}
		}
		if v := q.Get("until"); v != "" {
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				f.Until = t
			}
		}
		// Kiraci kapsami: Genel Bakis HER ZAMAN ETKIN kiracinin loglarini gosterir
		// (platform admin baska org'a "Yonetime Gec" yaptiginda o org'un loglarini
		// gorur; aksi halde kendi org'unun trafigini gorurdu — capraz-kiraci
		// sizinti). Platform geneli izleme /platform sayfasindadir.
		if tenantID, ok := s.tenantFor(r); ok {
			f.TenantID = tenantID
			// Proje kapsami (tunel/istemci listeleriyle ayni): secili proje.
			if projID, _ := s.projectFor(r); projID != "" {
				f.ProjectID = projID
			}
		}

		// COUNT(*) buyuk tabloda pahali: toplam yerine limit+1 getirip X-Has-More yazilir.
		f.Limit = limit + 1
		if logs, err := s.Store.QueryRequestLogs(r.Context(), f); err == nil {
			more := len(logs) > limit
			if more {
				logs = logs[:limit]
			}
			if logs == nil {
				logs = []reqlog.Entry{}
			}
			setHasMore(w, more)
			writeJSON(w, http.StatusOK, logs)
			return
		}
		// Sorgu hatasinda bellek ring'e dus (asagida).
	}

	// Bellek ring fallback (Postgres sorgusu basarisizsa): tenant'a gore suz.
	entries := s.Log.List(limit, q.Get("tunnel_id"))
	if tenantID, ok := s.tenantFor(r); ok && tenantID != "" {
		scoped := make([]reqlog.Entry, 0, len(entries))
		for _, e := range entries {
			if e.TenantID == tenantID {
				scoped = append(scoped, e)
			}
		}
		entries = scoped
		if projID, _ := s.projectFor(r); projID != "" {
			if set, err := s.projectTunnelSet(r.Context(), tenantID, projID); err == nil {
				inProj := make([]reqlog.Entry, 0, len(entries))
				for _, e := range entries {
					if set[e.TunnelID] {
						inProj = append(inProj, e)
					}
				}
				entries = inProj
			} else {
				entries = []reqlog.Entry{} // fail-closed
			}
		}
	}
	if reason, rej := q.Get("reason"), q.Get("rejected"); reason != "" || rej == "true" || rej == "1" {
		kept := make([]reqlog.Entry, 0, len(entries))
		for _, e := range entries {
			if (reason != "" && reqlog.MatchReason(reason, e.RejectReason)) || (reason == "" && e.RejectReason != "") {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	writeJSON(w, http.StatusOK, entries)
}

// stream, GET /api/v1/events — SSE canli olay akisi.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	if !requireScope(w, r, ScopeAnalyticsRead) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "streaming_unsupported",
			"bu baglanti akis desteklemiyor")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Ara proxy'ler SSE'yi tamponlamasin.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch, stop := s.Events.Subscribe()
	defer stop()

	// Kiraci kapsami: bu akis yalnizca ETKIN kiracinin olaylarini gonderir
	// (request.completed, tunnel.*, client.*). Aksi halde baska kiracinin tunel
	// hedefleri/istemci kimlikleri ve canli trafigi sizardi.
	viewerTenant, _ := s.tenantFor(r)
	// Proje kapsami: istek kayitlari yalniz secili projenin tunelleri icin gonderilir.
	viewerProject, _ := s.projectFor(r)
	var projScope *projectTunnelCache
	if viewerProject != "" && viewerTenant != "" {
		projScope = &projectTunnelCache{s: s, tenant: viewerTenant, project: viewerProject}
	}

	// Bosta kalan baglantiyi ara proxy'ler kapatmasin diye periyodik yorum.
	ticker := time.NewTicker(events.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return

		case <-ticker.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()

		case e, open := <-ch:
			if !open {
				return
			}
			if !streamEventVisible(e, viewerTenant) {
				continue
			}
			if projScope != nil {
				if entry, ok := e.Data.(reqlog.Entry); ok && !projScope.has(r.Context(), entry.TunnelID) {
					continue
				}
			}
			data, err := json.Marshal(e.Data)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, data)
			flusher.Flush()
		}
	}
}

// streamEventVisible, SSE olayinin izleyen kiraciya gonderilip
// gonderilemeyecegini soyler. Olay etiketi yoksa istek kaydinin kiracisina
// bakilir; kiraci hic belirlenemiyorsa olay gizlenir (fail-closed).
func streamEventVisible(e events.Event, viewerTenant string) bool {
	if e.Tenant == "" {
		if entry, ok := e.Data.(reqlog.Entry); ok {
			e.Tenant = entry.TenantID
		}
	}
	if !e.VisibleTo(viewerTenant) {
		return false
	}
	// Istek kaydi etiketle celisirse (programlama hatasi) gonderme.
	if entry, ok := e.Data.(reqlog.Entry); ok && entry.TenantID != "" && entry.TenantID != viewerTenant {
		return false
	}
	return true
}

// --- yardimcilar -----------------------------------------------------------

func validTarget(t string) bool {
	return strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://")
}

// validRawTarget, ham TCP/UDP tünel hedefini doğrular: host:port veya
// tcp://host:port / udp://host:port. Port 1-65535 aralığında olmalı.
func validRawTarget(t string) bool {
	t = strings.TrimSpace(t)
	for _, p := range []string{"tcp://", "udp://"} {
		t = strings.TrimPrefix(t, p)
	}
	t = strings.TrimSuffix(t, "/")
	host, port, err := net.SplitHostPort(t)
	if err != nil || host == "" {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

// normalizeProtoExposure, proto/exposure ikilisini doğrular ve normalize eder.
// http her zaman auto'ya düşer; tcp/udp için varsayılan maruziyet 'port'tur.
// Not: panel her zaman ikisini birlikte gönderir; proto nil ise http varsayılır.
func normalizeProtoExposure(protoP, exposureP *string) (proto, exposure string, err error) {
	proto = store.ProtoHTTP
	if protoP != nil {
		proto = strings.ToLower(strings.TrimSpace(*protoP))
	}
	switch proto {
	case store.ProtoHTTP:
		return store.ProtoHTTP, store.ExposureAuto, nil
	case store.ProtoTCP, store.ProtoUDP:
		// devam
	default:
		return "", "", fmt.Errorf("proto http|tcp|udp olmalidir")
	}
	if exposureP != nil {
		exposure = strings.ToLower(strings.TrimSpace(*exposureP))
	}
	switch exposure {
	case "", store.ExposureAuto:
		exposure = store.ExposurePort // tcp/udp varsayılanı: rezerve-port
	case store.ExposurePort, store.ExposureSNI:
		// geçerli
	default:
		return "", "", fmt.Errorf("exposure port|sni olmalidir")
	}
	return proto, exposure, nil
}

func (s *Server) tunnelsChanged() {
	if s.OnTunnelChange != nil {
		s.OnTunnelChange()
	}
}

// pushClientConfig, panelden tunel eklenip/silinip/degistirilince BAGLI istemciye
// guncel tunel listesini config_update ile gonderir. Boylece masaustu uygulamasi
// (ve agent) yeniden baglanmaya gerek kalmadan aninda tazelenir. Istemci bagli
// degilse sessizce gecer (bir sonraki hello_ack'te zaten guncel liste gider).
//
// ASENKRON: WS yazimi (Session.Send) writeMu tutar ve yavas/tikali bir istemcide
// writeTimeout'a kadar bloklanabilir. Bunu HTTP yaniti icinde beklememek icin
// ayri bir goroutine + kopuk (detached) context ile calistiririz; istek context'i
// yanit dondugunde iptal olacagi icin kullanilmaz.
func (s *Server) pushClientConfig(clientID string) {
	if s.Hub == nil || clientID == "" {
		return
	}
	sess, ok := s.Hub.Get(clientID)
	if !ok {
		return
	}
	obs.Go(s.logger(), "api_config_push", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		tunnels, err := s.Store.ListTunnelsByClient(ctx, clientID)
		if err != nil {
			s.logger().Warn("config_update: tuneller alinamadi", "client", clientID, "hata", err)
			return
		}
		names, err := s.Store.ListHostnamesByClient(ctx, clientID)
		if err != nil {
			s.logger().Warn("config_update: adlar alinamadi", "client", clientID, "hata", err)
			return
		}
		byTunnel := make(map[string][]string, len(tunnels))
		for _, n := range names {
			byTunnel[n.TunnelID] = append(byTunnel[n.TunnelID], s.publicFQDN(n.FQDN))
		}
		specs := make([]protocol.TunnelSpec, 0, len(tunnels))
		for _, t := range tunnels {
			if t.Enabled {
				specs = append(specs, protocol.TunnelSpec{ID: t.ID, Hostnames: byTunnel[t.ID], Target: t.Target})
			}
		}
		// Uzak ayarlar da ayni mesajla gider (FAZ 3 / F15). Okunamazsa
		// tunel listesi yine de itilir: ayar hatasi tunel guncellemesini
		// bloklamamali.
		settings, err := s.Store.GetDeviceConfigByClient(ctx, clientID)
		if err != nil {
			s.logger().Warn("config_update: cihaz ayarlari alinamadi", "client", clientID, "hata", err)
			settings = nil
		}
		if err := sess.Send(ctx, protocol.ConfigUpdate{
			Type:     protocol.TypeConfigUpdate,
			Tunnels:  specs,
			Settings: settings,
		}, protocol.TypeConfigUpdate); err != nil {
			s.logger().Warn("config_update gonderilemedi", "client", clientID, "hata", err)
		}
	})
}

func (s *Server) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "not_found", "kayit bulunamadi")
		return
	}
	// Postgres: NUL/gecersiz metin gosterimi (22021, 22P02) = bozuk yol parametresi.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == "22021" || pgErr.Code == "22P02") {
		writeJSONError(w, http.StatusNotFound, "not_found", "kayit bulunamadi")
		return
	}
	s.logger().Error("API hatasi", "hata", err, "request_id", requestIDOf(w))
	writeJSONError(w, http.StatusInternalServerError, "internal", "beklenmeyen hata")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// decode, JSON govdesini cozer. Basarisizsa yaniti kendisi yazar ve false doner.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	// Govde siniri: yonetim API'sinde buyuk govde beklenmiyor; sinirsiz
	// okumak bellek tuketme vektoru olurdu.
	var raw json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&raw); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return false
	}
	// A4 #10: `null` govdesi Go'da hedefi degistirmeden "basarili" cozuluyordu; isleyici
	// sifir degerli govdeyle devam edip ayari sifirliyordu (PUT .../access null -> erisim
	// denetimi kapaniyordu; POST /tokens null -> tam yetkili token). Bos nesne `{}` acik
	// bir istek oldugu icin isleyicinin kendi anlamina birakilir.
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "govde null olamaz; JSON nesnesi bekleniyor")
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return false
	}
	return true
}
