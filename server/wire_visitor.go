package main

// Baslatma adimlari: ziyaretci OAuth / Basic / bot korumasi.

import (
	"os"
	"strings"

	"github.com/tkodcumpeg4/zorven/server/botguard"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/visitorauth"
)

// wireVisitor, ziyaretci OAuth/Basic/bot korumasi anahtarlarini ve visitorauth.Manager'i kurar,
// sonra ingress isleyicisini obs.Instrument ile sarar.
func (app *serverDeps) wireVisitor() error {
	// Ziyaretçi OAuth (tünel mode=oauth): tünel arkasındaki servise erişen
	// dış kullanıcıları Google/GitHub ile doğrular. İmza sırrı ve en az bir
	// sağlayıcı creds'i yoksa kendiliğinden devre dışı (oauth modu fail-closed).
	var visitorWarn bool
	var secErr error
	app.visitorSecret, visitorWarn, secErr = resolveVisitorSecret(
		os.Getenv("BETTER_AUTH_SECRET"), app.apiSrv.PlatformDomain)
	if secErr != nil {
		return secErr
	}
	if visitorWarn {
		app.log.Warn("BETTER_AUTH_SECRET tanimli degil; yalniz gelistirme icin sabit ziyaretci anahtari kullaniliyor")
	}
	app.visitorHost = strings.TrimSpace(os.Getenv("ZORVEN_VISITOR_AUTH_HOST"))
	if app.visitorHost == "" && app.apiSrv.PlatformDomain != "" {
		app.visitorHost = "app." + app.apiSrv.PlatformDomain
	}
	app.visitorMgr = visitorauth.New(deriveKey([]byte(app.visitorSecret), keyPurposeVisitor), app.visitorHost,
		map[string]*visitorauth.Provider{
			"google": {
				Name:         "google",
				ClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
				ClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
				AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
				TokenURL:     "https://oauth2.googleapis.com/token",
				UserInfoURL:  "https://openidconnect.googleapis.com/v1/userinfo",
				Scopes:       "openid email profile",
			},
			"github": {
				Name:         "github",
				ClientID:     os.Getenv("GITHUB_CLIENT_ID"),
				ClientSecret: os.Getenv("GITHUB_CLIENT_SECRET"),
				AuthURL:      "https://github.com/login/oauth/authorize",
				TokenURL:     "https://github.com/login/oauth/access_token",
				UserInfoURL:  "https://api.github.com/user",
				Scopes:       "read:user user:email",
			},
		},
		func(host string) (string, []byte, bool, bool) {
			hr, ok := app.router.Lookup(host)
			if !ok {
				return "", nil, false, false
			}
			return hr.AccessMode, hr.AccessConfig, hr.AccessEnabled, true
		},
		app.log,
	)
	app.proxy.Visitor = app.visitorMgr
	app.proxy.BasicSecret = deriveKey([]byte(app.visitorSecret), keyPurposeBasicAuth)
	// Bot korumasi (B1-B3): __zv_bot cerezi ve PoW sorgusu icin ayri amac anahtari
	// (botguard bunu cerez/sorgu olarak ikiye boler); TLS parmak izi deposu.
	app.proxy.BotKey = deriveKey([]byte(app.visitorSecret), keyPurposeBot)
	app.proxy.TLSFP = botguard.NewTLSFPStore()
	app.doorSvc.TokenKey = deriveKey([]byte(app.visitorSecret), keyPurposeDoorAddr)
	app.proxy.AccessEvents = app.accessPersister
	app.proxyObs = obs.Instrument(app.proxy)
	return nil
}

// wireVisitorEvents, ziyaretci olaylarini ingress kaydina baglar ve ziyaretci OAuth durumunu loglar.
func (app *serverDeps) wireVisitorEvents() error {
	app.visitorMgr.OnEvent = app.proxy.RecordVisitorEvent
	if app.visitorMgr.Enabled() {
		app.log.Info("ziyaretci OAuth erisim denetimi ACIK",
			"saglayicilar", app.visitorMgr.ProviderNames(), "callback_host", app.visitorHost)
	}
	return nil
}
