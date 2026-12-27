// Command zorven-server, tunel sunucusudur.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/tkodcumpeg4/zorven/server/api"
	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/internal/envnum"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/rawproxy"
	"github.com/tkodcumpeg4/zorven/server/sqliteimport"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
	"github.com/tkodcumpeg4/zorven/server/tlscert"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

var (
	dbDSN     string
	logLevel  string
	logFormat string

	// tenantID, CLI komutlarinin hangi kiraci adina calisacagi.
	// Kimlik dogrulama henuz kiraci secmiyor (Plan 3); varsayilan kiraci.
	tenantID string
)

// buildVersion, sunucu ikilisinin derleme surumu (git describe / kisa commit + tarih).
// Derlemede gomulur: -ldflags "-X main.buildVersion=..." (scripts/build-server.sh,
// deploy/Dockerfile). Neden ayri: protocol.Version tel protokolunun surumudur ve
// her derlemede ayni kalir; hangi ikilinin calistigini (zorven_build_info, health,
// baslangic logu) o soyleyemez. Elle derlenen ikili "dev" gosterir.
var buildVersion = "dev"

func main() {
	// Yerinde guncelleme ikilisi varsa surec en basta onunla degisir (bkz. reexec.go).
	startupOverride()
	err := newRootCmd().Execute()
	// SIGUSR2 ile yerinde guncelleme istendiyse duzgun kapanistan sonra yeni ikili exec edilir (donmez).
	reexecIfRequested()
	if err != nil {
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "zorven-server",
		Aliases:      []string{"zorven", "rpshell-server"},
		Short:        "Zorven tunel sunucusu",
		Version:      buildVersion + " (protokol " + protocol.Version + ")",
		SilenceUsage: true,
		// Bayrak varsayilani bos tutulur (--help ortamdaki parolayi gostermesin); bos ise
		// calisma aninda ortamdan okunur: bayrak > ortam.
		PersistentPreRun: func(*cobra.Command, []string) { dbDSN = firstNonEmpty(dbDSN, os.Getenv("ZORVEN_DB_DSN")) },
	}
	root.PersistentFlags().StringVar(&dbDSN, "db-dsn", "",
		"Postgres DSN (postgres://...); bos ise ZORVEN_DB_DSN ortam degiskeni kullanilir")
	root.PersistentFlags().StringVar(&logLevel, "log-level", "info", "debug | info | warn | error")
	root.PersistentFlags().StringVar(&logFormat, "log-format", firstNonEmpty(os.Getenv("ZORVEN_LOG_FORMAT"), "text"), "text | json (ZORVEN_LOG_FORMAT)")

	root.AddCommand(serveCmd(), clientCmd(), tunnelCmd(), certCmd(), adminKeyCmd(), importCmd(), tunnelDomainReportCmd())

	return root
}

// --- serve -----------------------------------------------------------------

