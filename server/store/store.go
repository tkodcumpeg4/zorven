// Package store, sunucunun kalici verisine erisimi soyutlar.
//
// Tum DB erisimi bu arayuzun arkasindadir. MVP'de tek implementasyon SQLite;
// R4'te (multi-tenant) Postgres eklenecek ve degisiklik tek dosyayla sinirli kalacak.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/tkodcumpeg4/zorven/server/accesslog"
	"github.com/tkodcumpeg4/zorven/server/reqlog"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

var (
	ErrNotFound = errors.New("kayit bulunamadi")
	// ErrConflict: baska bir kayitla cakisma (or. alan adi baska kiracida dogrulanmis).
	ErrConflict = errors.New("kayit cakismasi")
	// ErrSSODenied: JIT kapali ve kullanici kiraciya uye degil.
	ErrSSODenied = errors.New("sso: kullanici bu organizasyona uye degil ve otomatik uyelik kapali")
	// ErrMCPKeyLimit: tunel basina MCP API anahtari siniri asildi.
	ErrMCPKeyLimit = errors.New("mcp anahtar siniri asildi")
	// ErrMailAppPasswordLimit: kutu basina aktif uygulama parolasi siniri asildi.
	ErrMailAppPasswordLimit = errors.New("uygulama parolasi siniri asildi")
	ErrHostnameTaken        = errors.New("hostname zaten bir tunele bagli")
	ErrTenantNotFound       = errors.New("kiraci bulunamadi")
	ErrUserNotFound         = errors.New("kullanici bulunamadi")
	ErrProjectSlugTaken     = errors.New("proje slug zaten kullanımda")
	ErrProjectDefaultDelete = errors.New("varsayılan proje silinemez")
	// ErrProjectNotEmpty: projede hala secret/policy var; silinirse
	// bu kayitlar hicbir projede listelenmez ve gorunmez olurdu.
	ErrProjectNotEmpty   = errors.New("proje bos degil")
	ErrSecretNameTaken   = errors.New("secret adı zaten kullanımda")
	ErrSecretKeyMissing  = errors.New("secret şifreleme anahtarı yapılandırılmamış")
	ErrUnknownKeyVersion = errors.New("bilinmeyen secret anahtar sürümü")
	ErrPolicyNameTaken   = errors.New("policy adı zaten kullanımda")
	ErrInvitationExpired = errors.New("davetin süresi dolmuş")
	ErrInvitationEmail   = errors.New("bu davet başka bir e-posta adresine gönderilmiş")
	ErrInvitationClosed  = errors.New("bu davet artık geçerli değil")
)

// Project, bir kiraciya ait alt proje. FAZ 0 (F00).
type Project struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"created_at"`
}

// Secret, projeye ait sifreli bir sir. FAZ 1 (F06). Value ASLA listede/GET'te
// donmez; yalnizca CreateSecret sonucu (bir kez) tasir.
type Secret struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id"`
	ProjectID  string    `json:"project_id"`
	Name       string    `json:"name"`
	KeyVersion int       `json:"key_version"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Value      string    `json:"-"`
}

// Policy, birlesik edge gateway policy'si (match -> action). FAZ 1 (F04).
type Policy struct {
	ID        string          `json:"id"`
	TenantID  string          `json:"tenant_id"`
	ProjectID string          `json:"project_id"`
	Name      string          `json:"name"`
	Config    json.RawMessage `json:"config"`
	Enabled   bool            `json:"enabled"`
	Priority  int             `json:"priority"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	Bindings  []PolicyBinding `json:"bindings,omitempty"`
}

// PolicyBinding, bir policy'nin bir tunele veya hostname'e baglanmasi. FAZ 1 (F04).
type PolicyBinding struct {
	PolicyID string `json:"policy_id"`
	TunnelID string `json:"tunnel_id,omitempty"`
	Hostname string `json:"hostname,omitempty"`
}

// PolicyRoute, ingress router snapshot'i icin: bir host'a bagli etkin policy.
type PolicyRoute struct {
	Host string
	// TunnelID, bag bir tunele yapildiysa dolu (hostname bagi icin bos).
	TunnelID string
	Policy   Policy
}

// Tenant, sistemi kullanan bagimsiz bir musteri/hesap.
type Tenant struct {
	ID        string    `json:"id"`   // ten_xxxxxxxx
	Slug      string    `json:"slug"` // URL/subdomain'de kullanilacak kisa ad
	CreatedAt time.Time `json:"created_at"`
}

// Varsayilan kiraci: tek-sahipli kullanimda ve SQLite gocunde kullanilir.
//
// Kimlik dogrulama henuz kiraci SECMIYOR; o gelene kadar tum yonetim islemleri
// bu kiraci uzerinden yapilir. Sabit bir id kullaniyoruz ki goc ve testler ayni
// satiri beklesin.
const (
	DefaultTenantID   = "ten_default"
	DefaultTenantSlug = "default"
)

// User, GitHub ile giren bir kisi.
type User struct {
	ID string `json:"id"` // usr_xxxxxxxx
	// GitHubID, GitHub'in sayisal id'si. SABITTIR: kisi kullanici adini
	// degistirse bile hesap ayni kalir. Kimligi login ile takip etseydik ad
	// degisiminde YENI bir kiraci acilir ve kisi verisini kaybederdi.
	GitHubID    int64     `json:"-"`
	GitHubLogin string    `json:"github_login"`
	CreatedAt   time.Time `json:"created_at"`
}

// Kiraci uyelik rolleri.
const (
	RoleOwner  = "owner"
	RoleMember = "member"
)

// Plan adlari.
const (
	PlanFree       = "free"
	PlanHobby      = "hobby"
	PlanPro        = "pro"
	PlanTeam       = "team"
	PlanEnterprise = "enterprise"
)

// Abonelik durumlari.
const (
	SubStatusActive   = "active"
	SubStatusPastDue  = "past_due"
	SubStatusCanceled = "canceled"
	SubStatusTrialing = "trialing"
)

// Plan, veritabaninda tanimli dinamik plan yapisi.
type Plan struct {
	ID                     string `json:"id"`
	Name                   string `json:"name"`
	PriceMonthly           int    `json:"price_monthly"` // USD cent (0, 500, 1200, 2900)
	MaxClients             *int   `json:"max_clients"`   // nil = sinirsiz
	MaxTunnels             *int   `json:"max_tunnels"`   // nil = sinirsiz
	MaxCustomDomains       *int   `json:"max_custom_domains"`
	BandwidthLimitBytes    *int64 `json:"bandwidth_limit_bytes"`
	BandwidthNormalMbps    int    `json:"bandwidth_normal_mbps"`
	BandwidthThrottledMbps int    `json:"bandwidth_throttled_mbps"`
	MaxScreenStreams       *int   `json:"max_screen_streams"`
	ScreenMaxFPS           int    `json:"screen_max_fps"`
	LogRetentionDays       int    `json:"log_retention_days"`
	MaxMembers             *int   `json:"max_members"`
	HasAPIAccess           bool   `json:"has_api_access"`
	HasIPAllowlist         bool   `json:"has_ip_allowlist"`
	ExtraDevicePrice       int    `json:"extra_device_price"`
	ExtraGBPrice           int    `json:"extra_gb_price"`
	// FAZ 3.5: nil = sinirsiz.
	MaxProjects  *int `json:"max_projects"`   // organizasyon basina
	MaxOwnedOrgs *int `json:"max_owned_orgs"` // kullanici basina (sahip olunan)
	// MaxShortNames: kiraci basina kisa (global) ad <ad>.<platform> sayisi.
	// nil = sinirsiz; 0 = hic (Free/Hobby). Pro 1, Team 3, Enterprise 10.
	MaxShortNames *int `json:"max_short_names"`
	// MaxReservedPorts: kiraci basina rezerve TCP/UDP port sayisi (K3). nil = sinirsiz.
	MaxReservedPorts *int `json:"max_reserved_ports"`
}

// PortAddr, havuzdaki (IP yuva anahtari, port) cifti.
type PortAddr struct {
	IP   string
	Port int
}

// Subscription, bir kiracinin abonelik ve kaynak limiti detaylari.
type Subscription struct {
	TenantID             string     `json:"tenant_id"`
	Plan                 string     `json:"plan"`
	Status               string     `json:"status"`
	StripeCustomerID     string     `json:"stripe_customer_id,omitempty"`
	StripeSubscriptionID string     `json:"stripe_subscription_id,omitempty"`
	CurrentPeriodEnd     *time.Time `json:"current_period_end,omitempty"`
	MaxClients           int        `json:"max_clients"`
	MaxCustomDomains     int        `json:"max_custom_domains"`
	MaxTunnels           int        `json:"max_tunnels"`
	BandwidthLimitBytes  int64      `json:"bandwidth_limit_bytes"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
	// QuotaAnchorAt: kota doneminin capasi (0171; bkz. QuotaPeriod). Plan degisince yenilenir.
	QuotaAnchorAt time.Time `json:"-"`

	// Dinamik plan detaylari (plans tablosundan okunur)
	PlanDetails *Plan `json:"plan_details,omitempty"`
}

// TenantUsage, kiracinin anlik tukettigi kaynak sayilari.
type TenantUsage struct {
	ClientsCount        int   `json:"clients_count"`
	CustomDomainsCount  int   `json:"custom_domains_count"`
	TunnelsCount        int   `json:"tunnels_count"`
	BandwidthUsedBytes  int64 `json:"bandwidth_used_bytes"`
	ActiveScreenStreams int   `json:"active_screen_streams"`
	IsThrottled         bool  `json:"is_throttled"`
	// Kota donemi (QuotaPeriod): baslangic dahil, bitis haric, 00:00 UTC.
	QuotaPeriodStart time.Time `json:"quota_period_start"`
	QuotaPeriodEnd   time.Time `json:"quota_period_end"`
}

// Client, tunel acan ajan makine. api_contract.md §1 ile hizali.
type Client struct {
	ID string `json:"id"`
	// TenantID, kaydin sahibi kiraci. Disari VERILMEZ: kiraci zaten istegin
	// baglamindan bellidir, ayrica sizdirmaya gerek yok.
	TenantID  string    `json:"-"`
	ProjectID string    `json:"project_id,omitempty"`
	UserID    string    `json:"user_id,omitempty"`
	Name      string    `json:"name"`
	TokenID   string    `json:"-"` // public arama anahtari, asla disari verilmez
	TokenHash string    `json:"-"` // argon2id(secret)
	CreatedAt time.Time `json:"created_at"`

	// Asagidakiler DB'de tutulmaz; canli baglanti durumundan doldurulur.
	Status     string     `json:"status"` // online | offline
	Version    string     `json:"version,omitempty"`
	RemoteAddr string     `json:"remote_addr,omitempty"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	IsService  bool       `json:"is_service,omitempty"`
	AppKind    string     `json:"app_kind,omitempty"` // "desktop" | ""
	// Shells / DefaultShell: ajanin bildirdigi uzak terminal kabuklari (yalnizca
	// canli istemci; eski istemcilerde yok). Panel kabuk secicisi icin.
	Shells       []protocol.ShellInfo `json:"shells,omitempty"`
	DefaultShell string               `json:"default_shell,omitempty"`
	// Features: canli oturumun pazarladigi yetenekler (or. deploy_v1); cevrimdisi iken bos.
	Features []string `json:"features"`
	// UpdateAvailable/LatestVersion: bagli istemcinin surumu yayinlanan
	// manifest'ten eskiyse doldurulur (DB'de tutulmaz).
	UpdateAvailable bool              `json:"update_available,omitempty"`
	LatestVersion   string            `json:"latest_version,omitempty"`
	Metrics         *protocol.Metrics `json:"metrics,omitempty"`

	// Cihaz alanlari (FAZ 3 / F14). Bunlar DB'de TUTULUR: baglanti kopunca
	// kaybolmasinlar ki cihaz offline iken de tanimlanabilsin.
	Hostname     string            `json:"hostname,omitempty"`
	OS           string            `json:"os,omitempty"`   // "windows"
	Arch         string            `json:"arch,omitempty"` // "amd64"
	IPs          []string          `json:"ips,omitempty"`
	AgentVersion string            `json:"agent_version,omitempty"`
	LastMetrics  *protocol.Metrics `json:"last_metrics,omitempty"` // en son BILINEN metrik

	// Donanim ozeti (device_specs). Kullanici paylasimi kapattiysa ya da istemci eskiyse yok.
	Specs   *ClientSpecs `json:"specs,omitempty"`
	SpecsAt *time.Time   `json:"specs_at,omitempty"`
}

