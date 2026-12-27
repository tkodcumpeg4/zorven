package main

// serve komutunun bayraklari. Bayrak degerleri serveFlags'te toplanir; serverDeps bunu gomer,
// boylece wire_*.go adimlari bayraklara d.addr, d.platformDomain gibi erisir. Yeni bayrak:
// alani buraya ekle, registerServeFlags'te tanimla, bir ortam degiskeni karsiligi varsa
// ilgili wire_*.go adiminda "bayrak > env" sirasiyla (firstNonEmpty) coz.

import (
	"github.com/spf13/cobra"
	"github.com/tkodcumpeg4/zorven/server/ingress"
)

type serveFlags struct {
	// addr, ana dinleme adresi (--addr; vars. :8443).
	addr string
	// tlsCert / tlsKey, sunucu TLS sertifika ve anahtar dosyalari.
	tlsCert, tlsKey string
	// httpAddr, doluysa HTTP->HTTPS yonlendirme (+ ACME HTTP-01) dinleyicisi.
	httpAddr string
	// acmeEmail, Let's Encrypt hesabi e-postasi (ozel alan adi sertifikalari).
	acmeEmail string
	// controlHosts, kontrol duzlemi (panel/API) hostlari; digerleri tunele gider.
	controlHosts []string
	// marketingHosts, tanitim sitesi hostlari; bos ise platform alan adindan turetilir (wireSites).
	marketingHosts []string
	// allowInsecure, TLS'siz calismaya izin verir (yalniz lokal gelistirme).
	allowInsecure bool
	// adminKey, yonetici anahtari; bos ise env/DB/yeni uret (wireAdminKey).
	adminKey string
	// authRate/authBurst: tunel istemcisi kimlik denemesi sinirlayicisi (IP basina).
	authRate  float64
	authBurst int
	// reqRate/reqBurst: tunel basina istek siniri.
	reqRate  float64
	reqBurst int
	// adminRate/adminBurst: yonetim API'si IP basina istek siniri.
	adminRate  float64
	adminBurst int
	// github*: GitHub OAuth App ayarlari (bayrak > env; wireSessions).
	githubClientID, githubClientSecret, githubBaseURL string
	// githubAllow, GitHub ile girise izinli kullanici adlari.
	githubAllow []string
	// platformDomain, kiraci alt alanlarinin uretildigi alan adi (bayrak > ZORVEN_PLATFORM_DOMAIN).
	platformDomain string
	// tunnelDomain, tunel adlarinin ikinci (icerik) alan adi; bos = kapali (bayrak > ZORVEN_TUNNEL_DOMAIN).
	tunnelDomain string
	// authUpstream, Better Auth (Nitro) adresi.
	authUpstream string
	// analyticsUpstream, Umami adresi.
	analyticsUpstream string
}