func serveCmd() *cobra.Command {
	f := &serveFlags{}
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Tunel sunucusunu baslatir",
		RunE: func(cmd *cobra.Command, _ []string) error {
			app := newServerDeps(cmd, f)
			defer app.runExit()
			// Adim SIRASI davranis geregidir (log satirlari, arka plan isi baslatma ve kapanis sirasi);
			// bagimliliklar icin docs/mimari-baslatma.md. Hata veren adim sunucuyu baslatmaz.
			for _, step := range []func() error{
				app.wireStore,            // gunlukcu, depo
				app.requireTLS,           // TLS fail-closed
				app.wireLifecycle,        // sinyal/arka plan baglamlari
				app.wireCore,             // hub, is kapisi, hiz sinirlayicilari
				app.wireRouter,           // yonlendirici, Geo/IP, saglik denetleyicisi
				app.wireRequestLogs,      // istek/erisim/MCP kayit hatlari
				app.wireRetention,        // log saklama temizligi
				app.wireEntitlements,     // plan/yetki, bant genisligi
				app.wireSessions,         // harici giris, panel oturumlari
				app.wireNet,              // Zorven Net (WireGuard)
				app.wireAPIServer,        // yonetim API'si
				app.wireMailInbound,      // webmail gelen SMTP
				app.wirePortPool,         // rezerve port havuzu
				app.wireTunnelHandler,    // ajan WSS ucu, kontrol mux'i
				app.wireAPIJobs,          // uyari/alarm/yeniden degerlendirme
				app.wireAPIRoutes,        // API rotalari
				app.wireAdminKey,         // yonetici anahtari
				app.wireBetterAuth,       // Better Auth
				app.wireGuardedAPI,       // IP filtresi, kimlik ara katmani
				app.wireProxy,            // ingress isleyicisi
				app.wireDoor,             // web kapisi
				app.wireVisitor,          // ziyaretci OAuth/Basic/bot
				app.wireVisitorEvents,    // ziyaretci olaylari
				app.wireRawProxy,         // ham TCP/UDP dinleyicileri
				app.wireEphemeralSweeper, // gecici tunel supurucusu
				app.wireRawStats,         // UDP/TCP istatistikleri
				app.wireUpstreams,        // Better Auth/Umami proxy
				app.wireCaptcha,          // CAPTCHA
				app.wireSites,            // panel, tanitim sitesi
				app.wirePlatformHosts,    // platform hostlari
				app.wireMCP,              // OAuth AS, /mcp
				app.wireMux,              // ana istek dagiticisi
				app.wireServer,           // obs + http.Server
				app.wireTLS,              // sertifika yoneticisi, TLS yapilandirmasi
				app.wireRoutePoll,        // yonlendirme yoklamasi
				app.wireHTTPRedirect,     // :80 yonlendirme
			} {
				if err := step(); err != nil {
					return err
				}
			}
			return app.runServer()
		},
	}
	registerServeFlags(cmd, f)
	return cmd
}

// firstNonEmpty, verilen degerlerden ilk bos olmayani doner (bayrak > env icin).
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// --- client ----------------------------------------------------------------

// --- import-sqlite -----------------------------------------------------------

// importCmd, eski SQLite veritabanini Postgres'e tasir. TEK SEFERLIKTIR.
//
// Istemci token HASH'LERI ve id'ler AYNEN tasinir; boylece daha once kurulmus
// istemciler yeniden token girmeden calismaya devam eder.
func importCmd() *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:   "import-sqlite",
		Short: "Eski SQLite veritabanini Postgres'e tasir (tek seferlik)",
		Long: `Eski SQLite dosyasindaki istemci, tunel ve ayarlari Postgres'e kopyalar.

Istemci token hash'leri ve id'ler aynen korunur; kurulu istemciler yeniden
yapilandirma gerektirmez. Eski dosya DEGISTIRILMEZ (salt okunur).

Ornek:
  rpshell-server import-sqlite --from rpshell.db     --db-dsn "postgres://rpshell:rpshell@localhost:5432/rpshell"`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := sqliteimport.Read(from)
			if err != nil {
				return err
			}
			st, err := openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer st.Close()

			ctx := cmd.Context()
			for _, c := range d.Clients {
				if err := st.ImportClient(ctx, c); err != nil {
					return fmt.Errorf("istemci %s tasinamadi: %w", c.ID, err)
				}
			}
			for _, lt := range d.Tunnels {
				if err := st.ImportTunnel(ctx, lt.Tunnel); err != nil {
					return fmt.Errorf("tunel %s tasinamadi: %w", lt.Tunnel.ID, err)
				}
				// Eski semada hostname tunel satirindaydi; artik ayri tabloda.
				// 'legacy': platform ad kurallari bunlara uygulanmaz, boylece
				// "api.localhost" gibi mevcut adlar gocte kirilmaz.
				if lt.Hostname == "" {
					continue
				}
				_, err := st.AddHostname(ctx, store.DefaultTenantID, lt.Tunnel.ID,
					lt.Hostname, store.HostTypeLegacy)
				if err != nil && !errors.Is(err, store.ErrHostnameTaken) {
					return fmt.Errorf("hostname %s tasinamadi: %w", lt.Hostname, err)
				}
			}
			for k, v := range d.Settings {
				if err := st.SetSetting(ctx, k, v); err != nil {
					return fmt.Errorf("ayar %s tasinamadi: %w", k, err)
				}
			}

			fmt.Printf("Tasindi: %d istemci, %d tunel, %d ayar.\n",
				len(d.Clients), len(d.Tunnels), len(d.Settings))
			fmt.Println("Eski dosya degistirilmedi; dogruladiktan sonra elle silebilirsiniz.")
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "rpshell.db", "eski SQLite dosyasi")
	return cmd
}

func clientCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "client", Short: "Istemci yonetimi"}
	cmd.PersistentFlags().StringVar(&tenantID, "tenant", store.DefaultTenantID,
		"islemin yapilacagi kiraci id'si")

	cmd.AddCommand(&cobra.Command{
		Use:   "add <isim>",
		Short: "Yeni istemci olusturur ve token uretir",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer st.Close()

			full, tokenID, hash, err := auth.GenerateClient()
			if err != nil {
				return err
			}
			c, err := st.CreateClient(cmd.Context(), tenantID, args[0], tokenID, hash)
			if err != nil {
				return err
			}

			fmt.Printf("Istemci olusturuldu\n  id   : %s\n  isim : %s\n\n", c.ID, c.Name)
			fmt.Printf("Token (BIR KEZ gosterilir, sunucu yalnizca argon2 hash'ini sakladi):\n\n  %s\n\n", full)
			fmt.Printf("Baglanma komutu:\n  rpshell-client --server localhost:8443 --token %s --local http://localhost:8000\n", full)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "Istemcileri listeler",
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer st.Close()

			list, err := st.ListClients(cmd.Context(), tenantID)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				fmt.Println("Kayitli istemci yok.")
				return nil
			}
			fmt.Printf("%-16s %-20s %s\n", "ID", "ISIM", "OLUSTURMA")
			for _, c := range list {
				fmt.Printf("%-16s %-20s %s\n", c.ID, c.Name, c.CreatedAt.Format(time.RFC3339))
			}
			return nil
		},
	})

	return cmd
}

// --- tunnel ----------------------------------------------------------------

func tunnelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "tunnel", Short: "Tunel yonetimi"}
	cmd.PersistentFlags().StringVar(&tenantID, "tenant", store.DefaultTenantID,
		"islemin yapilacagi kiraci id'si")

	cmd.AddCommand(&cobra.Command{
		Use:   "add <hostname> <client-id> <target>",
		Short: "Yeni tunel eslestirmesi olusturur",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer st.Close()

			t, err := st.CreateTunnel(cmd.Context(), tenantID, args[1], args[2])
			if err != nil {
				return err
			}
			// CLI TAM hostname alir ve 'legacy' olarak baglar: platform
			// domaini burada bilinmez ve "api.localhost" gibi gelistirme
			// adlarinin calismasi gerekir. Platform isim-uzayi kurallari
			// dashboard/API tarafinda uygulanir.
			if _, err := st.AddHostname(cmd.Context(), tenantID, t.ID,
				args[0], store.HostTypeLegacy); err != nil {
				// Adsiz bir tunel geride birakmayalim: bu komutun tum amaci
				// hostname -> hedef eslestirmesi kurmak.
				if delErr := st.DeleteTunnel(cmd.Context(), tenantID, t.ID); delErr != nil {
					fmt.Fprintf(os.Stderr,
						"uyari: ad baglanamadi ve tunel %s temizlenemedi: %v\n", t.ID, delErr)
				}
				if errors.Is(err, store.ErrHostnameTaken) {
					return fmt.Errorf("%s zaten bir tunele bagli", args[0])
				}
				return err
			}
			fmt.Printf("Tunel olusturuldu: %s  %s -> %s\n", t.ID, args[0], t.Target)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "Tunelleri listeler",
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer st.Close()

			list, err := st.ListTunnels(cmd.Context(), tenantID)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				fmt.Println("Tanimli tunel yok.")
				return nil
			}
			// Adlar ayri tabloda; hepsini tek sorguda alip grupluyoruz.
			names, err := st.ListHostnames(cmd.Context(), tenantID)
			if err != nil {
				return err
			}
			byTunnel := make(map[string][]string, len(list))
			for _, n := range names {
				byTunnel[n.TunnelID] = append(byTunnel[n.TunnelID], n.FQDN)
			}

			fmt.Printf("%-16s %-34s %-16s %-28s %s\n", "ID", "ADLAR", "CLIENT", "HEDEF", "DURUM")
			for _, t := range list {
				durum := "aktif"
				if !t.Enabled {
					durum = "pasif"
				}
				adlar := strings.Join(byTunnel[t.ID], ", ")
				if adlar == "" {
					adlar = "(ad yok)"
				}
				fmt.Printf("%-16s %-34s %-16s %-28s %s\n", t.ID, adlar, t.ClientID, t.Target, durum)
			}
			return nil
		},
	})

	return cmd
}

