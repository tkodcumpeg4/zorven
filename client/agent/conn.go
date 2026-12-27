package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/tkodcumpeg4/zorven/client/metrics"
	"github.com/tkodcumpeg4/zorven/client/usage"
	"github.com/tkodcumpeg4/zorven/client/wgnet"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

const (
	backoffMin  = 1 * time.Second
	backoffMax  = 60 * time.Second
	dialTimeout = 15 * time.Second
)

type Agent struct {
	ServerAddr string // "zorven.app:443"
	// Servers (Faz 0C-4): ek sunucu adresleri; ServerAddr ile birlikte yuk devri
	// adaylari. ServerPinned true ise (kullanici sunucuyu sabitledi) dugum
	// listesi hic kullanilmaz. NodeCachePath, son gecerli dugum listesinin
	// dosyasi (bos: yalniz bellekte).
	Servers       []string
	ServerPinned  bool
	NodeCachePath string
	Token         string
	LocalURL      string
	Insecure      bool   // ws:// kullan (lokal gelistirme)
	CACertPath    string // self-signed sunucu sertifikasini guven havuzuna ekle
	Log           *slog.Logger
	NoTerminal    bool // true ise uzak kabuk (PTY) erisimi tamamen reddedilir
	NoScreen      bool // true ise uzak ekran paylasimi tamamen reddedilir
	// EnableDeploy true ise Zorven Apps (Docker ile uygulama calistirma) yerel
	// izin tavani ACIK demektir (--enable-deploy / config enable_deploy).
	// Varsayilan kapali; acik olsa bile Docker'a erisilemezse FeatureDeploy
	// ilan edilmez.
	EnableDeploy bool
	// NoClipboard true ise ekran paylasiminda pano esitleme ilan edilmez ve
	// gelen pano mesajlari yok sayilir (--no-clipboard).
	NoClipboard bool
	// NoFileTransfer true ise ekran oturumunda dosya aktarimi ilan edilmez ve
	// gelen dosya mesajlari reddedilir (--no-file-transfer).
	NoFileTransfer bool
	// FileDir, dosya aktariminin tek izinli klasoru (bos: <Indirilenler>/Zorven).
	FileDir string
	// FileMaxSize, tek dosya boyut tavani, bayt (<=0: 2 GiB).
	FileMaxSize int64
	// TerminalPlainZsh / TerminalPlainBash true ise uzak terminalde Zorven
	// zsh / bash profili (ZDOTDIR / --rcfile) kullanilmaz; kabuk duz baslar.
	TerminalPlainZsh  bool
	TerminalPlainBash bool
	IsService         bool // true ise arka plan sistem servisi olarak calisir
	// AppKind, "desktop" ise hello'da bildirilir (masaustu uygulamasi).
	AppKind string

	// ShareSpecs, cihaz ozelliklerinin paylasimi (nil = sorulmadi, gonderilmez). cfgMu ile korunur;
	// calisirken SetShareSpecs ile degisir.
	ShareSpecs *bool
	// deviceSpecs: sunucu device_specs'i onayladi (handshake). mu ile korunur.
	deviceSpecs bool

	// Version, bu ikilinin surumu (ldflags -X main.version ile gomulur).
	// Oto-update, manifest.version bundan FARKLI ise guncelleme yapar.
	Version string
	// NoAutoUpdate true ise otomatik guncelleme tamamen kapalidir.
	NoAutoUpdate bool
	// LogLevel (opsiyonel), Log'un kuruldugu seviye degiskeni. Doluysa
	// panelden gelen log_level ayari canli uygulanir (F15).
	LogLevel *slog.LevelVar
	// updating, es zamanli guncelleme tetiklerini serilestiren bayrak.
	updating atomic.Bool
	// forceUpdate: elle `zorven update` (sunucu ayarindan bagimsiz); lastUpdateErr sonucunu tasir.
	forceUpdate atomic.Bool
	// updateKeys: test icin acik anahtar listesi gecersiz kilma (nil = updatesig.PublicKeys).
	updateKeys []string
	// updMu, lastUpdateErr / lastUpdateMsg'yi korur (arka plan + elle guncelleme yarisi).
	updMu         sync.Mutex
	lastUpdateErr error
	// lastUpdateMsg / quietUpdate: elle guncellemenin sonuc metni ve stdout'a
	// yazilmamasi istegi (CheckUpdateQuiet).
	lastUpdateMsg string
	quietUpdate   atomic.Bool

	// OnReady, ayarlar kurulduktan sonra Run basinda bir kez cagrilir; yerel
	// kontrol kanali (IPC) bu noktada baslatilir.
	OnReady func(ctx context.Context)
	// NoNet true ise Zorven Net (WireGuard port paylasimi) ilan edilmez (--no-net).
	NoNet bool
	// NoPosture true ise cihaz durusu (posture) raporu ilan edilmez (--no-posture).
	NoPosture bool
	// NoP2P true ise dogrudan P2P UDP yolu denenmez; WireGuard trafigi yalniz
	// sunucu relay'inden gider (--no-p2p, ZORVEN_NET_DIRECT=off).
	NoP2P bool
	// NetALogInterval, Mod B erisim gunlugu (net_access_log) gonderim araligi (0 = 30 sn; testler).
	NetALogInterval time.Duration
	// NoTUN true ise tam ag katmani (Mod B, OS TUN) ilan edilmez/acilmaz (--no-tun).
	NoTUN bool
	// TUNDenyInbound true ise Mod B'de yeni gelen baglantilar yerelde reddedilir
	// (yalniz bu cihazdan baslatilan akislar); sunucu kurallari bunu gevsetemez.
	TUNDenyInbound bool
	// TUNOptions, Mod B temel ayarlari (arayuz adi; testlerde sahte OSNet/LocalAddrs).
	TUNOptions wgnet.TUNOptions
	// NetKeyPath, wg ozel anahtar dosyasi (bos: <ayar dizini>/zorven/wg.key).
	NetKeyPath string
	// NetShares, baglaninca olusturulacak paylasimlar (`zorven share`).
	NetShares []NetShareSpec
	// NetAccess, bu cihaza acilan paylasimlar icin yerel dinleyiciler (--access).
	NetAccess []NetAccessSpec
	// OnNetEvent, net olaylarini bildirir (CLI yazdirir). nil olabilir.
	OnNetEvent func(string)
	// wgNet, sunucu wg_net + wg_relay'i etkinlestirdiyse true.
	wgNet bool
	// netRT, calisan wg dugumu ve IPC ile acilan paylasim/erisim kayitlari.
	netRT netRuntime

	// RequestedTarget, tek komutla acilacak port/hedef (or. "http://localhost:8080").
	RequestedTarget string

	// RequestedTTLSec (FAZ 2 / F07), acilacak tunelin GECICI olmasini ister.
	// Sure dolunca sunucu tuneli kaldirir. 0 = kalici tunel.
	RequestedTTLSec int

	// settings (FAZ 3 / F15), uzaktan gelen ayarlarin yerel bayraklarla
	// SINIRLANMIS hali. Yerelde kapatilan izin uzaktan ACILAMAZ; bkz.
	// settings.go. Run() basinda kurulur.
	settings *settingsState

	// OnRequest, gelen HTTP istekleri islendiginde tetiklenir (CLI anlik loglama).
	OnRequest func(method, path string, status int, duration time.Duration)

	// OnStatus, baglanti durumu her degistiginde cagrilir. nil olabilir.
	// Masaustu arayuzu bunu dinleyerek gostergeyi gunceller; CLI kullanmaz.
	OnStatus func(Status)

	// tunnels, hello_ack ile gelen tunel listesi (readLoop'a aktarilir).
	tunnels []protocol.TunnelSpec

	// flowControl, sunucunun hello_ack'te akis kontrolunu etkinlestirip
	// etkinlestirmedigi. readLoop bunu clientSession'a aktarir.
	flowControl bool

	// screenInputStatus, sunucu hello_ack ile screen_input_status'u etkinlestirdiyse true.
	screenInputStatus bool
	// udpProbe, sunucu hello_ack ile udp_probe'u etkinlestirdiyse true.
	udpProbe bool
	// httpTrailers, sunucu hello_ack ile http_trailers'i (yanit trailer'i / gRPC)
	// etkinlestirdiyse true; eski sunucuda false ve gRPC icin h2 kullanilmaz.
	httpTrailers bool

	// OriginProtocol, yerel servise HTTP surumu: "" / auto (gRPC istegi h2/h2c,
	// digerleri HTTP/1.1), http1, h2, h2c. Bkz. origin.go.
	OriginProtocol string
	// posture, sunucu hello_ack ile posture'u etkinlestirdiyse true (Z1).
	posture bool
	// deviceCert (Z4): sunucu device_cert'i etkinlestirdiyse true; deviceChallenge
	// durus imzasina dahil edilen oturum degeri; devClientID sertifika kimligi.
	deviceCert      bool
	deviceChallenge string
	devClientID     string
	// screen2, sunucu hello_ack ile screen2'yi etkinlestirdiyse true.
	screen2 bool
	// screen2Layers, sunucu hello_ack ile katmanli screen2yi etkinlestirdiyse true.
	screen2Layers bool
	// screen2Stats, sunucu hello_ack ile canli olcum ozetini etkinlestirdiyse true.
	screen2Stats bool
	// screen2Video, sunucu hello_ack ile H.264 video modunu etkinlestirdiyse true.
	screen2Video bool
	// screen2Feedback, sunucu hello_ack ile izleyici geri bildirimini etkinlestirdiyse true.
	screen2Feedback bool
	// screen2FPS60, sunucu hello_ack ile 30 fps ustu yakalamayi (60'a kadar) etkinlestirdiyse true.
	screen2FPS60 bool
	// screenCursor / screenClipboard: sunucu hello_ack ile etkinlestirdiyse true.
	screenCursor    bool
	screenClipboard bool
	// Hello onayiyla pazarlananlar: gorsel panosu, monitor bilgisi, gidis-donus yaniti.
	screenClipboardImage, screenInfo, screenPing bool
	// screenFiles: sunucu hello_ack ile dosya aktarimini etkinlestirdiyse true.
	screenFiles bool

	// heartbeatS, sunucunun hello_ack'te bildirdigi ping araligi (sn). Sessiz
	// (yari olu) baglantiyi tespit eden bosta zaman asimi buradan turetilir.
	heartbeatS int

	httpClient *http.Client // CA havuzu ayarlandiysa dolu

	mu         sync.Mutex // lastStatus, terminal ve screen koruması
	lastStatus Status     // son emit edilen durum (refreshSessions icin)
	terminal   *terminalManager
	screen     *screenManager
	shells     shellSet // son el sikismada kesfedilen kabuklar

	// zapp, zapp:// tunel hedeflerini cozer; apps, Zorven Apps yoneticisi
	// (EnableDeploy kapaliysa nil). Run() basinda kurulur.
	zapp *zappTable
	apps *AppManager

	// ConfigPath (opsiyonel): "reload" islemi bu ayar dosyasini yeniden okur.
	// Bos ise: servis -> sistem dosyasi, aksi halde config.Load() (kullanici, sonra sistem).
	ConfigPath string

	// ServerExplicit / TokenExplicit: sunucu adresi / token komut satiri bayragi ya da
	// ortam degiskeniyle verildi (ayar dosyasindan gelmedi). Canli yeniden yuklemede
	// (reload) dosyadaki deger bu degerlerin ustune ALINMAZ: bayrak > dosya.
	ServerExplicit bool
	TokenExplicit  bool

	// cfgMu, canli degisebilen ServerAddr/Token'i korur (reload).
	cfgMu sync.RWMutex

	// runCtx, Run'in (baglantidan bagimsiz) baglami: guncelleme gibi baglanti
	// kopsa da surmesi gereken isler icin.
	runCtx atomic.Pointer[context.Context]

	// Gozlemlenebilirlik (bkz. obs.go) ve ag degisimi sinyalleri.
	obsOnce    sync.Once
	obsV       *agentObs
	wakeCh     chan struct{} // geri cekilme beklemesini kesen sinyal
	netChanged atomic.Bool   // uyku/ag degisimi: backoff sifirlansin
	curConn    *websocket.Conn
	curConnAt  time.Time // curConn'un kuruldugu an (uyanma algisi, obs.go onWake)
	curCS      *clientSession
	curFM      *fileManager
	// deviceUpdate: sunucu device_update'i onayladi (handshake).
	deviceUpdate bool

	// Dugum listesi (bkz. nodes.go).
	nodesOnce  sync.Once
	nodes      *nodeBook
	probeRoots *x509.CertPool
	attemptMu  sync.Mutex
	attemptAdr string // su an baglanilan/baglanilmaya calisilan adres
}