// registerServeFlags, serve komutunun tum bayraklarini tanimlar (sira ve metinler `serve --help` ciktisini belirler).
func registerServeFlags(cmd *cobra.Command, f *serveFlags) {
	cmd.Flags().StringVar(&f.addr, "addr", ":8443", "dinlenecek adres")
	cmd.Flags().StringSliceVar(&f.controlHosts, "control-host", ingress.DefaultControlHosts,
		"kontrol duzlemi hostname(ler)i; diger TUM hostname'ler tunele yonlendirilir")
	cmd.Flags().StringSliceVar(&f.marketingHosts, "marketing-host", nil,
		"tanitim sitesinin gosterilecegi host(lar) (or. zorven.app,www.zorven.app); "+
			"bos ise platform domaini + www'dan turetilir (env: ZORVEN_MARKETING_HOST)")
	cmd.Flags().StringVar(&f.platformDomain, "platform-domain", "",
		"kiraci subdomainlerinin uretilecegi domain (or. zorven.app); "+
			"bos ise subdomain tahsisi kapali")
	cmd.Flags().StringVar(&f.tunnelDomain, "tunnel-domain", "",
		"tunel adlarinin ek olarak yanit verdigi ve gosterildigi icerik alan adi (or. zorven.dev); "+
			"bos ise kapali (env: ZORVEN_TUNNEL_DOMAIN)")
	cmd.Flags().StringVar(&f.tlsCert, "tls-cert", "", "TLS sertifika dosyasi")
	cmd.Flags().StringVar(&f.tlsKey, "tls-key", "", "TLS anahtar dosyasi")
	cmd.Flags().StringVar(&f.adminKey, "admin-key", "",
		"admin anahtari; verilmezse ZORVEN_ADMIN_KEY, o da yoksa ilk calistirmada uretilir")
	cmd.Flags().BoolVar(&f.allowInsecure, "allow-insecure", false,
		"TLS olmadan calismaya izin ver (YALNIZCA lokal gelistirme)")
	cmd.Flags().Float64Var(&f.authRate, "auth-rate", 10.0/60.0,
		"IP basina saniyedeki kimlik dogrulama denemesi (varsayilan: dakikada 10)")
	cmd.Flags().IntVar(&f.authBurst, "auth-burst", 10,
		"IP basina ani kimlik dogrulama denemesi kapasitesi")
	cmd.Flags().Float64Var(&f.adminRate, "admin-rate", 10,
		"yonetim API'si icin IP basina saniyedeki istek siniri")
	cmd.Flags().IntVar(&f.adminBurst, "admin-burst", 40,
		"yonetim API'si icin ani istek kapasitesi")
	// NOT: Modern web uygulamalari (ozellikle Vite/Nuxt/Next dev sunuculari)
	// tek bir sayfa yuklemesinde yuzlerce modul/asset istegini AYNI ANDA yapar.
	// Dusuk bir burst (eski varsayilan 200) bu istekleri 429 ile reddeder ve
	// site "yarim yuklenir" — hatta 429 govdesi JS modulu olarak parse edilip
	// SyntaxError'a yol acar. Bu yuzden varsayilan cok daha comert tutuldu;
	// amac hala kotu niyetli seli engellemek, mesru bir siteyi degil.
	cmd.Flags().Float64Var(&f.reqRate, "req-rate", 2000,
		"tunel basina saniyedeki istek siniri")
	cmd.Flags().IntVar(&f.reqBurst, "req-burst", 4000,
		"tunel basina ani istek kapasitesi")
	cmd.Flags().StringVar(&f.httpAddr, "http-addr", "",
		"verilirse bu adreste duz HTTP dinlenir ve tum istekler HTTPS'e 301 ile yonlendirilir (or: :80)")
	cmd.Flags().StringVar(&f.githubClientID, "github-client-id", "",
		"GitHub OAuth App Client ID (env: ZORVEN_GITHUB_CLIENT_ID)")
	cmd.Flags().StringVar(&f.githubClientSecret, "github-client-secret", "",
		"GitHub OAuth App Client Secret (env: ZORVEN_GITHUB_CLIENT_SECRET)")
	cmd.Flags().StringSliceVar(&f.githubAllow, "github-allow", nil,
		"GitHub ile girisine izin verilen kullanici adlari (virgulle; env: ZORVEN_GITHUB_ALLOW)")
	cmd.Flags().StringVar(&f.githubBaseURL, "github-base-url", "",
		"OAuth callback icin sabit taban URL (or. https://sunucu:8443); bos ise istekten turetilir (env: ZORVEN_GITHUB_BASE_URL)")
	cmd.Flags().StringVar(&f.authUpstream, "auth-upstream", "",
		"Better Auth (Nitro) sunucu adresi (env: ZORVEN_AUTH_UPSTREAM; or. http://localhost:3000)")
	cmd.Flags().StringVar(&f.analyticsUpstream, "analytics-upstream", "",
		"Analytics (Umami) sunucu adresi; /_a/* buraya proxy'lenir (env: ZORVEN_ANALYTICS_UPSTREAM; or. http://umami:3000)")
	cmd.Flags().StringVar(&f.acmeEmail, "acme-email", "",
		"Let's Encrypt / ACME hesabi icin e-posta adresi (custom domainler icin; env: ZORVEN_ACME_EMAIL)")
}