// --- ortak -----------------------------------------------------------------

// openStore, Postgres baglantisini acar.
//
// SQLITE KALDIRILDI: cok kiracili ve ileride multi-node yon, paylasimli bir
// veritabani gerektiriyor; iki implementasyonu senkron tutmanin bakim maliyeti
// de gerekcesiz kalmisti. Eski SQLite verisi icin "import-sqlite" komutu var.
func openStore(ctx context.Context) (store.Store, error) {
	if dbDSN == "" {
		return nil, errors.New(`veritabani yapilandirilmadi.

  Postgres baslatin : docker compose -f docker-compose.dev.yml up -d
  Sonra calistirin  : --db-dsn "postgres://rpshell:rpshell@localhost:5432/rpshell"
  Ortam degiskeni   : ZORVEN_DB_DSN

Eski SQLite verisini tasimak icin:
  rpshell-server import-sqlite --from rpshell.db --db-dsn "postgres://..."`)
	}
	st, err := pgstore.Open(ctx, dbDSN)
	if err != nil {
		return nil, fmt.Errorf("postgres acilamadi: %w", err)
	}
	return st, nil
}

func newLogger() *slog.Logger {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(logLevel)); err != nil {
		lvl = slog.LevelInfo
	}
	l := slog.New(obs.CountingHandler(newLogHandler(os.Stderr, logFormat, lvl)))
	// A5 #11: paketlerdeki slog.Warn/Info (varsayilan logger) ve std log.Printf cagrilari
	// da ayni bicimde ve --log-level'e uyarak ciksin; aksi halde "2026/11/11 04:37 WARN"
	// gibi ikinci bir bicim olusuyor ve seviye filtresi isliyordu.
	slog.SetDefault(l)
	return l
}

// newLogHandler, --log-format'a gore slog isleyicisi: "json" (log toplayicilar
// icin satir basina bir JSON nesnesi; alan adlari koddaki slog anahtarlaridir, bkz.
// docs/operasyon-gozlemlenebilirlik.md) ya da "text" (varsayilan, eski bicim).
// Bilinmeyen deger text'e duser ve bir kez uyarilir: yanlis yazilmis bir bayrak
// sunucuyu acilmaz hale getirmemeli.
func newLogHandler(w io.Writer, format string, lvl slog.Level) slog.Handler {
	opts := &slog.HandlerOptions{Level: lvl}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		return slog.NewJSONHandler(w, opts)
	case "", "text":
		return slog.NewTextHandler(w, opts)
	}
	h := slog.NewTextHandler(w, opts)
	slog.New(h).Warn("bilinmeyen log bicimi, text kullaniliyor", "log_format", format)
	return h
}