// serverAddr / token, reload ile canli degisebilen alanlarin guvenli okuyuculari.
func (a *Agent) serverAddr() string {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	return a.ServerAddr
}

func (a *Agent) token() string {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	return a.Token
}

// setupTLS, --ca-cert verilmisse o sertifikayi guven havuzuna ekler.
//
// Neden: `rpshell-server cert` ile uretilen sertifika kendi kendini imzalar ve
// sistem guven deposunda bulunmaz. Bu olmadan tek secenek --insecure olurdu;
// o da sifrelemeyi tamamen kapatir. Bu yol sifrelemeyi KORUR, yalnizca bu
// sertifikaya guvenir.
func (a *Agent) setupTLS() error {
	if a.CACertPath == "" {
		return nil
	}
	pem, err := os.ReadFile(a.CACertPath)
	if err != nil {
		return fmt.Errorf("CA sertifikasi okunamadi: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return fmt.Errorf("%s gecerli bir PEM sertifikasi icermiyor", a.CACertPath)
	}
	a.probeRoots = pool
	a.httpClient = &http.Client{
		Transport: NewHTTPTransport(&tls.Config{
			RootCAs:    pool,
			MinVersion: tls.VersionTLS12,
		}),
	}
	a.Log.Info("CA sertifikasi guven havuzuna eklendi", "yol", a.CACertPath)
	return nil
}

// Caps, calisan ajanin yerel izin tavanini ve etkin durumunu doner.
func (a *Agent) Caps() Caps {
	if a.settings == nil {
		return Caps{}
	}
	return a.settings.snapshot()
}

// SetCaps, calisan ajanda terminal/ekran tavanini yeniden baslatmadan degistirir
// (nil = degistirme). YALNIZCA yerel yollardan (IPC, masaustu arayuzu) cagrilir;
// hicbir ag mesaji buraya ulasmaz. Kapatilan izne ait aktif oturumlar hemen
// sonlandirilir.
func (a *Agent) SetCaps(terminal, screen *bool) Caps {
	if a.settings == nil {
		return Caps{}
	}
	c, ct, cs := a.settings.setCaps(terminal, screen, a.Log)
	a.mu.Lock()
	tm, sm := a.terminal, a.screen
	a.mu.Unlock()
	if ct && tm != nil {
		tm.closeAll()
	}
	if cs && sm != nil {
		sm.closeAll()
	}
	return c
}

// HTTPClientWithCA, verilen CA sertifikasina guvenen bir http istemcisi doner
// (CLI alt komutlari icin; self-signed sunucu).
func HTTPClientWithCA(path string) (*http.Client, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("CA sertifikasi okunamadi: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s gecerli bir PEM sertifikasi icermiyor", path)
	}
	return &http.Client{Transport: NewHTTPTransport(&tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12})}, nil
}