// Yuk dengeleme stratejileri (FAZ 4 / F21).
const (
	LBRoundRobin       = "round_robin"
	LBWeighted         = "weighted"
	LBLeastConnections = "least_connections"
	LBLatency          = "latency"
)

// TunnelLB, tunel basina yuk dengeleme + saglik kontrolu yapilandirmasi.
// TunnelUDP, UDP tunelinin sinirlari (FAZ 4 / F24). Kayit yoksa
// DefaultTunnelUDP uygulanir: herkeste flow ust siniri ve paket boyu siniri var.
type TunnelUDP struct {
	TunnelID       string `json:"tunnel_id"`
	TenantID       string `json:"-"`
	IdleTimeoutSec int    `json:"idle_timeout_sec"`
	MaxPacketBytes int    `json:"max_packet_bytes"`
	MaxPPS         int    `json:"max_pps"`      // 0 = sunucu varsayilani (ZORVEN_UDP_TUNNEL_PPS, vars. 20000)
	MaxFlowPPS     int    `json:"max_flow_pps"` // 0 = sunucu varsayilani (ZORVEN_UDP_FLOW_PPS, vars. 2000)
	MaxFlows       int    `json:"max_flows"`
}

// DefaultTunnelUDP, kayitsiz tunelin UDP sinirlari.
func DefaultTunnelUDP(tunnelID string) TunnelUDP {
	return TunnelUDP{TunnelID: tunnelID, IdleTimeoutSec: 90, MaxPacketBytes: 65507, MaxFlows: 1024}
}

// UDPStatMinute, bir UDP tunelinin bir dakikalik istatistik ozeti.
type UDPStatMinute struct {
	TunnelID     string    `json:"-"`
	TenantID     string    `json:"-"`
	Minute       time.Time `json:"minute"`
	PacketsIn    int64     `json:"packets_in"`
	PacketsOut   int64     `json:"packets_out"`
	BytesIn      int64     `json:"bytes_in"`
	BytesOut     int64     `json:"bytes_out"`
	FlowsNew     int64     `json:"flows_new"`
	FlowsPeak    int       `json:"flows_peak"`
	DroppedRate  int64     `json:"dropped_rate"`
	DroppedSize  int64     `json:"dropped_size"`
	DroppedFlows int64     `json:"dropped_flows"`

	// Olcum (FeatureUDPProbe). nil = o dakikada olcum yok (istemci desteklemiyor
	// ya da yanki gelmedi); DroppedDatagrams kuyruk tasmasiyla dusen datagramdir.
	RTTP50Ms         *float64 `json:"rtt_p50_ms"`
	RTTP95Ms         *float64 `json:"rtt_p95_ms"`
	ProbeLossPct     *float64 `json:"probe_loss_pct"`
	DroppedDatagrams int64    `json:"dropped_datagrams"`
}

// TCPStatMinute, bir ham TCP tunelinin bir dakikalik istatistik ozeti.
// Ortalama sure DurSumMs/DurCount'tan turetilir (birlestirmede agirlik korunur).
type TCPStatMinute struct {
	TunnelID        string    `json:"-"`
	TenantID        string    `json:"-"`
	Minute          time.Time `json:"minute"`
	ConnsNew        int64     `json:"conns_new"`
	ConnsPeak       int       `json:"conns_peak"`
	ConnsRejected   int64     `json:"conns_rejected"`
	RejectedIP      int64     `json:"rejected_ip"`
	RejectedDoor    int64     `json:"rejected_door"`
	RejectedOffline int64     `json:"rejected_offline"`
	RejectedDial    int64     `json:"rejected_dial"`
	BytesIn         int64     `json:"bytes_in"`
	BytesOut        int64     `json:"bytes_out"`
	DurSumMs        int64     `json:"dur_sum_ms"`
	DurCount        int64     `json:"dur_count"`
	DurMaxMs        int64     `json:"dur_max_ms"`
	DurAvgMs        float64   `json:"dur_avg_ms"`
}

type TunnelLB struct {
	TunnelID           string         `json:"tunnel_id"`
	TenantID           string         `json:"-"`
	Strategy           string         `json:"strategy"`
	Weights            map[string]int `json:"weights"` // client_id -> agirlik
	HealthEnabled      bool           `json:"health_enabled"`
	HealthPath         string         `json:"health_path"`
	IntervalSec        int            `json:"interval_sec"`
	TimeoutSec         int            `json:"timeout_sec"`
	UnhealthyThreshold int            `json:"unhealthy_threshold"`
	HealthyThreshold   int            `json:"healthy_threshold"`
}

// DefaultTunnelLB, kaydi olmayan tunelin (eski) davranisi.
func DefaultTunnelLB(tunnelID string) TunnelLB {
	return TunnelLB{
		TunnelID: tunnelID, Strategy: LBRoundRobin, Weights: map[string]int{},
		HealthPath: "/", IntervalSec: 10, TimeoutSec: 3, UnhealthyThreshold: 3, HealthyThreshold: 2,
	}
}

// DeviceInfo, el sikismasinda gelen cihaz kimligi (FAZ 3 / F14).
// Bos alanlar mevcut kaydi EZMEZ.
type DeviceInfo struct {
	Hostname     string
	OS           string
	Arch         string
	IPs          []string
	AgentVersion string
	Metrics      *protocol.Metrics
}

// TeamMember, organizasyona/kiraciya ait ekip uyesi.
type TeamMember struct {
	ID          string    `json:"id"`
	UserID      string    `json:"user_id"`
	Email       string    `json:"email"`
	Name        string    `json:"name"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
	TokensCount int       `json:"tokens_count"`
	// Status: "active" (kabul edilmis uyelik) veya "pending" (bekleyen davet).
	// Bekleyen davetlerde UserID bostur; davetli e-postadaki linkten kabul
	// edince uyelige donusur.
	Status string `json:"status"`
	// EmailSent, yalnizca davet yanitinda doldurulur: davet e-postasi teslim
	// edildi mi (relay yoksa/hata varsa false; davet yine de olusur).
	EmailSent *bool `json:"email_sent,omitempty"`
}

// TeamInvitation, bir organizasyona bekleyen/islenmis ekip daveti. Davetli,
// e-postadaki linkle (/invite?id=...) kendi hesabiyla girip kabul eder.
type TeamInvitation struct {
	ID               string    `json:"id"`
	OrganizationID   string    `json:"organization_id"`
	OrganizationName string    `json:"organization_name"`
	Email            string    `json:"email"`
	Role             string    `json:"role"`
	Status           string    `json:"status"` // pending | accepted | rejected | canceled
	InviterName      string    `json:"inviter_name,omitempty"`
	ExpiresAt        time.Time `json:"expires_at"`
}

// MailMessage, webmail icin bir gelen/giden e-posta kaydi.
type MailMessage struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id"`
	Direction  string    `json:"direction"` // "inbound" | "outbound"
	From       string    `json:"from"`
	To         string    `json:"to"`
	Subject    string    `json:"subject"`
	TextBody   string    `json:"text_body"`
	HTMLBody   string    `json:"html_body"`
	MessageID  string    `json:"message_id"`
	InReplyTo  string    `json:"in_reply_to"`
	Seen       bool      `json:"seen"`
	ReceivedAt time.Time `json:"received_at"`
	Raw        string    `json:"-"`
	// RawBytes, ham RFC822 mesajin birebir baytlaridir (migration 0063, bytea).
	// NUL ve gecersiz UTF-8 korunur. Doluysa Raw'a (TEXT) tercih edilir.
	RawBytes []byte `json:"-"`

	// IMAP erisimi (migration 0059). Panel JSON'una cikmaz (Folder haric).
	Folder   string `json:"folder,omitempty"` // inbox | sent | trash | drafts ("" = yone gore varsayilan)
	Mailbox  string `json:"-"`                // kutu adresi (kucuk harf); "" ise yone gore turetilir
	UID      uint32 `json:"-"`                // klasor ici kalici UID (Insert sonrasi dolar)
	Flagged  bool   `json:"-"`
	Answered bool   `json:"-"`
	Deleted  bool   `json:"-"` // IMAP Deleted bayragi (EXPUNGE bekliyor)
}

// RawData, mesajin ham baytlarini doner: once RawBytes, yoksa eski TEXT Raw.
// Ikisi de bossa nil (cagiran yeniden olusturur).
func (m MailMessage) RawData() []byte {
	if len(m.RawBytes) > 0 {
		return m.RawBytes
	}
	if m.Raw != "" {
		return []byte(m.Raw)
	}
	return nil
}

// IMAP klasorleri (mail_messages.folder).
const (
	MailFolderInbox  = "inbox"
	MailFolderSent   = "sent"
	MailFolderTrash  = "trash"
	MailFolderDrafts = "drafts"
)

// MailFolderState, bir klasorun UIDVALIDITY ve bir sonraki UID degeridir.
type MailFolderState struct {
	UIDValidity uint32
	UIDNext     uint32
}