// normalizeSecretKeyEnv, ZORVEN_SECRET_KEY'i dogrular (bos: dokunmaz; dolu ama gecersiz:
// hata) ve gecerli ama standart olmayan kodlamadaki (URL-safe/dolgusuz) anahtari standart
// base64'e cevirip ortama geri yazar. Neden: anahtari okuyan diger bilesenler yalniz
// standart base64 ile cozebilir; tek bicime cevirmek sessiz yarim sifrelemeyi onler.
func normalizeSecretKeyEnv(get func(string) string, set func(string, string) error) error {
	if err := pgstore.CheckSecretKeyEnv(get); err != nil {
		return err
	}
	raw := strings.TrimSpace(get("ZORVEN_SECRET_KEY"))
	if raw == "" {
		return nil
	}
	key, err := pgstore.ParseSecretKey(raw)
	if err != nil {
		return err
	}
	if std := base64.StdEncoding.EncodeToString(key); std != raw {
		return set("ZORVEN_SECRET_KEY", std)
	}
	return nil
}

// logMemoryLimit, etkin Go bellek sinirini (GOMEMLIMIT) ve varsa cgroup bellek sinirini
// baslangic loguna yazar. Otomatik ayar YAPILMAZ (bilincli: yeni bagimlilik yok ve
// sinir isletmecinin karari); amac compose'ta GOMEMLIMIT unutuldugunda logdan gorulmesi.
func logMemoryLimit(log *slog.Logger) {
	lim := debug.SetMemoryLimit(-1) // -1: degistirmeden oku
	attrs := []any{"gomemlimit_env", os.Getenv("GOMEMLIMIT") != ""}
	if lim == math.MaxInt64 {
		attrs = append(attrs, "gomemlimit", "sinirsiz")
	} else {
		attrs = append(attrs, "gomemlimit_mib", lim>>20)
	}
	if cg, ok := cgroupMemoryLimit(); ok {
		attrs = append(attrs, "cgroup_mib", cg>>20)
		if lim == math.MaxInt64 {
			log.Warn("cgroup bellek siniri var ama GOMEMLIMIT tanimsiz: cop toplayici sinira yaklasildigini bilmez", attrs...)
			return
		}
	}
	log.Info("bellek siniri", attrs...)
}

// cgroupMemoryLimit, cgroup v2 (memory.max) ya da v1 (memory.limit_in_bytes) sinirini okur.
func cgroupMemoryLimit() (int64, bool) {
	for _, p := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		v := strings.TrimSpace(string(b))
		if v == "max" {
			return 0, false
		}
		n, err := strconv.ParseInt(v, 10, 64)
		// v1 sinirsizda sayfa hizali dev bir deger yazar; 1 PiB ustu "sinir yok" sayilir.
		if err != nil || n <= 0 || n >= 1<<50 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// --- cert ------------------------------------------------------------------

func certCmd() *cobra.Command {
	var certPath, keyPath string
	var hosts []string

	cmd := &cobra.Command{
		Use:   "cert",
		Short: "Lokal gelistirme icin self-signed TLS sertifikasi uretir",
		Long: `Self-signed sertifika ve anahtar uretir (openssl gerekmez).

Uretilen sertifika kendi kendini imzalar; istemci --ca-cert ile guven
havuzuna ekleyerek --insecure kullanmadan baglanabilir.

UYARI: yalnizca lokal gelistirme icindir. Uretimde Let's Encrypt kullanin (R2).`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := tlscert.Generate(hosts, certPath, keyPath); err != nil {
				return err
			}
			gun := int(tlscert.Validity.Hours() / 24)
			fmt.Printf("Sertifika uretildi (%d gun gecerli)\n", gun)
			fmt.Printf("  sertifika : %s\n", certPath)
			fmt.Printf("  anahtar   : %s\n", keyPath)
			fmt.Printf("  hostname  : %s\n\n", strings.Join(hosts, ", "))
			fmt.Printf("Sunucu:\n  rpshell-server serve --tls-cert %s --tls-key %s\n\n", certPath, keyPath)
			fmt.Printf("Istemci:\n  rpshell-client --server localhost:8443 --ca-cert %s --token ...\n", certPath)
			return nil
		},
	}

	cmd.Flags().StringVar(&certPath, "cert", "certs/server.crt", "sertifika cikti yolu")
	cmd.Flags().StringVar(&keyPath, "key", "certs/server.key", "anahtar cikti yolu")
	cmd.Flags().StringSliceVar(&hosts, "host",
		[]string{"localhost", "127.0.0.1", "::1"},
		"sertifikanin kapsayacagi hostname/IP listesi")
	return cmd
}