// NewHTTPTransport, makul zaman asimli bir tasiyici kurur: baglanti 10 sn, TLS el
// sikisma 10 sn, yanit basliklari 30 sn. Govde suresine SINIR KOYMAZ (buyuk ikili
// indirmeleri istek ctx'iyle sinirlanir). Ortam vekili (HTTP(S)_PROXY) korunur.
// tlsCfg nil ise varsayilan TLS ayari kullanilir.
func NewHTTPTransport(tlsCfg *tls.Config) *http.Transport {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           d.DialContext,
		TLSClientConfig:       tlsCfg,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     tlsCfg == nil,
	}
}

// NewHTTPClient, NewHTTPTransport kullanan varsayilan istemcidir (genel Timeout yok).
func NewHTTPClient() *http.Client {
	return &http.Client{Transport: NewHTTPTransport(nil)}
}

// Run, baglanti kopsa da surekli yeniden dener; yalnizca ctx iptal edilince
// veya token kalici olarak gecersizse (401/409/426) durur.
func (a *Agent) Run(ctx context.Context) error {
	a.runCtx.Store(&ctx)
	a.observ().markStarted()
	a.wakeCh = make(chan struct{}, 1)
	captureInit(a.clientVersion())
	defer captureShutdown()
	// Yerel bayraklar TAVANDIR: sunucu bunlarin uzerine cikamaz (F15).
	a.settings = newSettingsState(localCaps{
		terminal: !a.NoTerminal,
		screen:   !a.NoScreen,
	}, !a.NoAutoUpdate)
	a.settings.levelVar = a.LogLevel
	a.zapp = newZappTable()
	if a.EnableDeploy {
		a.apps = newAppManager(a.Log, a.zapp)
		go a.apps.Run(ctx)
	}
	if a.OnReady != nil {
		a.OnReady(ctx)
	}

	if err := a.setupTLS(); err != nil {
		a.emit(Status{State: StateFatal, Message: err.Error()})
		return &FatalError{Msg: err.Error()}
	}
	a.emit(Status{State: StateConnecting, Message: "sunucuya baglaniliyor"})

	// Oto-update: acilis + periyodik kontrol (baglanti dongusune paralel).
	go a.runUpdater(ctx)
	a.startUpdateWatch(ctx)

	// Uyku/ag degisimi ve IP degisimi izleyicisi (baglanti dongusune paralel).
	go a.watchNetwork(ctx)

	backoff := backoffMin
	var conflictSince time.Time
	// restartUntil: sunucu baglantiyi duzgun kapattiysa (yeniden basliyor) bu ana kadar yeniden denemeler ussel
	// geri cekilme yerine kisa, jitter'li araliklarla yapilir (bkz. restartRetryWait).
	var restartUntil time.Time

	for {
		started := time.Now()
		err := a.connectOnce(ctx)
		if ctx.Err() == nil {
			a.observ().recordDisconnect(err)
		}
		if a.netChanged.CompareAndSwap(true, false) {
			backoff = backoffMin // uyku/ag degisimi: hemen, kisa beklemeyle yeniden dene
		}
		if errors.Is(err, ErrAlreadyConnected) {
			if conflictSince.IsZero() {
				conflictSince = time.Now()
			}
			if time.Since(conflictSince) > conflictGrace {
				a.emit(Status{State: StateFatal, Message: msgAlreadyConnected})
				return &FatalError{Msg: msgAlreadyConnected, Cause: ErrAlreadyConnected}
			}
		} else {
			conflictSince = time.Time{}
		}

		// Yeterince uzun suren (saglikli) bir baglanti koptuysa bekleme suresini
		// sifirla; aksi halde birkac kopmadan sonra her yeniden baglanma 60 sn'ye
		// takilirdi (backoff hic dusmuyordu).
		if backoffShouldReset(time.Since(started)) {
			backoff = backoffMin
			restartUntil = time.Time{} // sunucu geri geldi ve baglanti tuttu: yeniden baslatma penceresi kapandi
		}

		if ctx.Err() != nil {
			a.emit(Status{State: StateStopped, Message: "durduruldu"})
			return nil
		}

		// Kalici hatalarda yeniden denemek anlamsiz — kullaniciya soyle ve cik.
		var fatal *FatalError
		if errors.As(err, &fatal) {
			a.emit(Status{State: StateFatal, Message: fatal.Msg})
			return err
		}

		// Jitter: cok sayida istemci ayni anda kopunca sunucuya es zamanli
		// yuklenmesinler diye bekleme suresine %0-25 rastgele ekleniyor.
		wait := backoff + time.Duration(rand.Int64N(int64(backoff/4)+1))
		serverClosing := errors.Is(err, errServerClosing)
		if serverClosing {
			// A3 #11: sunucu duzgun kapandi (yeniden baslatma / surum gecisi).
			// Eskiden bu kopus siradan sayiliyor, kisa oturumdan sonra geri
			// cekilme sifirlanmadigi icin toparlanma 30-75 sn surebiliyordu.
			// Sunucu birkac saniyede geri gelir: kisa, jitter'li bekle ve
			// geri cekilmeyi sifirla. Jitter (1-3 sn) ayni anda kopan binlerce
			// ajanin sunucuya ayni anda yuklenmesini (thundering herd) dagitir;
			// sunucu henuz ayakta degilse normal ussel geri cekilme devreye girer.
			backoff = backoffMin
			wait = serverRestartWait()
			restartUntil = time.Now().Add(restartWindow)
		} else if remaining := time.Until(restartUntil); remaining > 0 && restartRetryable(err) {
			// Sunucu az once duzgun kapandi ve henuz geri gelmedi. Ussel geri cekilme (1, 2, 4 ... 60 sn) burada
			// zarar verir: sunucu ornegin 40. saniyede hazir oldugunda ajan bir sonraki denemesini 60. saniyede
			// yapar ve tuneller sunucu hazir oldugu halde onlarca saniye daha 502 doner (2026-12-23 dagitiminda
			// ajanlar sunucu hazir olduktan 8 ile 63 sn sonra baglandi). Pencere boyunca kisa araliklarla denenir.
			backoff = backoffMin
			wait = restartRetryWait(restartWindow - remaining)
		}

		reconnectMsg := fmt.Sprintf("bağlantı koptu, %s sonra yeniden denenecek", wait.Round(time.Second))
		if err != nil {
			errStr := err.Error()
			if strings.Contains(errStr, "first record does not look like a TLS handshake") || strings.Contains(errStr, "oversized record received") {
				reconnectMsg = "Sunucu şifresiz (HTTP) çalışıyor — Ayarlar'dan 'Şifrelemeyi kapat'ı seçin"
			} else if errors.Is(err, ErrAlreadyConnected) {
				reconnectMsg = fmt.Sprintf("%s; %s sonra yeniden denenecek", msgAlreadyConnected, wait.Round(time.Second))
			} else if errors.Is(err, errTooManyAttempts) {
				reconnectMsg = fmt.Sprintf("sunucu çok fazla bağlantı denemesi nedeniyle bekletiyor (429), %s sonra yeniden denenecek", wait.Round(time.Second))
			} else if strings.Contains(errStr, "certificate signed by unknown authority") {
				reconnectMsg = "Sertifika doğrulanamadı — Ayarlar'dan CA sertifikası (server.crt) seçin"
			}
		}

		a.emit(Status{
			State:   StateReconnecting,
			Message: reconnectMsg,
		})
		a.Log.Warn("baglanti koptu, yeniden denenecek",
			"hata", err, "bekleme", wait.Round(time.Millisecond))

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			a.emit(Status{State: StateStopped, Message: "durduruldu"})
			return nil
		case <-a.wakeCh:
			// Uyanma / ag degisimi / reload: beklemeyi kes, geri cekilmeyi sifirla.
			timer.Stop()
			backoff = backoffMin
			continue
		case <-timer.C:
		}

		if serverClosing {
			continue // ilk yeniden deneme basarisizsa geri cekilme backoffMin'den baslar
		}
		// Tavan panelden ayarlanabilir (reconnect_max_backoff_sec, F15).
		maxB := a.settings.maxBackoffOr(backoffMax)
		if backoff < maxB {
			backoff *= 2
		}
		if backoff > maxB {
			backoff = maxB
		}
	}
}