// MailIndexEntry, IMAP oturumunun bir klasordeki mesaj dizini satiridir
// (govde yok). Size, saklanan ham mesajin bayt uzunlugudur (0 = ham yok).
type MailIndexEntry struct {
	ID         string
	UID        uint32
	Seen       bool
	Flagged    bool
	Answered   bool
	Deleted    bool
	Size       int64
	ReceivedAt time.Time
	MessageID  string
}

// MailFlagUpdate, nil olmayan alanlari gunceller.
type MailFlagUpdate struct {
	Seen     *bool
	Flagged  *bool
	Answered *bool
	Deleted  *bool
}

// MailAppPassword, mail istemcileri icin uygulama parolasi kaydidir.
// PasswordHash asla JSON'a cikmaz.
type MailAppPassword struct {
	ID           string     `json:"id"`
	TenantID     string     `json:"tenant_id"`
	Mailbox      string     `json:"mailbox"`
	Label        string     `json:"label"`
	PasswordHash string     `json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	LastUsedAt   *time.Time `json:"last_used_at"`
	LastUsedIP   string     `json:"last_used_ip"`
	RevokedAt    *time.Time `json:"revoked_at"`
}

// MailAttachment, bir webmail mesajina bagli ek dosya. Content yalnizca tekil
// getirmede (indirme) doldurulur; listeleme metadata doner.
type MailAttachment struct {
	ID          string    `json:"id"`
	MessageID   string    `json:"message_id"`
	TenantID    string    `json:"-"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	Content     []byte    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
}

// APIToken, programatik REST API erisimi icin uretilmis token kaydi.
type APIToken struct {
	ID          string     `json:"id"`
	TenantID    string     `json:"tenant_id"`
	UserID      *string    `json:"user_id,omitempty"`
	Name        string     `json:"name"`
	TokenID     string     `json:"token_id"`
	TokenHash   string     `json:"-"`
	TokenPrefix string     `json:"token_prefix"`
	Scopes      []string   `json:"scopes"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// IPAllowlistRule, ingress trafigi icin tanimlanmis IP / CIDR izin kurali.
type IPAllowlistRule struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	TunnelID    *string   `json:"tunnel_id,omitempty"`
	CIDR        string    `json:"cidr"`
	Description string    `json:"description"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Tunnel, client -> yerel hedef eslestirmesi.
//
// Hostname burada TUTULMAZ: bir tunel birden cok adla yayinlanabilir, o yuzden
// adlar ayri bir tabloda (bkz. Hostname). Iki yerde tutmak, birinin sessizce
// eskimesi demek olurdu.
type Tunnel struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"-"` // kaydin sahibi kiraci; disari verilmez
	ProjectID string    `json:"project_id,omitempty"`
	ClientID  string    `json:"client_id"`
	Target    string    `json:"target"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`

	// Protokol / maruziyet (FAZ 3 / D2). Proto: http|tcp|udp. Exposure: auto|port|sni.
	// PublicPort: Mod A (rezerve-port) icin atanan port; 0 ise atanmamis.
	Proto      string `json:"proto"`
	Exposure   string `json:"exposure"`
	PublicPort int    `json:"public_port,omitempty"`
	// PublicIP: tahsisin havuz yuvasi anahtari ("" = birincil IP). PublicHost,
	// API'nin doldurdugu genel host adi (tunel adresi = PublicHost:PublicPort).
	PublicIP   string `json:"-"`
	PublicHost string `json:"public_host,omitempty"`

	// Frozen (FAZ 4): platform admin tarafindan askiya alindiysa true. Dondurulmus
	// tunel ingress'te "askiya alindi" sayfasi doner.
	Frozen bool `json:"frozen,omitempty"`

	// Gecici tunel (FAZ 2 / F07). ExpiresAt dolunca arka plan supurucusu satiri
	// kaldirir. nil = suresiz (kalici tunel).
	Ephemeral bool       `json:"ephemeral,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// ExpiredAt: suresi dolup trafige kapandigi an (saklama penceresi basladi).
	// DeleteAt = ExpiredAt + EphemeralRetain: supurucunun silecegi an (okuma
	// aninda hesaplanir, DB'de tutulmaz).
	ExpiredAt *time.Time `json:"expired_at,omitempty"`
	DeleteAt  *time.Time `json:"delete_at,omitempty"`

	// PrivateName (FAZ 3 / F17), ozel kaynagin adi (or. "db.internal").
	// Yalnizca Exposure == ExposurePrivate iken dolu.
	PrivateName string `json:"private_name,omitempty"`

	// Hostnames, tunelin yayinlandigi adlar. DB'de tunel satirinda TUTULMAZ;
	// yonetim uclarinda cevabi zenginlestirmek icin doldurulur.
	Hostnames []Hostname `json:"hostnames,omitempty"`
}

// Tunel protokol / maruziyet sabitleri (FAZ 3 / D2).
const (
	ProtoHTTP = "http"
	ProtoTCP  = "tcp"
	ProtoUDP  = "udp"

	ExposureAuto = "auto" // http: yalnizca bu
	ExposurePort = "port" // Mod A: rezerve TCP/UDP portu
	ExposureSNI  = "sni"  // Mod B: 443 SNI + zorven forward
	// ExposurePrivate (FAZ 3 / F17): internete HIC acilmaz. Hostname ve public
	// port atanmaz; yalnizca "zorven connect" ile, yetkili kullaniciya.
	ExposurePrivate = "private"
)