// stripPort, Host basligindan port kismini atar.
func stripPort(host string) string {
	if strings.HasPrefix(host, "[") {
		if end := strings.LastIndex(host, "]"); end > 0 {
			return host[:end+1]
		}
	}
	if i := strings.LastIndex(host, ":"); i > 0 && !strings.Contains(host[i+1:], ":") {
		return host[:i]
	}
	return host
}

// httpsPortSuffix, standart 443 disinda bir portta dinleniyorsak yonlendirme
// hedefine ":port" ekler. Aksi halde tarayici yanlis porta gider.
func httpsPortSuffix(addr string) string {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return ""
	}
	port := addr[i+1:]
	if port == "" || port == "443" {
		return ""
	}
	return ":" + port
}

// --- admin-key --------------------------------------------------------------

func adminKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "admin-key",
		Short: "Admin anahtari yonetimi",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "reset",
		Short: "Yeni admin anahtari uretilmesini saglar (istemciler ve tuneller korunur)",
		Long: `Kayitli admin anahtarini siler. Sunucu bir sonraki baslatmada YENI bir
anahtar uretip bir kez ekrana yazdirir.

Anahtarin gizli kismi hicbir yerde saklanmadigi icin kaybedilen bir anahtar geri
getirilemez; tek cozum yenisini uretmektir. Istemciler ve tuneller etkilenmez.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := openStore(cmd.Context())
			if err != nil {
				return err
			}
			defer st.Close()

			ctx := cmd.Context()
			for _, k := range []string{store.SettingAdminTokenID, store.SettingAdminTokenHash} {
				if err := st.DeleteSetting(ctx, k); err != nil {
					return err
				}
			}

			fmt.Println("Admin anahtari sifirlandi.")
			fmt.Println("Sunucuyu yeniden baslatin; yeni anahtar bir kez ekrana yazdirilacak.")
			return nil
		},
	})
	return cmd
}

// udpLimitsOf, depodaki UDP ayarini rawproxy sinirlarina cevirir. Bos kayit
// (sifir degerler) rawproxy tarafinda guvenli varsayilanlara duser.
func udpLimitsOf(c store.TunnelUDP) rawproxy.UDPLimits {
	return rawproxy.UDPLimits{
		IdleTimeout: time.Duration(c.IdleTimeoutSec) * time.Second,
		MaxPacket:   c.MaxPacketBytes,
		MaxPPS:      c.MaxPPS,
		MaxFlowPPS:  c.MaxFlowPPS,
		MaxFlows:    c.MaxFlows,
	}
}

// captchaPublic, kimliksiz CAPTCHA uclari mi (api.IsCaptchaPublicPath + preflight).
func captchaPublic(path string) bool {
	ok, _ := api.IsCaptchaPublicPath(path)
	return ok
}

// splitCSV, virgulle ayrilmis listeyi kirpip bos ogeleri atarak boler.
func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// envIntDefault, tamsayi ortam degiskenini okur; bos ise def, gecersiz/negatif/asiri
// buyuk ise WARN + def (envnum ortak kurali). 0 gecerlidir (UDP PPS icin sinirsiz).
func envIntDefault(name string, def int) int {
	return envnum.Int(os.Getenv, name, def, 0, 1<<30)
}