// msgAlreadyConnected, sunucu ayni istemci kimligi icin acik bir oturum
// tuttugunda (409) gosterilir. En sik neden: ayni cihaz anahtariyla terminalde
// calisan 'zorven' ya da Windows servisi.
const msgAlreadyConnected = "bu cihaz anahtarıyla başka bir Zorven istemcisi (terminaldeki 'zorven' ya da sistem servisi) şu an bağlı (409); onu kapatıp yeniden bağlanın"

// ErrAlreadyConnected, sunucu ayni cihaz kimligi icin zaten bir oturum tuttugunda
// (409, ya da yaris sonucu "already connected" kapanisi) doner. Gecici sayilir:
// uyku/ag degisimi sonrasi sunucu eski oturumu dusurene kadar sinirli sure
// (conflictGrace) yeniden denenir; sure dolarsa Run FatalError{Cause: ErrAlreadyConnected}
// ile cikar. Cagirici errors.Is(err, agent.ErrAlreadyConnected) ile ayirt eder.
var ErrAlreadyConnected = errors.New("cihaz anahtari baska bir istemcide bagli (409)")

// conflictGrace, 409 durumunda vazgecmeden once yeniden deneme suresi.
const conflictGrace = 2 * time.Minute

// errReplaced, sunucunun bu oturumu ayni cihazin yeni baglantisiyla degistirdigini bildirir.
var errReplaced = errors.New("oturum baska bir baglantiyla degistirildi")

// errServerClosing, sunucunun baglantiyi WebSocket duzgun kapanisiyla (1000
// / 1001) kapattigini bildirir: sunucu kapaniyor ya da yeniden basliyor
// (server/shutdown.go). Kalici degildir; kisa beklemeyle yeniden baglanilir.
var errServerClosing = errors.New("sunucu baglantiyi duzgun kapatti (yeniden basliyor olabilir)")

// serverRestartWait, sunucu duzgun kapandiktan sonraki ilk bekleme: 1-3 sn
// arasi duzgun dagilimli (thundering herd onlemi).
func serverRestartWait() time.Duration {
	return time.Second + time.Duration(rand.Int64N(int64(2*time.Second)))
}

// restartWindow, sunucu duzgun kapandiktan sonra "yeniden basliyor" sayildigi sure. Sunucu bu surede gelmezse
// (bakim uzadi, sunucu kapali kaldi) normal ussel geri cekilmeye donulur.
const restartWindow = 3 * time.Minute

// restartRetryable, yeniden baslatma penceresinde kisa aralikla denenecek hata mi. Sunucunun bilerek verdigi
// yanitlar (hiz siniri 429, ayni anahtar baska yerde bagli 409) burada da kendi kurallarina uyar.
func restartRetryable(err error) bool {
	return err != nil && !errors.Is(err, errTooManyAttempts) && !errors.Is(err, ErrAlreadyConnected)
}

// restartRetryWait, yeniden baslatma penceresindeki bekleme: ilk dakika 2-4 sn, sonrasinda 5-10 sn. Jitter, ayni
// anda kopan ajanlarin sunucu hazir oldugu anda tek bir saniyeye yigilmasini dagitir.
func restartRetryWait(elapsed time.Duration) time.Duration {
	if elapsed < time.Minute {
		return 2*time.Second + time.Duration(rand.Int64N(int64(2*time.Second)))
	}
	return 5*time.Second + time.Duration(rand.Int64N(int64(5*time.Second)))
}

// errTooManyAttempts, sunucunun kimlik dogrulama hiz siniri (429): kalici
// degil, backoff ile yeniden denenir.
var errTooManyAttempts = errors.New("sunucu deneme siniri (429)")

// fatalError, yeniden denenmemesi gereken hatalari isaretler.
type FatalError struct {
	Msg string
	// Cause (opsiyonel): errors.Is ile eslesebilen kok neden (or. ErrAlreadyConnected).
	Cause error
}

func (e *FatalError) Unwrap() error { return e.Cause }

// State, baglantinin o anki durumu.
type State string

const (
	StateConnecting   State = "connecting"
	StateConnected    State = "connected"
	StateReconnecting State = "reconnecting"
	StateStopped      State = "stopped"
	StateFatal        State = "fatal" // yeniden denenmeyecek (401/409/426)
)

// Status, arayuze bildirilen durum anlik goruntusu.
type Status struct {
	State          State     `json:"state"`
	Message        string    `json:"message"`
	ClientID       string    `json:"client_id"`
	Tunnels        []Tunnel  `json:"tunnels"`
	Since          time.Time `json:"since"`
	TerminalActive int       `json:"terminal_active"` // aktif terminal oturumu sayisi
	ScreenActive   int       `json:"screen_active"`   // aktif ekran paylasim oturumu sayisi
}

// Tunnel, arayuzde gosterilecek tunel ozeti.
//
// Hostnames COGULDUR: bir tunel birden cok adla yayinlanabilir (kisa global ad
// + kiraci kapsamli ad).
type Tunnel struct {
	Hostnames []string `json:"hostnames"`
	Target    string   `json:"target"`
}

// emit, durum degisikligini bildirir (OnStatus nil ise sessizce gecer).
func (a *Agent) emit(s Status) {
	s.Since = time.Now()
	a.mu.Lock()
	a.lastStatus = s
	a.mu.Unlock()
	if a.OnStatus != nil {
		a.OnStatus(s)
	}
}

func (e *FatalError) Error() string { return e.Msg }