// Hostname, bir tunelin yayinlandigi ad.
//
// Isim uzayi GLOBALDIR: ayni fqdn iki kiraciya verilemez, cunku DNS global bir
// isim uzayidir.
type Hostname struct {
	ID string `json:"id"`
	// TenantID, kaydin sahibi kiraci; disari verilmez.
	TenantID    string    `json:"-"`
	ProjectID   string    `json:"project_id,omitempty"`
	TunnelID    string    `json:"tunnel_id"`
	FQDN        string    `json:"fqdn"`
	Type        string    `json:"type"`
	Verified    bool      `json:"verified"`
	VerifyToken string    `json:"verify_token,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	// PrimaryFQDN / AlsoFQDN: yalniz API gosterimi icin doldurulur (depoda SAKLANMAZ). Kiraci icerik alani
	// (ZORVEN_TUNNEL_DOMAIN) aciksa PrimaryFQDN kullaniciya gosterilecek birincil adres, AlsoFQDN ayni rotanin
	// platform alanindaki (saklanan) adresidir; kapaliyken ikisi de bos (eski yanit bicimi). "fqdn" her zaman
	// saklanan adidir ve kararlidir.
	PrimaryFQDN string `json:"primary_fqdn,omitempty"`
	AlsoFQDN    string `json:"also_fqdn,omitempty"`
}

// Hostname tipleri.
//
// global ve scoped, platform domaini altinda TEK ETIKETTIR. Noktali bir bicim
// (<tunel>.<kiraci>.<platform>) kiraci basina ayri wildcard sertifika
// gerektirir ve Let's Encrypt'in kayitli-domain basina haftalik sinirina
// takilir; "--" ayraci bunu tek bir *.<platform> sertifikasiyla cozer.
const (
	HostTypeGlobal = "global" // <ad>.<platform>              — kullanicinin sectigi kisa ad
	HostTypeScoped = "scoped" // <tunel>--<kiraci>.<platform> — her zaman musait
	HostTypeLegacy = "legacy" // goc oncesi serbest ad (or. api.localhost)
	HostTypeCustom = "custom" // musterinin kendi domaini (or. api.musteri.com)
)

// EphemeralRetain, suresi dolan gecici tunelin silinmeden once saklanma suresi.
// main.go ZORVEN_EPHEMERAL_RETAIN ile degistirebilir (varsayilan 24 saat).
var EphemeralRetain = 24 * time.Hour

// HostRoute, ingress'in bir istegi yonlendirmek icin ihtiyac duydugu her sey.
//
// hostnames + tunnels birlesimidir ve TEK sorguda gelir; sicak yol ikinci bir
// gidis-donus yapmasin diye.
type HostRoute struct {
	FQDN string
	// HostCreatedAt: adin (hostnames satirinin) olusturulma ani. Platform alanindaki kiraci adlarini emekliye
	// ayirma politikasi (tenanthost.LegacyAction) bununla "eski ad muaf" kararini verir. Sifir = bilinmiyor.
	HostCreatedAt time.Time
	TenantID      string
	TunnelID      string
	ClientID      string
	Target        string
	Enabled       bool

	// Proto / Exposure (FAZ 3 / D2). SNI-modu ham tunellerini demux ederken
	// ingress bunlara bakar. http tunellerinde Proto=http, Exposure=auto.
	Proto    string
	Exposure string

	// Plan, kiracinin abonelik plani (free|hobby|pro|team|enterprise). FAZ 4:
	// ucretsiz katman platform-domain tunellerinde uyari ara-sayfasi gosterilir.
	// Bos ise 'free' varsayilir.
	Plan string

	// Frozen (FAZ 4): tunel platform admin tarafindan askiya alindi mi.
	Frozen bool

	// Expired: gecici tunelin suresi doldu (saklama penceresinde, trafige kapali).
	Expired bool

	// ExpiresAt: gecici tunelin bitis ani (kalici tunelde nil). Supurucu dakikada
	// bir calisip Expired'i isaretler; o arada tunel ~30-60 sn daha trafik
	// aliyordu (A4 #13). Ingress bu alana bakip suresi gecmisse hemen 410 doner.
	ExpiresAt *time.Time

	// PathPrefix (FAZ 6.5): yol-tabanli yonlendirme kurali ise dolu. Bos ise bu
	// hostname'in VARSAYILAN (birincil) route'udur. Router, ayni fqdn icin en uzun
	// eslesen on-eki secer; hicbiri eslesmezse varsayilana duser.
	PathPrefix string

	// ReplicaClientIDs (FAZ 5 / HA): tunelin BIRINCIL ClientID'sine EK olarak
	// ayni yuku paylasan istemciler. Ingress, {ClientID}+ReplicaClientIDs kumesi
	// icinde cevrimici olanlar arasinda round-robin dagitir ve dusen uyeyi atlar.
	// Bos ise tunel yalnizca birincil ClientID ile calisir (geriye uyumlu).
	ReplicaClientIDs []string

	// Erişim denetimi (tunnel_access_policies) — router snapshot'ına gömülür ki
	// ingress hot-path'i per-istek DB sorgusu yapmasin. AccessEnabled=false ise
	// tunel herkese aciktir (varsayilan). Bkz. FAZ 1a.
	AccessMode    string // none | basic | oauth
	AccessConfig  []byte // moda gore JSONB config
	AccessEnabled bool

	// Door, nil degilse bu route bir ham TCP/UDP tunelinin "web ile kapi acma"
	// hostname'idir: istekler tunele proxylenmez, giris + grant akisina gider.
	Door *DoorRoute

	// Trafik politikası (tunnel_traffic_policies) — router snapshot'ına gömülür
	// (FAZ 6). TrafficEnabled=false ise hiçbir kural uygulanmaz (varsayılan).
	// Ingress bu ham JSON'ı Reload'da BİR KEZ parse eder (per-istek parse yok).
	TrafficConfig  []byte // JSONB config (request/response headers, redirects)
	TrafficEnabled bool

	// MCP modu (tunnel_mcp, MCP M3): MCPEnabled ise tunel bir MCP sunucusu olarak
	// yayinlanir. MCPConfig ham JSON ayaridir (ingress Reload'da BIR KEZ parse
	// eder); MCPKeys apikey kimlik dogrulamasi icin anahtar ozetleri JSON dizisidir
	// ([{"id","label","hash","exp"}]). Ham anahtar hicbir yerde tutulmaz.
	MCPConfig  []byte
	MCPEnabled bool
	MCPKeys    []byte

	// mTLS (tunnel_mtls, FAZ 6.6): MTLSEnabled ise bu hostname'e TLS el sıkışmasında
	// istemci sertifikası zorunlu tutulur; MTLSCAPem imzalayan CA'dır (PEM).
	MTLSEnabled bool
	MTLSCAPem   string

	// SecurityConfig (tunnel_security, ZTNA Z3): tunel seviyesinde WAF + Geo ayari
	// (ham JSON; ingress Reload'da BIR KEZ derler). Bos = hicbir sey acik degil.
	SecurityConfig []byte
}

// Kapi (web door) sabitleri.
const (
	DoorDuration1h  = 3600
	DoorDuration12h = 43200
	DoorDuration24h = 86400
	DoorDuration7d  = 604800
)

// DoorDurations, izin verilen kapi sureleri (saniye).
var DoorDurations = []int{DoorDuration1h, DoorDuration12h, DoorDuration24h, DoorDuration7d}

// ValidDoorDuration, sure izin verilen degerlerden biri mi.
func ValidDoorDuration(sec int) bool {
	for _, d := range DoorDurations {
		if d == sec {
			return true
		}
	}
	return false
}

// TunnelDoor, bir ham tunelin web-door ayari.
type TunnelDoor struct {
	TunnelID    string    `json:"tunnel_id"`
	TenantID    string    `json:"-"`
	Enabled     bool      `json:"enabled"`
	DurationSec int       `json:"duration_sec"`
	Host        string    `json:"host"`
	UpdatedAt   time.Time `json:"updated_at"`
	// PlanClosed, kapi plan Pro altina dustugu icin otomatik kapatildiysa true
	// (sahip yeniden acinca false olur).
	PlanClosed bool `json:"plan_closed"`
}

// DoorRoute, kapi hostname'inin ingress icin ek bilgisi (HostRoute.Door).
type DoorRoute struct {
	DurationSec int
	PublicPort  int    // port-modu icin rezerve port; SNI'de 0
	PublicIP    string // havuz yuvasi anahtari ("" = birincil IP)
	TunnelHost  string // tunelin kendi (SNI) hostname'i; bos olabilir
	Proto       string // tcp | udp
	Exposure    string // port | sni
	// Disabled, kapi kapali ama plan nedeniyle kapatilmis (plan_closed): host hala
	// cozulur ki ziyaretci "planda yok" sayfasini gorsun. Giris/grant YOKTUR.
	Disabled bool
}

// DoorGrant, bir IP'ye verilmis sureli kapi izni.
type DoorGrant struct {
	ID        string     `json:"id"`
	TenantID  string     `json:"-"`
	TunnelID  string     `json:"tunnel_id"`
	IP        string     `json:"ip"`
	Identity  string     `json:"identity,omitempty"`
	Method    string     `json:"method"` // basic | oauth
	ExpiresAt time.Time  `json:"expires_at"`
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	// ExtraIPs, ayni grant'e baglanan diger IP ailesindeki (IPv4/IPv6) ek adresler.
	ExtraIPs []string `json:"extra_ips,omitempty"`
}

// TunnelAccessPolicy, bir tunelin erişim denetimi politikası (FAZ 1a).
type TunnelAccessPolicy struct {
	TunnelID string          `json:"tunnel_id"`
	Mode     string          `json:"mode"` // none | basic | oauth
	Config   json.RawMessage `json:"config"`
	Enabled  bool            `json:"enabled"`
}

// TunnelTrafficPolicy, bir tunelin trafik politikası (FAZ 6).
type TunnelTrafficPolicy struct {
	TunnelID string          `json:"tunnel_id"`
	Config   json.RawMessage `json:"config"`
	Enabled  bool            `json:"enabled"`
}

// TunnelMCP, bir tunelin MCP modu ayari (MCP M3).
type TunnelMCP struct {
	TunnelID string          `json:"tunnel_id"`
	Config   json.RawMessage `json:"config"`
	Enabled  bool            `json:"enabled"`
}

// MCPKey, bir MCP tunelinin API anahtari kaydi (ham anahtar yok).
type MCPKey struct {
	ID        string     `json:"id"`
	TunnelID  string     `json:"tunnel_id"`
	TenantID  string     `json:"-"`
	Label     string     `json:"label"`
	Prefix    string     `json:"prefix"`
	KeyHash   string     `json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// MCPCall, tek bir MCP JSON-RPC cagrisinin log satiri (govde icerigi YOK).
type MCPCall struct {
	ID         int64     `json:"id,omitempty"`
	TenantID   string    `json:"-"`
	TunnelID   string    `json:"tunnel_id"`
	TS         time.Time `json:"ts"`
	Session    string    `json:"session,omitempty"`
	Client     string    `json:"client,omitempty"`
	Principal  string    `json:"principal,omitempty"`
	Method     string    `json:"method"`
	Tool       string    `json:"tool,omitempty"`
	Status     string    `json:"status"` // ok | error | denied | rate_limited
	ErrorCode  int       `json:"error_code,omitempty"`
	DurationMS int       `json:"duration_ms"`
	BytesIn    int64     `json:"bytes_in"`
	BytesOut   int64     `json:"bytes_out"`
}

// MCPToolStat, arac basina toplu istatistik.
type MCPToolStat struct {
	Tool   string  `json:"tool"`
	Calls  int64   `json:"calls"`
	Errors int64   `json:"errors"`
	Denied int64   `json:"denied"`
	AvgMS  float64 `json:"avg_ms"`
	MaxMS  int64   `json:"max_ms"`
	P95MS  int64   `json:"p95_ms"`
}

// MCPCallFilter, cagri listesi filtresi.
type MCPCallFilter struct {
	Tool   string
	Status string
	Limit  int
	Offset int
	Since  time.Time
}

// TunnelMTLS, bir tunelin mTLS (istemci sertifikasi) yapilandirmasi (FAZ 6.6).
type TunnelMTLS struct {
	TunnelID string `json:"tunnel_id"`
	Enabled  bool   `json:"enabled"`
	CAPem    string `json:"ca_pem"`
}

// TunnelSecurity, bir tunelin WAF + Geo ayari (ZTNA Z3). Config ham JSON'dur
// (tunsec.Config); dogrulama API katmanindadir.
type TunnelSecurity struct {
	TunnelID  string          `json:"tunnel_id"`
	TenantID  string          `json:"-"`
	Config    json.RawMessage `json:"config"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// PathRoute, bir hostname'in yol-tabanli yonlendirme kurali (FAZ 6.5).
type PathRoute struct {
	ID         string    `json:"id"`
	FQDN       string    `json:"fqdn"`
	PathPrefix string    `json:"path_prefix"`
	TunnelID   string    `json:"tunnel_id"`
	CreatedAt  time.Time `json:"created_at"`
}

// TunnelAlert, bir tunelin metrik uyarı yapılandırması + durumu (FAZ 6.4).
type TunnelAlert struct {
	TunnelID       string     `json:"tunnel_id"`
	TenantID       string     `json:"tenant_id,omitempty"` // yalnizca degerlendirici listesinde dolu
	Enabled        bool       `json:"enabled"`
	ErrorRatePct   int        `json:"error_rate_pct"`
	WindowMin      int        `json:"window_min"`
	MinRequests    int        `json:"min_requests"`
	NotifyEmail    string     `json:"notify_email"`
	NotifyLang     string     `json:"-"`     // e-posta dili tr|en|ja|zh (uyariyi kuranin dili); bos = tr; API'de yok
	State          string     `json:"state"` // ok | firing
	LastChangedAt  *time.Time `json:"last_changed_at,omitempty"`
	LastNotifiedAt *time.Time `json:"last_notified_at,omitempty"`
}

// TunnelPatch, PATCH /tunnels/{id} icin kismi guncelleme.
// nil alan "degistirme" anlamina gelir.
type TunnelPatch struct {
	Target   *string
	Enabled  *bool
	ClientID *string // tuneli baska bir istemciye tasi
	Proto    *string
	Exposure *string
	// PublicPort: nil = degistirme; *0 = portu birak (NULL yap); *N = ata.
	PublicPort *int
}

// AbuseReport, bir hostname icin ziyaretci kotuye-kullanim bildirimi (FAZ 4).
type AbuseReport struct {
	ID         string `json:"id"`
	FQDN       string `json:"fqdn"`
	Reason     string `json:"reason"`
	ReporterIP string `json:"reporter_ip,omitempty"`
	// Bildirenin kimligi (spam onlemi): kategori, tarayici, kalici bildiren
	// kimligi (tunel host'una yazilan cerez), TLS parmak izi, tarayici dili.
	Category     string    `json:"category,omitempty"`
	ReporterUA   string    `json:"reporter_ua,omitempty"`
	ReporterID   string    `json:"reporter_id,omitempty"`
	ReporterTLS  string    `json:"reporter_tls,omitempty"`
	ReporterLang string    `json:"reporter_lang,omitempty"`
	Handled      bool      `json:"handled"`
	CreatedAt    time.Time `json:"created_at"`
}

// TenantWithCounts, kiraci ve ona ait kaynak sayilarini tutar (admin paneli icin).
type TenantWithCounts struct {
	Tenant
	ClientsCount   int    `json:"clients_count"`
	TunnelsCount   int    `json:"tunnels_count"`
	HostnamesCount int    `json:"hostnames_count"`
	Plan           string `json:"plan"`
}

// ClientWithTenant, istemci bilgisi ile birlikte kiraci slug'ini tutar.
type ClientWithTenant struct {
	Client
	TenantSlug string `json:"tenant_slug"`
}

// HostnameWithTenant, domain bilgisi ile birlikte kiraci ve hedef tunel bilgisini tutar.
type HostnameWithTenant struct {
	Hostname
	TenantSlug string `json:"tenant_slug"`
	Target     string `json:"target,omitempty"`
	// Tunelin turu ve genel adresi (AdminListAllHostnamesPage doldurur). Adi olmayan tuneller de
	// listelenir: o satirlarda FQDN bos, ID tunel kimligi, Type "tunnel" olur.
	Proto      string `json:"proto,omitempty"`
	Exposure   string `json:"exposure,omitempty"`
	PublicIP   string `json:"-"`
	PublicPort int    `json:"public_port,omitempty"`
	PublicHost string `json:"public_host,omitempty"`
}

// AdminGlobalStats, platform genelindeki kaynak ve saglik istatistikleri.
type AdminGlobalStats struct {
	TenantsCount       int `json:"tenants_count"`
	ClientsCount       int `json:"clients_count"`
	OnlineClientsCount int `json:"online_clients_count"`
	TunnelsCount       int `json:"tunnels_count"`
	ActiveTunnelsCount int `json:"active_tunnels_count"`
	HostnamesCount     int `json:"hostnames_count"`
	CustomDomainsCount int `json:"custom_domains_count"`
}

type Store interface {
	// --- Sayfali listeler (sayfalama sozlesmesi; sayfa + toplam doner) ---
	ListTunnelsPage(ctx context.Context, tenantID, projectID string, pg Page) ([]Tunnel, int, error)
	ListHostnamesPage(ctx context.Context, tenantID, projectID string, pg Page) ([]Hostname, int, error)
	ListProjectsPage(ctx context.Context, tenantID string, pg Page) ([]Project, int, error)
	ListSecretsPage(ctx context.Context, tenantID, projectID string, pg Page) ([]Secret, int, error)
	ListPoliciesPage(ctx context.Context, tenantID, projectID string, pg Page) ([]Policy, int, error)
	ListAPITokensPage(ctx context.Context, tenantID string, pg Page) ([]APIToken, int, error)
	ListIPRulesPage(ctx context.Context, tenantID string, tunnelID *string, pg Page) ([]IPAllowlistRule, int, error)
	ListTeamMembersPage(ctx context.Context, tenantID string, pg Page) ([]TeamMember, int, error)
	AdminListTenantsWithCountsPage(ctx context.Context, pg Page) ([]TenantWithCounts, int, error)
	AdminListAllClientsPage(ctx context.Context, pg Page) ([]ClientWithTenant, int, error)
	AdminListAllHostnamesPage(ctx context.Context, proto string, pg Page) ([]HostnameWithTenant, int, error)
	ListAbuseReportsPage(ctx context.Context, pg Page) ([]AbuseReport, int, error)
	ListMailMessagesPage(ctx context.Context, tenantID, folder string, pg Page) ([]MailMessage, int, error)
	ListDoorGrantsPage(ctx context.Context, tenantID, tunnelID string, activeOnly bool, pg Page) ([]DoorGrant, int, error)

	// --- Tenants ---
	CreateTenant(ctx context.Context, slug string) (Tenant, error)
	GetTenant(ctx context.Context, id string) (Tenant, error)
	ListTenants(ctx context.Context) ([]Tenant, error)

	// --- Projects (FAZ 0 / F00) ---
	ListProjects(ctx context.Context, tenantID string) ([]Project, error)
	CreateProject(ctx context.Context, tenantID, name, slug string) (Project, error)
	GetProjectBySlug(ctx context.Context, tenantID, slug string) (Project, error)
	GetProjectByID(ctx context.Context, tenantID, id string) (Project, error)
	GetDefaultProject(ctx context.Context, tenantID string) (Project, error)
	DeleteProject(ctx context.Context, tenantID, id string) error
	CountProjects(ctx context.Context, tenantID string) (int, error)
	RenameProject(ctx context.Context, tenantID, id, name string) (Project, error)

	// Organizasyon silme. DeleteOrganization kiraciyi ve TUM verisini tek
	// islemde siler; baglantisi kesilecek istemci kimliklerini doner.
	CountOtherOrganizations(ctx context.Context, userID, exceptOrgID string) (int, error)
	DeleteOrganization(ctx context.Context, tenantID string) ([]string, error)

	// Hesap silme (kisisel veri). PlanAccountDeletion salt okunurdur: tek uyeli
	// organizasyonlar (silinecek), baska uyeli olanlar (uyelik kalkacak) ve silmeyi
	// engelleyenler. PurgeAccount plani tek islemde uygular (engel varsa
	// *AccountBlockedError); kullanici satirini Better Auth siler.
	PlanAccountDeletion(ctx context.Context, userID string) (AccountDeletionPlan, error)
	PurgeAccount(ctx context.Context, userID string) (AccountPurgeResult, error)

	// --- Secrets (FAZ 1 / F06) ---
	CreateSecret(ctx context.Context, tenantID, projectID, name, plaintext string) (Secret, error)
	ListSecrets(ctx context.Context, tenantID, projectID string) ([]Secret, error)
	DeleteSecret(ctx context.Context, tenantID, id string) error
	ResolveSecret(ctx context.Context, tenantID, projectID, name string) (string, error)

	// --- Policies (FAZ 1 / F04) ---
	ListPolicies(ctx context.Context, tenantID, projectID string) ([]Policy, error)
	GetPolicy(ctx context.Context, tenantID, id string) (Policy, error)
	CreatePolicy(ctx context.Context, tenantID, projectID, name string, config json.RawMessage, priority int) (Policy, error)
	UpdatePolicy(ctx context.Context, tenantID, id, name string, config json.RawMessage, enabled bool, priority int) (Policy, error)
	DeletePolicy(ctx context.Context, tenantID, id string) error
	BindPolicy(ctx context.Context, tenantID, policyID string, b PolicyBinding) error
	UnbindPolicy(ctx context.Context, tenantID, policyID string, b PolicyBinding) error
	// ListPolicyRoutes, TUM kiracilarin etkin policy'lerini host cozumuyle doner
	// (ingress router snapshot'i icin; ListHostRoutes ile ayni desen).
	ListPolicyRoutes(ctx context.Context) ([]PolicyRoute, error)

	// --- Clients (KIRACI KAPSAMLI) ---
	//
	// Baska kiracinin kaydina erisim ErrNotFound doner — "yetkisiz" degil:
	// kaydin VARLIGINI bile sizdirmamak icin.
	CreateClient(ctx context.Context, tenantID, name, tokenID, tokenHash string) (Client, error)
	CreateClientWithProject(ctx context.Context, tenantID, name, tokenID, tokenHash, projectID string) (Client, error)
	GetClient(ctx context.Context, tenantID, id string) (Client, error)
	ListClients(ctx context.Context, tenantID string) ([]Client, error)
	ListClientsByProject(ctx context.Context, tenantID, projectID string) ([]Client, error)
	DeleteClient(ctx context.Context, tenantID, id string) error
	RotateClientToken(ctx context.Context, tenantID, id, tokenID, tokenHash string) error

	// GetClientByTokenID, KIRACIDAN BAGIMSIZDIR ve oyle KALMALIDIR: istemci
	// kimligi token'in kendisidir, baglanti kuran taraf hangi kiraciya ait
	// oldugunu bilmez. Donen Client.TenantID kiraciyi belirler.
	//
	// tokenID indeksli oldugu icin O(1). Cagiran gizli kismi TokenHash ile
	// dogrular — boylece argon2 baglanti basina bir kez calisir.
	GetClientByTokenID(ctx context.Context, tokenID string) (Client, error)

	// --- Tunnels (KIRACI KAPSAMLI) ---
	//
	// hostname ALMAZ: adlar ayri tabloda tutulur, cagiran tunel olustuktan
	// sonra AddHostname ile bir veya daha fazla ad baglar.
	CreateTunnel(ctx context.Context, tenantID, clientID, target string) (Tunnel, error)
	CreateTunnelWithProject(ctx context.Context, tenantID, clientID, target, projectID string) (Tunnel, error)
	GetTunnel(ctx context.Context, tenantID, id string) (Tunnel, error)
	ListTunnels(ctx context.Context, tenantID string) ([]Tunnel, error)
	ListTunnelsByProject(ctx context.Context, tenantID, projectID string) ([]Tunnel, error)
	UpdateTunnel(ctx context.Context, tenantID, id string, patch TunnelPatch) (Tunnel, error)
	DeleteTunnel(ctx context.Context, tenantID, id string) error

	// Gecici tuneller (FAZ 2 / F07). CreateEphemeralTunnel TTL'li tunel acar;
	// DeleteExpiredTunnels suresi dolmuslari temizler ve silinen tunellerin
	// satirlarini doner (cagiran kiraci olayini ve istemci config_update'ini
	// bu kayitlardan yayar; bos liste = silinecek bir sey yoktu).
	CreateEphemeralTunnel(ctx context.Context, tenantID, clientID, target, projectID string, expiresAt time.Time) (Tunnel, error)
	DeleteExpiredTunnels(ctx context.Context) ([]Tunnel, error)
	// ExpireEphemeralTunnels, suresi dolan (henuz isaretlenmemis) gecici
	// tuneli trafige kapatir (enabled=false, expired_at=now) ve satirlarini
	// doner. Silme DeleteExpiredTunnels'te saklama suresi sonra olur.
	ExpireEphemeralTunnels(ctx context.Context) ([]Tunnel, error)

	// Ozel ag (FAZ 3 / F17). MakeTunnelPrivate tuneli TCP + private yapar ve
	// adini atar; GetPrivateTunnel adla (kiraci icinde, buyuk/kucuk duyarsiz) bulur.
	MakeTunnelPrivate(ctx context.Context, tenantID, id, name string) error
	GetPrivateTunnel(ctx context.Context, tenantID, name string) (Tunnel, error)
	// ListPrivateSubnets (F20): kiracinin ETKIN alt ag kaynaklari
	// (hedefi "subnet:<CIDR>" olan ozel tuneller).
	ListPrivateSubnets(ctx context.Context, tenantID string) ([]Tunnel, error)

	// Yuk dengeleme (FAZ 4 / F21). GetTunnelLB kayit yoksa varsayilani doner.
	// ListTunnelLBs TUM kiracilari kapsar; router yenilemesinde bir kez okunur.
	GetTunnelLB(ctx context.Context, tenantID, tunnelID string) (TunnelLB, error)
	SetTunnelLB(ctx context.Context, tenantID string, lb TunnelLB) error
	ListTunnelLBs(ctx context.Context) ([]TunnelLB, error)

	// UDP ileri (FAZ 4 / F24). GetTunnelUDP kayit yoksa varsayilani doner;
	// ListTunnelUDPs TUM kiracilari kapsar (rawproxy yenilemesinde bir kez).
	GetTunnelUDP(ctx context.Context, tenantID, tunnelID string) (TunnelUDP, error)
	SetTunnelUDP(ctx context.Context, tenantID string, u TunnelUDP) error
	ListTunnelUDPs(ctx context.Context) ([]TunnelUDP, error)
	// InsertUDPStats dakikalik ozetleri yazar (ayni dakika gelirse toplanir).
	InsertUDPStats(ctx context.Context, stats []UDPStatMinute) error
	ListUDPStats(ctx context.Context, tenantID, tunnelID string, since time.Time) ([]UDPStatMinute, error)
	PruneUDPStats(ctx context.Context, before time.Time) (int64, error)
	// Ham TCP dakikalik ozetleri (0078).
	InsertTCPStats(ctx context.Context, stats []TCPStatMinute) error
	ListTCPStats(ctx context.Context, tenantID, tunnelID string, since time.Time) ([]TCPStatMinute, error)
	PruneTCPStats(ctx context.Context, before time.Time) (int64, error)

	// Cihaz bilgisi (FAZ 3 / F14). UpdateDeviceInfo el sikismasinda,
	// TouchDeviceSeen baglanti kopusunda cagrilir.
	UpdateDeviceInfo(ctx context.Context, clientID string, d DeviceInfo) error
	TouchDeviceSeen(ctx context.Context, clientID string) error

	// Uzaktan ajan yapilandirmasi (FAZ 3 / F15). Kayit yoksa (nil, nil) doner:
	// "ayar yok" bir hata degildir.
	// GetDeviceConfigByClient KIRACIDAN BAGIMSIZDIR — el sikismasinda kullanilir,
	// orada istemcinin kimligi zaten token'la dogrulanmistir.
	GetDeviceConfig(ctx context.Context, tenantID, clientID string) (*protocol.AgentSettings, error)
	GetDeviceConfigByClient(ctx context.Context, clientID string) (*protocol.AgentSettings, error)
	SetDeviceConfig(ctx context.Context, tenantID, clientID string, cfg protocol.AgentSettings) error

	// GetMemberRole, kullanicinin kiracidaki gercek rolu; uyelik yoksa "".
	GetMemberRole(ctx context.Context, tenantID, userID string) (string, error)
	// GetLegacyMemberRole, GitHub (eski tip) kullanicinin tenant_members'taki gercek
	// rolu; kullanici silinmis veya uye degilse "".
	GetLegacyMemberRole(ctx context.Context, tenantID, userID string) (string, error)
	// GetSessionEpoch, imzali oturum cerezi icin sunucu tarafi iptal sayaci (yoksa 0).
	// subject = TenantID + ":" + UserID.
	GetSessionEpoch(ctx context.Context, subject string) (int64, error)
	// BumpSessionEpoch, sayaci artirir: o ozneye ait tum eski cerezler gecersiz olur.
	BumpSessionEpoch(ctx context.Context, subject string) error

	// ListReservedPortTunnels, public_port atanmis TUM tunelleri (kiracidan
	// bagimsiz) doner. Ham TCP/UDP dinleyici yoneticisi ve port tahsisi kullanir.
	ListReservedPortTunnels(ctx context.Context) ([]Tunnel, error)
	// SetTunnelPort, tunelin rezerve portunu ayarlar (port>0) veya birakir (port=0 -> NULL).
	SetTunnelPort(ctx context.Context, tenantID, id string, port int) error
	// SetTunnelAddr, rezerve (IP, port) ciftini yazar (K3). Cift baska tunelde
	// kullaniliyorsa hata doner (unique ihlali).
	SetTunnelAddr(ctx context.Context, tenantID, id, ip string, port int) error
	// ListReleasedPorts, since'den sonra serbest birakilan (karantinadaki) portlari
	// doner; eski satirlari da temizler.
	ListReleasedPorts(ctx context.Context, since time.Time) ([]PortAddr, error)
	// CountReservedPorts, kiracinin rezerve port tutan tunel sayisi.
	CountReservedPorts(ctx context.Context, tenantID string) (int, error)

	// --- Kötüye kullanım (FAZ 4, PLATFORM ADMIN) ---
	//
	// AdminSetTunnelFrozen, bir tuneli (kiracidan bagimsiz) dondurur/cozer.
	AdminSetTunnelFrozen(ctx context.Context, tunnelID string, frozen bool) error
	// AdminFreezeByFQDN, bir hostname'e bagli tuneli dondurur (abuse yanitinda).
	AdminFreezeByFQDN(ctx context.Context, fqdn string, frozen bool) error
	// CreateAbuseReport, bir kotuye-kullanim bildirimi kaydeder.
	CreateAbuseReport(ctx context.Context, fqdn, reason, reporterIP string) (AbuseReport, error)
	// CreateAbuseReportFull, bildireni tanitan alanlarla birlikte kaydeder.
	CreateAbuseReportFull(ctx context.Context, r AbuseReport) (AbuseReport, error)
	// AbuseReportCounts, since'ten bu yana: ayni IP'den, ayni bildiren
	// kimligiyle ve ayni IP'den ayni host icin yapilan bildirim sayilari.
	AbuseReportCounts(ctx context.Context, since time.Time, ip, reporterID, fqdn string) (byIP, byID, sameHost int, err error)
	// ListAbuseReports, en yeni bildirimleri doner (admin paneli).
	ListAbuseReports(ctx context.Context, limit int) ([]AbuseReport, error)

	// ListTunnelsByClient, bir istemcinin tunelleri. Istemci zaten dogrulanmis
	// oldugu icin (token -> client -> tenant) ayrica tenantID istemez.
	ListTunnelsByClient(ctx context.Context, clientID string) ([]Tunnel, error)

	// --- Tünel replikaları (FAZ 5 / HA) ---
	// AddTunnelReplica, bir tunele ek servis-eden istemci ekler (kiraci sahipligi
	// dogrulanir; tunel ve client ayni kiraciya ait olmali). Idempotenttir.
	AddTunnelReplica(ctx context.Context, tenantID, tunnelID, clientID string) error
	// RemoveTunnelReplica, bir replikayi kaldirir.
	RemoveTunnelReplica(ctx context.Context, tenantID, tunnelID, clientID string) error
	// ListTunnelReplicas, bir tunelin replika istemci ID'lerini doner.
	ListTunnelReplicas(ctx context.Context, tenantID, tunnelID string) ([]string, error)
	// ListAllTunnelReplicas, replikasi olan TUM tunellerin (kiracidan bagimsiz)
	// replika istemci ID'lerini tunel kimligine gore doner. Yalniz replikasi olan
	// tunel haritada yer alir. Ham TCP/UDP dinleyicileri (rawproxy) yenilemede
	// tek sorguyla okur.
	ListAllTunnelReplicas(ctx context.Context) (map[string][]string, error)

	// --- Tünel erişim denetimi (FAZ 1a) ---
	// GetTunnelAccessPolicy, tunelin politikasini doner (yoksa mode=none/enabled=false).
	GetTunnelAccessPolicy(ctx context.Context, tenantID, tunnelID string) (TunnelAccessPolicy, error)
	// SetTunnelAccessPolicy, politikayi olusturur/gunceller (upsert). Kiraci sahipligini dogrular.
	SetTunnelAccessPolicy(ctx context.Context, tenantID string, p TunnelAccessPolicy) error

	// --- Trafik politikası (FAZ 6) ---
	// Ping, veritabani baglantisinin canli olup olmadigini kontrol eder (FAZ 6 status page).
	Ping(ctx context.Context) error

	// GetTunnelTrafficPolicy, tunelin trafik politikasini doner (yoksa enabled=false).
	GetTunnelTrafficPolicy(ctx context.Context, tenantID, tunnelID string) (TunnelTrafficPolicy, error)
	// SetTunnelTrafficPolicy, politikayi upsert eder. Kiraci sahipligini dogrular.
	SetTunnelTrafficPolicy(ctx context.Context, tenantID string, p TunnelTrafficPolicy) error

	// --- MCP tunel modu (MCP M3) ---
	// GetTunnelMCP, tunelin MCP ayarini doner (yoksa enabled=false, config={}).
	GetTunnelMCP(ctx context.Context, tenantID, tunnelID string) (TunnelMCP, error)
	// SetTunnelMCP ayari upsert eder. Kiraci sahipligini dogrular (ErrNotFound).
	SetTunnelMCP(ctx context.Context, tenantID string, m TunnelMCP) error
	// CreateTunnelMCPKey anahtar kaydini (yalniz ozet) ekler. Tunel basina en fazla 20.
	CreateTunnelMCPKey(ctx context.Context, tenantID string, k MCPKey) error
	ListTunnelMCPKeys(ctx context.Context, tenantID, tunnelID string) ([]MCPKey, error)
	DeleteTunnelMCPKey(ctx context.Context, tenantID, tunnelID, keyID string) error
	// InsertMCPCalls cagri loglarini toplu yazar.
	InsertMCPCalls(ctx context.Context, calls []MCPCall) error
	ListMCPCalls(ctx context.Context, tenantID, tunnelID string, f MCPCallFilter) ([]MCPCall, error)
	// MCPToolStats, since'ten beri arac basina toplu istatistik.
	MCPToolStats(ctx context.Context, tenantID, tunnelID string, since time.Time) ([]MCPToolStat, error)

	// --- Hostnames (KIRACI KAPSAMLI) ---
	//
	// typ, HostType* sabitlerinden biri. Ayni fqdn ikinci kez eklenirse
	// ErrHostnameTaken doner (GLOBAL benzersizlik).
	AddHostname(ctx context.Context, tenantID, tunnelID, fqdn, typ string) (Hostname, error)
	AddHostnameWithProject(ctx context.Context, tenantID, tunnelID, fqdn, typ, projectID string) (Hostname, error)
	AddCustomHostname(ctx context.Context, tenantID, tunnelID, fqdn, verifyToken string) (Hostname, error)
	// AddCustomHostnameWithProject, ozel alan adini verilen projeye ekler
	// (projectID bos ise kiracinin varsayilan projesi).
	AddCustomHostnameWithProject(ctx context.Context, tenantID, tunnelID, fqdn, verifyToken, projectID string) (Hostname, error)
	AttachHostname(ctx context.Context, tenantID, hostnameID, tunnelID string) error
	DetachHostname(ctx context.Context, tenantID, hostnameID string) error
	VerifyHostname(ctx context.Context, tenantID, id string) (Hostname, error)
	GetHostnameByID(ctx context.Context, tenantID, id string) (Hostname, error)
	GetHostnameByFQDN(ctx context.Context, fqdn string) (Hostname, error)
	ListHostnames(ctx context.Context, tenantID string) ([]Hostname, error)
	ListHostnamesByProject(ctx context.Context, tenantID, projectID string) ([]Hostname, error)
	ListHostnamesByTunnel(ctx context.Context, tenantID, tunnelID string) ([]Hostname, error)
	DeleteHostname(ctx context.Context, tenantID, id string) error

	// --- Platform Admin (Organizasyondan Bagimsiz) ---
	AdminGetGlobalStats(ctx context.Context) (AdminGlobalStats, error)
	AdminListTenantsWithCounts(ctx context.Context) ([]TenantWithCounts, error)
	AdminListAllClients(ctx context.Context) ([]ClientWithTenant, error)
	AdminListAllHostnames(ctx context.Context) ([]HostnameWithTenant, error)

	// --- Plans, Subscriptions & Usage ---
	GetPlan(ctx context.Context, id string) (Plan, error)
	ListPlans(ctx context.Context) ([]Plan, error)
	GetSubscription(ctx context.Context, tenantID string) (Subscription, error)
	UpsertSubscription(ctx context.Context, sub Subscription) error
	// CreateBugReport hata bildirimini kaydeder; GetBugReport yoksa ErrNotFound doner.
	CreateBugReport(ctx context.Context, b BugReport) (BugReport, error)
	GetBugReport(ctx context.Context, id string) (BugReport, error)
	// ListBugReportsPage yonetici listesidir: Unread = yoneticinin gormedigi bildiren mesaji.
	ListBugReportsPage(ctx context.Context, f BugReportFilter, pg Page) ([]BugReport, int, error)
	// ListUserBugReportsPage yalniz userID'nin bildirimleri; status open (kapali olmayan)|closed|"".
	// MessageCount ic notlari saymaz; Unread = bildirenin gormedigi yonetici mesaji.
	ListUserBugReportsPage(ctx context.Context, userID, status string, pg Page) ([]BugReport, int, error)
	ListBugMessages(ctx context.Context, reportID string, includeInternal bool) ([]BugMessage, error)
	// AddBugMessage mesaji ekler; reopen doluysa ve bildirim kapaliysa ayni islemde acar ve o sistem
	// mesajini da yazar (reopened=true). Ic not updated_at'i degistirmez.
	AddBugMessage(ctx context.Context, m BugMessage, reopen *BugMessage) (saved BugMessage, reopened bool, err error)
	// SetBugReportStatus open|in_progress|closed yazar; durum degisiyorsa note sistem mesajini ekler
	// (changed=true). Kayit yoksa ErrNotFound.
	SetBugReportStatus(ctx context.Context, id, status, by string, note BugMessage) (b BugReport, changed bool, err error)
	MarkBugReportSeen(ctx context.Context, id string, reporter, admin bool) error
	// BugUnreadCounts: mine = userID'nin okunmamis bildirimleri; admin yalniz includeAdmin ise.
	BugUnreadCounts(ctx context.Context, userID string, includeAdmin bool) (mine, admin int, err error)
	GetTenantUsage(ctx context.Context, tenantID string) (TenantUsage, error)
	CountClients(ctx context.Context, tenantID string) (int, error)
	CountCustomDomains(ctx context.Context, tenantID string) (int, error)
	CountTunnels(ctx context.Context, tenantID string) (int, error)
	RecordBandwidth(ctx context.Context, tenantID, period string, bytesIn, bytesOut int64) error
	FlushBandwidthDeltas(ctx context.Context, period string, deltas map[string][2]int64) error
	GetBandwidthUsage(ctx context.Context, tenantID, period string) (bytesIn, bytesOut int64, err error)

	// TunnelMetrics, per-tunel istek metriklerini zaman dilimlerine bolerek doner (FAZ 6.3).
	TunnelMetrics(ctx context.Context, tenantID, tunnelID string, since time.Time, bucketSec int) ([]reqlog.MetricBucket, error)

	// --- Metrik uyarilari (FAZ 6.4) ---
	// GetTunnelAlert, tunelin uyari yapilandirmasini doner (yoksa varsayilanlar, enabled=false).
	GetTunnelAlert(ctx context.Context, tenantID, tunnelID string) (TunnelAlert, error)
	// SetTunnelAlert, uyari yapilandirmasini upsert eder (durum alanlarina dokunmaz).
	SetTunnelAlert(ctx context.Context, tenantID string, a TunnelAlert) error
	// ListEnabledAlerts, degerlendirici icin TUM kiracilardaki etkin uyarilari doner.
	ListEnabledAlerts(ctx context.Context) ([]TunnelAlert, error)
	// UpdateAlertState, degerlendirme sonrasi durum + bildirim zamanlarini gunceller.
	UpdateAlertState(ctx context.Context, tunnelID, state string, notified bool) error
	// TunnelRequestStats, verilen zamandan beri toplam ve 5xx istek sayisini doner (uyari degerlendirme).
	TunnelRequestStats(ctx context.Context, tenantID, tunnelID string, since time.Time) (total, errors int64, err error)

	// --- mTLS / istemci sertifikasi (FAZ 6.6) ---
	// GetTunnelMTLS, tunelin mTLS yapilandirmasini doner (yoksa enabled=false).
	GetTunnelMTLS(ctx context.Context, tenantID, tunnelID string) (TunnelMTLS, error)
	// SetTunnelMTLS, mTLS yapilandirmasini upsert eder. Kiraci sahipligini dogrular.
	SetTunnelMTLS(ctx context.Context, tenantID string, m TunnelMTLS) error

	// --- Tunel guvenligi: WAF + Geo (ZTNA Z3) ---
	// GetTunnelSecurity, tunelin ayarini doner (satir yoksa bos Config). Kiraci sahipligini dogrular.
	GetTunnelSecurity(ctx context.Context, tenantID, tunnelID string) (TunnelSecurity, error)
	// SetTunnelSecurity, ayari upsert eder. Kiraci sahipligini dogrular.
	SetTunnelSecurity(ctx context.Context, tenantID string, ts TunnelSecurity) error
	// ListTunnelSecurities, TUM tunellerin ayarini doner (rawproxy icin tunnel_id -> ham JSON).
	ListTunnelSecurities(ctx context.Context) (map[string]TunnelSecurity, error)

	// --- Yol tabanli yonlendirme (FAZ 6.5) ---
	// ListPathRouteEntries, TUM path kurallarini router snapshot'i icin doner
	// (her biri hedef tunelin tam HostRoute verisi + PathPrefix ile).
	ListPathRouteEntries(ctx context.Context) ([]HostRoute, error)
	// ListPathRoutes, bir hostname'in (fqdn) yol kurallarini doner (panel/REST).
	ListPathRoutes(ctx context.Context, tenantID, fqdn string) ([]PathRoute, error)
	// AddPathRoute, bir yol kurali ekler (kiraci sahipligi + tunel dogrulanir).
	AddPathRoute(ctx context.Context, tenantID, fqdn, pathPrefix, tunnelID string) (PathRoute, error)
	// DeletePathRoute, bir yol kuralini siler.
	DeletePathRoute(ctx context.Context, tenantID, id string) error

	// Kalici istek loglari (Loglar ekrani). InsertRequestLogs toplu yazar;
	// QueryRequestLogs gelismis filtrelerle en yeniden eskiye dogru doner.
	InsertRequestLogs(ctx context.Context, entries []reqlog.Entry) error
	QueryRequestLogs(ctx context.Context, f reqlog.Filter) ([]reqlog.Entry, error)

	// Tunel ziyaretci erisim olaylari (Basic/OAuth giris istatistikleri).
	InsertAccessEvents(ctx context.Context, events []accesslog.Event) error
	ListAccessEvents(ctx context.Context, tenantID, tunnelID string, limit int, beforeTS time.Time, beforeID string) ([]accesslog.Event, error)
	AccessEventSummary(ctx context.Context, tenantID, tunnelID string, since time.Time) (accesslog.Summary, error)

	// --- Web ile kapi acma (web door) ---
	// GetTunnelDoor, tunelin kapi ayarini doner (kayit yoksa enabled=false, varsayilan sure).
	GetTunnelDoor(ctx context.Context, tenantID, tunnelID string) (TunnelDoor, error)
	// SetTunnelDoor, kapi ayarini upsert eder. Kiraci sahipligini dogrular.
	SetTunnelDoor(ctx context.Context, tenantID string, d TunnelDoor) error
	// ListEnabledDoors, etkin tum kapilari doner (rawproxy ve router onbellegi icin).
	ListEnabledDoors(ctx context.Context) ([]TunnelDoor, error)
	// ListDoorRoutes, etkin kapilarin ingress yonlendirme kayitlarini doner.
	ListDoorRoutes(ctx context.Context) ([]HostRoute, error)
	// OpenDoorGrant, (tunel, ip) icin AKTIF grant varsa onu aynen doner (sure uzatmaz),
	// yoksa yeni olusturur. created=true yeni olusturuldu demektir.
	OpenDoorGrant(ctx context.Context, g DoorGrant) (grant DoorGrant, created bool, err error)
	// ListDoorGrants, tunelin grant'lerini doner. activeOnly ise suresi dolmamis ve
	// iptal edilmemis olanlar. En yeniden eskiye.
	ListDoorGrants(ctx context.Context, tenantID, tunnelID string, activeOnly bool, limit int) ([]DoorGrant, error)
	// ListActiveDoorGrantsByTunnel, rawproxy onbellegi icin tunelin aktif grant'leri (kiracisiz).
	ListActiveDoorGrantsByTunnel(ctx context.Context, tunnelID string) ([]DoorGrant, error)
	// RevokeDoorGrant, tek grant'i iptal eder ve iptal edileni doner (yoksa/aktif degilse ErrNotFound).
	RevokeDoorGrant(ctx context.Context, tenantID, tunnelID, grantID string) (DoorGrant, error)
	// RevokeDoorGrantsByIP, (tunel, ip) icin aktif tum grant'leri iptal eder; iptal sayisini doner.
	RevokeDoorGrantsByIP(ctx context.Context, tenantID, tunnelID, ip string) (int, error)
	// PruneDoorGrants, bitisinden (sure dolumu/iptal) before kadar once gecmis grant'leri siler.
	PruneDoorGrants(ctx context.Context, before time.Time) (int64, error)
	// RecordDoorRevocation, (tunel, kimlik) icin son iptal zamanini yazar (yalniz ileri gider).
	RecordDoorRevocation(ctx context.Context, tunnelID, identity string, at time.Time) error
	// ListDoorRevocations, tunelin kimlik -> son iptal zamani haritasini doner.
	ListDoorRevocations(ctx context.Context, tunnelID string) (map[string]time.Time, error)
	// CloseDoorsForTenant, kiracinin tum kapilarini kalici kapatir (enabled=false,
	// plan_closed=true), aktif grant'lerini iptal eder ve iptal edilen kimlikler icin
	// oturum iptali yazar. Kapatilan tunel kimliklerini ve iptal edilen grant'leri doner.
	CloseDoorsForTenant(ctx context.Context, tenantID string, at time.Time) (tunnelIDs []string, revoked []DoorGrant, err error)

	// ListHostnamesByClient, bir istemcinin tum tunellerinin adlari. Istemci
	// zaten token'iyla dogrulanmis oldugu icin (ListTunnelsByClient ile ayni
	// gerekce) ayrica tenantID istemez. El sikismada tek sorguda tum adlari
	// vermek icin var; tunel basina sorgu (N+1) yapmamak icin.
	ListHostnamesByClient(ctx context.Context, clientID string) ([]Hostname, error)

	// IsReservedName, adin platform icin ayrilip ayrilmadigini soyler
	// (www, api, admin, ...). Buyuk/kucuk harf duyarsizdir.
	IsReservedName(ctx context.Context, name string) (bool, error)

	// ListHostRoutes, TUM kiracilarin yonlendirmeleri — YALNIZCA ingress
	// yonlendirme tablosu icindir: gelen istek yalnizca hostname tasir,
	// kiraci bilinmez. Yonetim uclarinda ASLA kullanilmaz.
	ListHostRoutes(ctx context.Context) ([]HostRoute, error)

	// --- On-demand ACME Sertifika Onbellegi (autocert.Cache) ---
	GetACMEData(ctx context.Context, key string) ([]byte, error)
	PutACMEData(ctx context.Context, key string, data []byte) error
	DeleteACMEData(ctx context.Context, key string) error

	// --- Ice aktarma (tek seferlik SQLite gocu) ---
	//
	// Satiri OLDUGU GIBI yazar: id, token hash ve created_at KORUNUR, yeni id
	// URETILMEZ. Kurulu istemcilerin yeniden yapilandirma gerektirmemesi buna
	// baglidir. Ayni id yeniden aktarilirsa sessizce atlanir (idempotent).
	ImportClient(ctx context.Context, c Client) error
	ImportTunnel(ctx context.Context, t Tunnel) error

	// --- Users / uyelik ---

	// UpsertUserByGitHubID, github_id'ye gore kullaniciyi olusturur veya
	// login'ini gunceller. github_id SABITTIR (bkz. User.GitHubID).
	UpsertUserByGitHubID(ctx context.Context, githubID int64, login string) (User, error)

	// GetTenantForUser, kullanicinin uye oldugu kiraciyi doner; uyelik yoksa
	// ErrTenantNotFound.
	GetTenantForUser(ctx context.Context, userID string) (Tenant, error)

	AddTenantMember(ctx context.Context, tenantID, userID, role string) error
	GetTenantBySlug(ctx context.Context, slug string) (Tenant, error)

	// --- Ekip ve Uye Yonetimi (Team & Member Tokens) ---
	ListTeamMembers(ctx context.Context, tenantID string) ([]TeamMember, error)
	AddTeamMember(ctx context.Context, tenantID, email, name, role, inviterID string) (TeamMember, error)
	UpdateTeamMemberRole(ctx context.Context, tenantID, memberID, role string) error
	RemoveTeamMember(ctx context.Context, tenantID, memberID string) error
	CountTeamMembers(ctx context.Context, tenantID string) (int, error)
	// CountPendingInvitations, suresi dolmamis bekleyen davet sayisi (uye
	// limitinde koltuk sayilir).
	CountPendingInvitations(ctx context.Context, tenantID string) (int, error)
	// Davetler: e-postadaki link ile kabul/ret (uyelik ancak kabul ile olusur).
	GetInvitation(ctx context.Context, id string) (TeamInvitation, error)
	AcceptInvitation(ctx context.Context, id, userID, userEmail string) (TeamInvitation, error)
	DeclineInvitation(ctx context.Context, id, userEmail string) error
	ListInvitationsForEmail(ctx context.Context, email string) ([]TeamInvitation, error)
	// FirstMembership, kullanicinin en eski uyeligi (org, rol). Yoksa ErrNotFound.
	FirstMembership(ctx context.Context, userID string) (orgID, role string, err error)
	CreateMemberClient(ctx context.Context, tenantID, userID, name, tokenID, tokenHash string) (Client, error)
	ListMemberClients(ctx context.Context, tenantID, userID string) ([]Client, error)

	// --- Programatik REST API Tokenlari ---
	CreateAPIToken(ctx context.Context, tenantID string, userID *string, name, tokenID, tokenHash, prefix string, scopes []string, expiresAt *time.Time) (APIToken, error)
	ListAPITokens(ctx context.Context, tenantID string) ([]APIToken, error)
	// GetAPIToken, kiraciya ait iptal edilmemis token'i id ile doner (yetki kontrolu icin).
	GetAPIToken(ctx context.Context, tenantID, id string) (APIToken, error)
	GetAPITokenByTokenID(ctx context.Context, tokenID string) (APIToken, error)
	RevokeAPIToken(ctx context.Context, tenantID, id string) error
	RotateAPIToken(ctx context.Context, tenantID, id, newTokenID, newTokenHash string) (APIToken, error)
	TouchAPITokenLastUsed(ctx context.Context, id string) error

	// --- Ingress IP Izin Listesi (IP Allowlist) ---
	CreateIPRule(ctx context.Context, tenantID string, tunnelID *string, cidr, description string) (IPAllowlistRule, error)
	ListIPRules(ctx context.Context, tenantID string, tunnelID *string) ([]IPAllowlistRule, error)
	ListAllActiveIPRules(ctx context.Context) ([]IPAllowlistRule, error)
	UpdateIPRule(ctx context.Context, tenantID, id string, enabled *bool, description *string) (IPAllowlistRule, error)
	DeleteIPRule(ctx context.Context, tenantID, id string) error

	// --- Settings ---
	// Sunucu omru boyunca kalici olmasi gereken kucuk yapilandirma degerleri
	// (or. admin anahtarinin token_id + hash'i).
	GetSetting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
	DeleteSetting(ctx context.Context, key string) error

	// --- Webmail ---
	InsertMailMessage(ctx context.Context, m MailMessage) (MailMessage, error)
	ListMailMessages(ctx context.Context, tenantID, folder string, limit int) ([]MailMessage, error)
	GetMailMessage(ctx context.Context, tenantID, id string) (MailMessage, error)
	MarkMailSeen(ctx context.Context, tenantID, id string) error
	DeleteMailMessage(ctx context.Context, tenantID, id string) error
	CountUnseenMail(ctx context.Context, tenantID string) (int, error)
	// Ekler (attachments)
	InsertMailAttachment(ctx context.Context, a MailAttachment) error
	ListMailAttachments(ctx context.Context, tenantID, messageID string) ([]MailAttachment, error)
	GetMailAttachment(ctx context.Context, tenantID, id string) (MailAttachment, error)

	// IMAP erisimi (klasor/UID/bayrak) — server/mail IMAP sunucusu kullanir.
	MailFolderState(ctx context.Context, tenantID, mailbox, folder string) (MailFolderState, error)
	ListMailIndex(ctx context.Context, tenantID, mailbox, folder string) ([]MailIndexEntry, error)
	// GetMailMessageFull, ham RFC822 (Raw) dahil tam satiri doner.
	GetMailMessageFull(ctx context.Context, tenantID, id string) (MailMessage, error)
	SetMailRaw(ctx context.Context, tenantID, id, raw string) error
	SetMailFlags(ctx context.Context, tenantID, id string, u MailFlagUpdate) error
	// MoveMailMessage, mesaji baska klasore tasir; hedefte yeni UID atanir.
	MoveMailMessage(ctx context.Context, tenantID, id, folder string) (uint32, error)
	// ExpungeMail, Deleted isaretli mesajlari kalici siler (uids bos = hepsi)
	// ve silinen UID'leri doner.
	ExpungeMail(ctx context.Context, tenantID, mailbox, folder string, uids []uint32) ([]uint32, error)
	// FindMailByMessageID, klasorde Message-ID ile mesaj arar (APPEND tekillestirme).
	FindMailByMessageID(ctx context.Context, tenantID, mailbox, folder, messageID string) (MailIndexEntry, bool, error)

	// Kullanici klasorleri (migration 0064). Adlar '/' ayiracli IMAP adlaridir;
	// mesajlar mail_messages.folder = MailUserFolderKey(ad) ile baglanir.
	// CreateMailFolder ust klasorleri de olusturur; ad varsa ErrMailFolderExists.
	CreateMailFolder(ctx context.Context, tenantID, mailbox, name, specialUse string) error
	ListMailFolders(ctx context.Context, tenantID, mailbox string) ([]MailFolder, error)
	// ListTenantMailFolderNames, kiracinin tum kutularindaki ayri klasor adlarini doner (panel).
	ListTenantMailFolderNames(ctx context.Context, tenantID string) ([]string, error)
	// DeleteMailFolder, klasoru ve icindeki mesajlari siler; alt klasor varsa
	// ErrMailFolderHasChildren, klasor yoksa ErrNotFound.
	DeleteMailFolder(ctx context.Context, tenantID, mailbox, name string) error
	// RenameMailFolder, klasoru ve alt klasorlerini (mesajlariyla, UID'leri koruyarak) tasir.
	RenameMailFolder(ctx context.Context, tenantID, mailbox, oldName, newName string) error
	SetMailFolderSubscribed(ctx context.Context, tenantID, mailbox, name string, subscribed bool) error

	// Mail uygulama parolalari (IMAP/SMTP).
	CreateMailAppPassword(ctx context.Context, p MailAppPassword) (MailAppPassword, error)
	ListMailAppPasswords(ctx context.Context, tenantID, mailbox string) ([]MailAppPassword, error)
	RevokeMailAppPassword(ctx context.Context, tenantID, id string) error
	// ListActiveMailAppPasswords, giris dogrulamasi icin kutunun iptal edilmemis
	// parolalarini (hash dahil) doner.
	ListActiveMailAppPasswords(ctx context.Context, mailbox string) ([]MailAppPassword, error)
	TouchMailAppPassword(ctx context.Context, id, ip string) error

	Close() error
}

// Settings anahtarlari.
const (
	SettingAdminTokenID   = "admin_token_id"
	SettingAdminTokenHash = "admin_token_hash"
)

// FlushError, FlushBandwidthDeltas/FlushAppBandwidthDeltas'in kismi basarisizligini
// bildirir: yalniz Failed'daki kiracilarin farklari yazilamadi (yeniden denenmeli);
// digerleri yazildi ya da kalici olarak dusuruldu.
type FlushError struct {
	Failed map[string][2]int64
	Err    error
}

func (e *FlushError) Error() string { return e.Err.Error() }
func (e *FlushError) Unwrap() error { return e.Err }

// ClientNamingStore istemci adlandirmasinin istege bagli islemleri (pgstore saglar). Ad verilmeden olusturulan
// istemci rastgele bir adla baslar, ilk baglantida bilgisayarin adini alir; kullanici sonradan degistirebilir.
type ClientNamingStore interface {
	MarkClientNameAuto(ctx context.Context, clientID string) error
	ClaimAutoName(ctx context.Context, clientID, name string) (bool, error)
	RenameClient(ctx context.Context, tenantID, id, name string) error
}