func (a *Agent) connectOnce(ctx context.Context) error {
	scheme := "wss"
	if a.Insecure {
		scheme = "ws"
	}
	addr := a.pickAddr(ctx)
	a.attemptMu.Lock()
	a.attemptAdr = addr
	a.attemptMu.Unlock()
	url := fmt.Sprintf("%s://%s/_tunnel/v1/connect", scheme, addr)

	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	// Baglanti basina tasiyici: alt TCP baglantisi corkConn ile sarilir ve
	// sunucuya yazimlar partiler halinde tek syscall ile gider (batchwrite.go).
	// Tasiyici CA havuzlu istemcinin (setupTLS) ya da varsayilanin kopyasidir.
	slot := &corkSlot{}
	hc := a.dialHTTPClient(slot)
	if tr, ok := hc.Transport.(*http.Transport); ok {
		// El sikismadan sonra baglanti tasiyicidan ayrilir (hijack); kalan bosta
		// baglanti (yonlendirme vb.) olursa birakilsin.
		defer tr.CloseIdleConnections()
	}
	conn, resp, err := websocket.Dial(dialCtx, url, &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: http.Header{
			// Token query string'e DEGIL basliga konur: query string sunucu
			// erisim loglarina ve ara proxy loglarina sizar.
			"Authorization":           {"Bearer " + a.token()},
			"X-Tunnel-Client-Version": {protocol.Version},
		},
	})
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				return &FatalError{Msg: "token gecersiz — sunucu 401 dondu"}
			case http.StatusUpgradeRequired:
				return &FatalError{Msg: "istemci surumu sunucuyla uyumsuz (sunucu 426 dondu), guncelleyin"}
			case http.StatusConflict:
				return ErrAlreadyConnected
			case http.StatusTooManyRequests:
				return errTooManyAttempts
			}
		}
		a.noteAddrFail(addr)
		countConnectFail(ctx)
		return fmt.Errorf("baglanilamadi: %w", err)
	}
	defer conn.CloseNow()

	// Varsayilan 32 KB limit govde cerceveleri icin yetersiz (bkz. WSReadLimit).
	conn.SetReadLimit(protocol.WSReadLimit)

	if err := a.handshake(ctx, conn); err != nil {
		a.noteAddrFail(addr)
		countConnectFail(ctx)
		return fmt.Errorf("el sikismasi basarisiz: %w", err)
	}

	return a.readLoop(ctx, conn, slot.get())
}

// countConnectFail, basarisiz baglanti denemesini sayar (kapanis iptali sayilmaz).
func countConnectFail(ctx context.Context) {
	if ctx.Err() == nil {
		usage.Inc("connect_fail")
	}
}

// clientVersion, hello'da bildirilen GERCEK ikili surumu (ldflags). Bos ise "dev".
func (a *Agent) clientVersion() string {
	if a.Version == "" {
		return "dev"
	}
	return a.Version
}

func (a *Agent) handshake(ctx context.Context, conn *websocket.Conn) error {
	// Kabuklari her baglantida yeniden kesfet (arada yeni kabuk kurulmus olabilir).
	shells := discoverShells()
	a.mu.Lock()
	a.shells = shells
	a.mu.Unlock()

	// Zorven Apps: Docker erisimini her baglantida tazele; FeatureDeploy buna gore ilan edilir.
	if a.apps != nil {
		_ = a.apps.Check(ctx)
	}

	hello, err := protocol.Marshal(protocol.Hello{
		Type:            protocol.TypeHello,
		ClientVersion:   a.clientVersion(),
		ProtocolVersion: protocol.Version,
		AppKind:         a.AppKind,
		Platform:        runtime.GOOS + "/" + runtime.GOARCH,
		// Akis kontrolunu destekledigimizi bildir. Sunucu desteklemiyorsa
		// hello_ack'te geri onaylamaz ve eski davranis surer.
		Features:        append(a.helloFeatures(), protocol.FeatureDeviceUpdate),
		RequestedTarget: a.RequestedTarget,
		RequestedTTLSec: a.RequestedTTLSec,
		IsService:       a.IsService,
		Hostname:        deviceHostname(),
		IPs:             localIPs(),
		Metrics:         metrics.Collect(),
		Shells:          shells.List,
		DefaultShell:    shells.Default,
		PrevNode:        a.prevNodeHint(),
	}, protocol.TypeHello)
	if err != nil {
		return err
	}

	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := conn.Write(wctx, websocket.MessageText, hello); err != nil {
		return err
	}

	rctx, rcancel := context.WithTimeout(ctx, 10*time.Second)
	defer rcancel()
	_, data, err := conn.Read(rctx)
	if err != nil {
		return err
	}

	var ack protocol.HelloAck
	if err := json.Unmarshal(data, &ack); err != nil {
		return err
	}
	if ack.Type != protocol.TypeHelloAck {
		return fmt.Errorf("hello_ack bekleniyordu, alinan: %s", ack.Type)
	}

	a.noteConnected(ack)

	// Sunucunun ETKINLESTIRDIGI yetenekler. Eski sunucular Features gondermez
	// -> flowControl false kalir ve govde kredisiz gonderilir (eski davranis).
	a.flowControl = false
	a.screenInputStatus = false
	a.udpProbe = false
	a.httpTrailers = false
	a.posture = false
	a.deviceCert = false
	a.deviceChallenge = ack.DeviceChallenge
	a.devClientID = ack.ClientID
	a.screen2 = false
	a.screen2Layers = false
	a.screen2Stats = false
	a.screen2Video = false
	a.screen2Feedback = false
	a.screen2FPS60 = false
	a.screenCursor = false
	a.screenClipboard = false
	a.screenFiles = false
	a.screenClipboardImage = false
	a.screenInfo = false
	a.screenPing = false
	a.deviceUpdate = false
	var deviceSpecs bool
	var wgNet, wgRelay bool
	for _, f := range ack.Features {
		wgNet = wgNet || f == protocol.FeatureWGNet
		wgRelay = wgRelay || f == protocol.FeatureWGRelay
		if f == protocol.FeatureFlowControl {
			a.flowControl = true
		}
		if f == protocol.FeatureScreenInputStatus {
			a.screenInputStatus = true
		}
		if f == protocol.FeatureUDPProbe {
			a.udpProbe = true
		}
		if f == protocol.FeatureHTTPTrailers {
			a.httpTrailers = true
		}
		if f == protocol.FeaturePosture {
			a.posture = !a.NoPosture
		}
		if f == protocol.FeatureDeviceCert {
			a.deviceCert = !a.NoPosture
		}
		if f == protocol.FeatureScreen2 {
			a.screen2 = true
		}
		if f == protocol.FeatureScreen2Layers {
			a.screen2Layers = true
		}
		if f == protocol.FeatureScreen2Stats {
			a.screen2Stats = true
		}
		if f == protocol.FeatureScreen2Feedback {
			a.screen2Feedback = true
		}
		if f == protocol.FeatureScreen2Video {
			a.screen2Video = true
		}
		if f == protocol.FeatureScreen2FPS60 {
			a.screen2FPS60 = true
		}
		if f == protocol.FeatureScreenCursor {
			a.screenCursor = true
		}
		if f == protocol.FeatureScreenClipboard {
			a.screenClipboard = true
		}
		if f == protocol.FeatureScreenFiles {
			a.screenFiles = true
		}
		if f == protocol.FeatureScreenClipboardImage {
			a.screenClipboardImage = true
		}
		if f == protocol.FeatureScreenInfo {
			a.screenInfo = true
		}
		if f == protocol.FeatureScreenPing {
			a.screenPing = true
		}
		deviceSpecs = deviceSpecs || f == protocol.FeatureDeviceSpecs
		if f == protocol.FeatureDeviceUpdate {
			a.deviceUpdate = true
		}
	}

	a.mu.Lock()
	a.deviceSpecs = deviceSpecs
	a.mu.Unlock()
	a.wgNet = wgNet && wgRelay && !a.NoNet

	// Uzak ayarlar (F15). Yerel tavanla sinirlanarak uygulanir; yerelde
	// kapali bir izni sunucu ACAMAZ (bkz. settings.go).
	a.settings.apply(ack.Settings, a.Log)

	a.heartbeatS = ack.HeartbeatIntervalS
	a.tunnels = ack.Tunnels
	if a.observ().onConnected(ack.Tunnels) {
		usage.Inc("reconnect")
	} else {
		usage.Inc("connect_ok")
		if a.RequestedTarget != "" {
			usage.Inc("share_open")
		}
	}
	a.confirmUpdate() // yeni surum sunucuya baglandi: geri alma isaretcisini sil
	tunnels := make([]Tunnel, 0, len(ack.Tunnels))
	for _, tn := range ack.Tunnels {
		tunnels = append(tunnels, Tunnel{Hostnames: tn.Hostnames, Target: tn.Target})
	}
	a.emit(Status{
		State:    StateConnected,
		Message:  "baglandi",
		ClientID: ack.ClientID,
		Tunnels:  tunnels,
	})

	a.Log.Info("el sikismasi basarili", "client", ack.ClientID, "session", ack.SessionID,
		"heartbeat_sn", ack.HeartbeatIntervalS, "tunel_sayisi", len(ack.Tunnels))

	if len(ack.Tunnels) == 0 {
		// Bilgi: tunelsiz istemci normaldir (ekran/terminal/Zorven Net icin tunel gerekmez).
		a.Log.Info("bu istemciye tanimli tunel yok; panelden ya da 'zorven http <port>' ile eklenebilir")
	}
	for _, t := range ack.Tunnels {
		a.Log.Info("tunel aktif", "adlar", strings.Join(t.Hostnames, ", "), "hedef", t.Target)
	}
	return nil
}

func (a *Agent) readLoop(parent context.Context, conn *websocket.Conn, cork *corkConn) error {
	// Baglanti basina baglam: readLoop donunce (kopma/yeniden baglanma) bu
	// baglantiya ait TUM goroutine'ler (udp istatistik, cihaz sertifikasi, durus,
	// keepalive, wg dugumu...) durur. Run'in baglami kullanilsaydi her yeniden
	// baglanmada bir takim goroutine birikirdi.
	ctx, cancelConn := context.WithCancel(parent)
	defer cancelConn()
	runCtx := parent
	if p := a.runCtx.Load(); p != nil {
		runCtx = *p
	}
	cs := newClientSession(conn, a.LocalURL, a.Log)
	cs.cork = cork
	cs.tm = a.observ().tm
	cs.flowControl = a.flowControl // el sikismada pazarlandi
	cs.screenInputStatus = a.screenInputStatus
	cs.udpProbe = a.udpProbe
	cs.httpTrailers = a.httpTrailers
	cs.originProto = NormalizeOriginProtocol(a.OriginProtocol)
	cs.screen2 = a.screen2
	cs.screen2Layers = a.screen2 && a.screen2Layers
	cs.screen2Stats = a.screen2 && a.screen2Stats
	cs.screen2Feedback = a.screen2 && a.screen2Feedback
	cs.screen2FPS60 = a.screen2 && a.screen2FPS60
	cs.screen2Video = a.screen2 && a.screen2Video
	cs.screenCursor = a.screenCursor
	cs.screenClipboard = a.screenClipboard && !a.NoClipboard
	cs.screenClipboardImage = cs.screenClipboard && a.screenClipboardImage && clipboardImageSupported()
	cs.screenInfo = a.screenInfo
	cs.screenPing = a.screenPing
	cs.screenFiles = a.screenFiles && !a.NoFileTransfer
	cs.onRequest = a.OnRequest
	cs.zapp = a.zapp
	cs.SetTargets(a.tunnels)
	if a.apps != nil {
		a.apps.attachSender(func(v any, t protocol.MessageType) error { return cs.sendControl(ctx, v, t) })
		defer a.apps.detachSender()
	}
	a.mu.Lock()
	shells := a.shells
	a.mu.Unlock()
	tm := newTerminalManager(cs, shells, a.TerminalPlainZsh, a.TerminalPlainBash)
	sm := newScreenManager(cs)
	fm := newFileManager(cs, a.Log, a.FileDir, a.FileMaxSize)

	a.mu.Lock()
	a.terminal = tm
	a.screen = sm
	a.curConn, a.curCS, a.curFM = conn, cs, fm
	a.curConnAt = time.Now()
	sendSpecs := a.deviceSpecs
	a.mu.Unlock()
	go a.keepalive(ctx, conn)
	if sendSpecs {
		go a.sendDeviceSpecs(ctx, cs) // toplama baglantiyi geciktirmez
	}

	// refreshSessions, terminal/ekran oturumu acilip kapandiginda son emiti
	// guncel sayilarla tekrarlar; boylece masaustu arayuzu anlik gorur.
	refreshSessions := func() {
		a.mu.Lock()
		s := a.lastStatus
		a.mu.Unlock()
		s.TerminalActive = tm.count()
		s.ScreenActive = sm.count()
		a.emit(s)
	}
	tm.onChanged = refreshSessions
	sm.onChanged = refreshSessions

	if cs.udpProbe {
		go cs.runUDPAgentStats(ctx)
	}
	if a.posture {
		if a.deviceCert && a.deviceChallenge != "" && a.devClientID != "" {
			if dm, err := newDeviceCertManager(deviceCertDir(), a.devClientID, a.Log, cs.requestDeviceCert); err != nil {
				a.Log.Warn("cihaz sertifikasi baslatilamadi", "hata", err)
			} else {
				dm.onNew = cs.kickPosture
				cs.devCert, cs.deviceChallenge = dm, a.deviceChallenge
				go dm.run(ctx)
			}
		}
		go cs.runPosture(ctx, realPostureEnv(a.clientVersion(), a.IsService))
	}

	// Zorven Net: wg dugumu (yalniz pazarlandiysa).
	var wn *wgnet.Node
	if a.wgNet {
		nctx, ncancel := context.WithCancel(ctx)
		defer ncancel()
		wn = a.startNet(nctx, cs)
		if wn != nil {
			a.netRT.set(nctx, wn)
			defer a.netRT.clear(wn)
			defer wn.Close()
		}
	}

	defer func() {
		a.mu.Lock()
		a.terminal = nil
		a.screen = nil
		if a.curConn == conn {
			a.curConn, a.curCS, a.curFM = nil, nil, nil
		}
		a.mu.Unlock()
		tm.closeAll()
		sm.closeAll()
		fm.closeAll()
		cs.closeAll()
		refreshSessions()
	}()

	idle := idleTimeout(a.heartbeatS)
	for {
		// Sunucu duzenli ping yollar; uzun sure HICBIR sey gelmiyorsa baglanti
		// yari olu (NAT/ag kopmasi) demektir. Bu kontrol olmadan Read, isletim
		// sisteminin TCP zaman asimina (dakikalar-saatler) kadar bloklanir ve
		// istemci "bagli" gorunup tunel calismazdi.
		rctx, rcancel := context.WithTimeout(ctx, idle)
		typ, data, err := conn.Read(rctx)
		idleHit := rctx.Err() == context.DeadlineExceeded && ctx.Err() == nil
		rcancel()
		if err != nil {
			if idleHit {
				return fmt.Errorf("sunucudan %s boyunca veri gelmedi (baglanti yari olu)", idle)
			}
			// Upgrade + handshake ile Hub.Register arasindaki yaris: iki instance
			// ayni anda baglanirsa ikisi de upgrade'i gecer, sonra biri
			// Hub.Register'da kaybeder ve sunucu onu "already connected"
			// (StatusPolicyViolation) ile kapatir. Bu baglanti Dial'dan SONRA
			// koptugu icin 409 olarak algilanmaz; kalici hata sayilmazsa istemci
			// bosuna backoff'lu reconnect dongusune girer. On-kontrol yolundaki
			// (handler.go:83) 409 ile ayni sekilde: aninda net mesajla cik.
			var ce websocket.CloseError
			if errors.As(err, &ce) && ce.Code == websocket.StatusPolicyViolation &&
				strings.Contains(ce.Reason, "already connected") {
				return ErrAlreadyConnected
			}
			if errors.Is(err, context.Canceled) {
				return nil
			}
			status := websocket.CloseStatus(err)
			if status == websocket.StatusNormalClosure || status == websocket.StatusGoingAway {
				// Kapanis cercevesini sunucu yolladi (ajan kendi kapattiginda
				// CloseNow kullanir, cerceve yollamaz).
				return errServerClosing
			}
			return err
		}

		if typ == websocket.MessageBinary {
			frame, derr := protocol.DecodeBodyFrame(data)
			if derr != nil {
				a.Log.Warn("bozuk govde cercevesi", "hata", derr)
				continue
			}
			if frame.FrameType == protocol.FrameScreen {
				continue // sunucu screen2 karesi gondermez; yok say
			}
			if frame.FrameType == protocol.FrameClipImage {
				if cs.screenClipboardImage && a.settings.screenAllowed() && !a.NoClipboard {
					sm.clipImageChunk(frame)
				}
				continue
			}
			if frame.FrameType == protocol.FrameFile {
				if cs.screenFiles && a.settings.screenAllowed() {
					fm.data(ctx, frame.ReqID, frame.Payload)
				}
				continue
			}
			if frame.FrameType == protocol.FrameWG {
				if wn != nil {
					wn.HandleFrame(frame.ReqID, frame.Payload)
				}
				continue
			}
			if frame.FrameType == protocol.FrameWSData {
				cs.routeWSData(frame.ReqID, frame.Payload)
				continue
			}
			if frame.FrameType == protocol.FrameStreamData || frame.FrameType == protocol.FrameDatagram {
				cs.routeStreamData(frame.FrameType, frame.ReqID, frame.Payload)
				continue
			}
			cs.routeBody(frame)
			continue
		}

		mt, err := protocol.PeekType(data)
		if err != nil {
			a.Log.Warn("cozulemeyen mesaj", "hata", err)
			continue
		}

		switch mt {
		case protocol.TypeUpdateAvailable:
			// Sunucu yeni surum yayinladi: manifest'i kontrol et (arka planda,
			// okuma dongusunu bloklamadan). maybeUpdate kendi icinde serilesir.
			a.Log.Info("sunucu guncelleme sinyali gonderdi")
			go a.maybeUpdate(runCtx, "sunucu-push")

		case protocol.TypePing:
			// metrics_interval_sec (F15): aralik dolmadan yeniden toplanmaz.
			m := cachedMetrics(a.settings, time.Now(), metrics.Collect)
			if err := cs.sendControl(ctx, protocol.Pong{
				Type:    protocol.TypePong,
				TS:      time.Now().UTC(),
				Metrics: m,
			}, protocol.TypePong); err != nil {
				return fmt.Errorf("pong gonderilemedi: %w", err)
			}
			a.Log.Debug("ping/pong", "cpu", m.CPUPercent, "mem", m.MemoryPercent)

		case protocol.TypeUDPProbe:
			// Yalniz pazarlandiysa yanki doner; sunucu zaten pazarlanmadan yollamaz.
			if cs.udpProbe {
				var pr protocol.UDPProbe
				if err := json.Unmarshal(data, &pr); err == nil {
					cs.echoUDPProbe(ctx, pr)
				}
			}

		case protocol.TypeNetRegistered, protocol.TypeNetMap, protocol.TypeNetShareResult, protocol.TypeNetError,
			protocol.TypeNetPunch:
			if wn != nil {
				wn.HandleControl(ctx, mt, data)
			}

		case protocol.TypeHTTPRequest:
			var req protocol.HTTPRequest
			if err := json.Unmarshal(data, &req); err != nil {
				a.Log.Warn("http_request cozulemedi", "hata", err)
				continue
			}
			a.Log.Debug("istek alindi",
				"req_id", req.ReqID, "metot", req.Method, "yol", req.Path)
			cs.handleRequest(ctx, req)

		case protocol.TypeWSOpen:
			var m protocol.WSOpen
			if err := json.Unmarshal(data, &m); err != nil {
				a.Log.Warn("ws_open cozulemedi", "hata", err)
				continue
			}
			go cs.handleWSOpen(m)

		case protocol.TypeWSClose:
			var m protocol.WSClose
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			cs.handleWSClose(m.ReqID)

		case protocol.TypeStreamOpen:
			var m protocol.StreamOpen
			if err := json.Unmarshal(data, &m); err != nil {
				a.Log.Warn("stream_open cozulemedi", "hata", err)
				continue
			}
			go cs.handleStreamOpen(m)

		case protocol.TypeStreamClose:
			var m protocol.StreamClose
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			cs.handleStreamClose(m.ReqID)

		case protocol.TypeTerminalOpen:
			var m protocol.TerminalOpen
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			// Etkin izin = yerel tavan VE uzak ayar (F15). Yerelde kapali
			// olan izni sunucu acamaz.
			if !a.settings.terminalAllowed() {
				a.Log.Warn("terminal acma istegi reddedildi (izin kapali)", "session", m.SessionID)
				tm.sendExit(ctx, m.SessionID, 1, "terminal erisimi bu istemcide kapatilmistir")
				continue
			}
			a.Log.Info("uzak terminal acildi", "session", m.SessionID)
			tm.open(ctx, m)
			refreshSessions()

		case protocol.TypeTerminalInput:
			var m protocol.TerminalInput
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if !a.settings.terminalAllowed() {
				continue
			}
			tm.input(m)

		case protocol.TypeTerminalResize:
			var m protocol.TerminalResize
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if !a.settings.terminalAllowed() {
				continue
			}
			tm.resize(m)

		case protocol.TypeTerminalClose:
			var m protocol.TerminalClose
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			tm.closeSession(m.SessionID)
			refreshSessions()

		case protocol.TypeScreenOpen:
			var m protocol.ScreenOpen
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			// Etkin izin = yerel tavan VE uzak ayar (F15).
			if !a.settings.screenAllowed() {
				a.Log.Warn("ekran paylasim istegi reddedildi (izin kapali)", "session", m.SessionID)
				sm.sendError(ctx, m.SessionID, "ekran paylasimi bu istemcide kapatilmistir")
				continue
			}
			a.Log.Info("uzak ekran acildi", "session", m.SessionID)
			sm.open(ctx, m)
			refreshSessions()

		case protocol.TypeScreenInput:
			var m protocol.ScreenInput
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if !a.settings.screenAllowed() {
				continue
			}
			sm.input(m)

		case protocol.TypeScreen2Keyframe:
			var m protocol.Screen2Keyframe
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			sm.screen2Keyframe(m.SessionID)

		case protocol.TypeScreen2Layers:
			var m protocol.Screen2Layers
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			sm.screen2Layers(m)

		case protocol.TypeScreen2Feedback:
			if !cs.screen2Feedback {
				continue
			}
			var m protocol.Screen2Feedback
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			sm.screen2Feedback(m)

		case protocol.TypeScreen2Video:
			if !cs.screen2Video {
				continue
			}
			if m, ok := parseScreen2Video(data); ok {
				sm.screen2Video(m)
			}

		case protocol.TypeScreen2Settings:
			var m protocol.Screen2Settings
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			sm.screen2Settings(m)

		case protocol.TypeScreenClipboard:
			var m protocol.ScreenClipboard
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if !a.settings.screenAllowed() || a.NoClipboard {
				continue
			}
			sm.clipboardSet(m)

		case protocol.TypeScreenPing:
			// Yalniz pazarlandiysa yanit verilir (sunucu zaten pazarlanmadan yollamaz).
			if !cs.screenPing {
				continue
			}
			var m protocol.ScreenPing
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			_ = cs.sendControl(ctx, protocol.ScreenPong{Type: protocol.TypeScreenPong, T: m.T}, protocol.TypeScreenPong)

		case protocol.TypeScreenClipboardWatch:
			var m protocol.ScreenClipboardWatch
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if !a.settings.screenAllowed() || a.NoClipboard {
				continue
			}
			sm.clipboardWatch(m)

		case protocol.TypeFileOpen:
			var m protocol.FileOpen
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if !cs.screenFiles || !a.settings.screenAllowed() {
				fm.nack(ctx, m.XferID, protocol.FileErrDisabled, "dosya aktarimi bu istemcide kapatilmistir")
				continue
			}
			fm.open(ctx, m)

		case protocol.TypeFileAck:
			var m protocol.FileAck
			if json.Unmarshal(data, &m) == nil && cs.screenFiles {
				fm.ack(m)
			}

		case protocol.TypeFileEnd:
			var m protocol.FileEnd
			if json.Unmarshal(data, &m) == nil && cs.screenFiles {
				fm.end(ctx, m)
			}

		case protocol.TypeFileAbort:
			var m protocol.FileAbort
			if json.Unmarshal(data, &m) == nil && cs.screenFiles {
				fm.abortFromPeer(m.XferID)
			}

		case protocol.TypeFileList:
			var m protocol.FileList
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if !cs.screenFiles || !a.settings.screenAllowed() {
				_ = cs.sendControl(ctx, protocol.FileListResult{Type: protocol.TypeFileListResult, ReqID: m.ReqID,
					Code: protocol.FileErrDisabled}, protocol.TypeFileListResult)
				continue
			}
			go fm.list(ctx, m)

		case protocol.TypeScreenClose:
			var m protocol.ScreenClose
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			sm.closeSession(m.SessionID)
			refreshSessions()

		case protocol.TypeCancel:
			var c protocol.Cancel
			if err := json.Unmarshal(data, &c); err != nil {
				continue
			}
			cs.cancelRequest(c.ReqID, c.Reason)

		case protocol.TypeWindowUpdate:
			// Sunucu yanit govdesini tuketti; o istek icin kredi iade ediyor.
			var wu protocol.WindowUpdate
			if err := json.Unmarshal(data, &wu); err != nil {
				continue
			}
			cs.windows.add(wu.ReqID, wu.Increment)

		case protocol.TypeDeviceCert:
			var dc protocol.DeviceCert
			if err := json.Unmarshal(data, &dc); err == nil {
				select {
				case cs.certReply <- dc:
				default:
				}
			}

		case protocol.TypeConfigUpdate:
			var cu protocol.ConfigUpdate
			if err := json.Unmarshal(data, &cu); err != nil {
				a.Log.Warn("config_update cozulemedi", "hata", err)
				continue
			}
			// Ayar degisikligi de ayni mesajla gelir (F15).
			a.settings.apply(cu.Settings, a.Log)
			// Kaldirilan / hedefi degisen tunellerin acik WS ve ham akis
			// baglantilari eski hedefte acik kalmasin.
			cs.closeTunnelConns(cs.SetTargets(cu.Tunnels))
			a.observ().setTunnels(cu.Tunnels)
			// Guncel tunel listesini arayuze YENIDEN YAY: masaustu app panelde
			// tunel eklenince/silinince listeyi anlik tazelesin (aksi halde
			// yalnizca ilk baglantidaki tuneller gorunurdu).
			a.tunnels = cu.Tunnels
			newTunnels := make([]Tunnel, 0, len(cu.Tunnels))
			for _, tn := range cu.Tunnels {
				newTunnels = append(newTunnels, Tunnel{Hostnames: tn.Hostnames, Target: tn.Target})
			}
			a.mu.Lock()
			cfgStatus := a.lastStatus
			a.mu.Unlock()
			cfgStatus.Tunnels = newTunnels
			a.emit(cfgStatus)
			a.Log.Info("tunel yapilandirmasi guncellendi", "tunel_sayisi", len(cu.Tunnels))
			for _, tn := range cu.Tunnels {
				a.Log.Info("tunel aktif", "adlar", strings.Join(tn.Hostnames, ", "), "hedef", tn.Target)
			}

		case protocol.TypeDeployApply:
			var m protocol.DeployApply
			if err := json.Unmarshal(data, &m); err != nil {
				a.Log.Warn("deploy_apply cozulemedi", "hata", err)
				continue
			}
			if a.apps == nil {
				a.rejectDeployDisabled(ctx, cs, m.AppID, m.DeploymentID)
				continue
			}
			go a.apps.Apply(runCtx, m)

		case protocol.TypeDeployAction:
			var m protocol.DeployAction
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if a.apps == nil {
				a.rejectDeployDisabled(ctx, cs, m.AppID, m.DeploymentID)
				continue
			}
			go a.apps.Action(runCtx, m)

		case protocol.TypeDeployLogsSub:
			var m protocol.DeployLogsSub
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			if a.apps != nil {
				a.apps.logs.handle(ctx, m)
			}

		case protocol.TypeBye:
			var b protocol.Bye
			json.Unmarshal(data, &b)
			a.Log.Info("sunucu baglantiyi sonlandirdi", "neden", b.Reason)
			// Kalici hata yalniz yapisal kodla (ya da eski sunucularin acik
			// "token ..." on ekiyle) anlasilir; serbest metinde "token" gecmesi yetmez.
			if b.Code == protocol.ByeCodeAuthRevoked || strings.HasPrefix(strings.ToLower(b.Reason), "token ") {
				return &FatalError{Msg: "sunucu token'i gecersiz kildi: " + b.Reason}
			}
			if b.Code == protocol.ByeCodeReplaced {
				return errReplaced
			}
			return nil

		default:
			a.Log.Warn("beklenmeyen mesaj tipi", "tip", mt)
		}
	}
}

// backoffShouldReset, bir baglantinin "saglikli" sayilip backoff'un
// sifirlanacagi esigi (30 sn) uygular.
func backoffShouldReset(connected time.Duration) bool {
	return connected >= 30*time.Second
}

// idleTimeout, bosta zaman asimini hesaplar: 3 ping araligi (sunucunun kendi
// heartbeat esigiyle ayni), alt sinir 90 sn. Aralik bilinmiyorsa 30 sn varsayilir.
func idleTimeout(heartbeatS int) time.Duration {
	if heartbeatS <= 0 {
		heartbeatS = 30
	}
	d := time.Duration(heartbeatS) * 3 * time.Second
	if d < 90*time.Second {
		d = 90 * time.Second
	}
	return d
}

// CloseSessions, tüm aktif uzak terminal ve ekran oturumlarını anında sonlandırır.
func (a *Agent) CloseSessions() {
	a.mu.Lock()
	tm := a.terminal
	sm := a.screen
	a.mu.Unlock()

	if tm != nil {
		tm.closeAll()
	}
	if sm != nil {
		sm.closeAll()
	}
}

// noteAddrFail / noteConnected / prevNodeHint: dugum defteri kancalari
// (sabit sunucuda defter yoktur, hepsi etkisizdir).
func (a *Agent) noteAddrFail(addr string) {
	if b := a.book(); b != nil {
		b.markFail(addr)
	}
}

func (a *Agent) curAttempt() string {
	a.attemptMu.Lock()
	defer a.attemptMu.Unlock()
	return a.attemptAdr
}

func (a *Agent) noteConnected(ack protocol.HelloAck) {
	if b := a.book(); b != nil {
		b.connected(a.curAttempt(), ack)
	}
}

func (a *Agent) prevNodeHint() string {
	if b := a.book(); b != nil {
		return b.prevNodeFor(a.curAttempt())
	}
	return ""
}
