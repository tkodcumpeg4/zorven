package main

// Baslatma adimlari: upstream proxy'ler, panel/tanitim siteleri, platform hostlari.

import (
	"context"
	"fmt"
	"io/fs"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"

	"github.com/tkodcumpeg4/zorven/server/ingress"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/updates"
)

// wireUpstreams, Better Auth ve Analytics (Umami) upstream proxy'lerini kurar.
func (app *serverDeps) wireUpstreams() error {
	// Hostname ayrimi (api_contract.md §0): control_hostname kontrol
	// duzlemine, DIGER TUM hostname'ler tunele gider.
	//
	// Neden path ile degil hostname ile ayiriyoruz: tunellenen servisin
	// kendi /api/v1 uclari olabilir; path ile ayirsaydik onlari ele gecirirdik.
	// Gomulu dashboard SPA'si (public statik). Ayni origin: dashboard,
	// API ve WS hepsi bu sunucudan servis edilir -> dev proxy / wsBase
	// gerekmez, tarayici tek adrese (bu sunucu) baglanir.
	app.authUpstream = firstNonEmpty(app.authUpstream, os.Getenv("ZORVEN_AUTH_UPSTREAM"))
	if app.authUpstream != "" {
		u, err := url.Parse(app.authUpstream)
		if err != nil {
			return fmt.Errorf("gecersiz auth-upstream adresi: %w", err)
		}
		// Org degistirme, cikis, 2FA, sifre/e-posta degisimi vb. Better
		// Auth'ta oturumu veya kullaniciyi degistirir; Go oturumu 30 sn
		// onbellekledigi icin auth proxy'si istekten once ve yanit
		// istemciye yazilmadan once temizler (bkz. authproxy.go).
		var cache sessionCache
		if app.betterAuthVerifier != nil {
			cache = app.betterAuthVerifier
		}
		gate := &memberQuotaGate{Quota: app.entitlementSvc, Locker: app.entitlementSvc}
		if app.betterAuthVerifier != nil {
			gate.ActiveOrg = func(ctx context.Context, tok string) string {
				if sess, err := app.betterAuthVerifier.VerifySession(ctx, tok); err == nil && sess != nil {
					return sess.ActiveOrganizationID
				}
				return ""
			}
		}
		app.authProxy = newAuthProxy(u, cache, gate)
		app.log.Info("Better Auth upstream proxy etkin", "upstream", app.authUpstream)
	}

	// Analytics (self-hosted Umami) upstream: analytics.<domain> HOST'una
	// gelen TUM istekler umami'ye proxy'lenir (Umami v3 alt-yol/basePath'i
	// calisma zamaninda desteklemez; bu yuzden kendi subdomain'inde kok
	// yolda calisir). Orijinal Host korunur ki Next dogru asset uretsin.
	app.analyticsUpstream = firstNonEmpty(app.analyticsUpstream, os.Getenv("ZORVEN_ANALYTICS_UPSTREAM"))
	if app.analyticsUpstream != "" {
		u, err := url.Parse(app.analyticsUpstream)
		if err != nil {
			return fmt.Errorf("gecersiz analytics-upstream adresi: %w", err)
		}
		app.analyticsProxy = httputil.NewSingleHostReverseProxy(u) // Host korunur
		if pd := firstNonEmpty(app.platformDomain, os.Getenv("ZORVEN_PLATFORM_DOMAIN")); pd != "" {
			app.analyticsHosts = []string{"analytics." + pd}
		}
		app.log.Info("Analytics (Umami) upstream proxy etkin", "upstream", app.analyticsUpstream, "hosts", app.analyticsHosts)
	}
	return nil
}

// wireSites, panel SPA'sini, tanitim sitesini (guncellemeler sayfalari dahil) ve tanitim hostlarini kurar.
func (app *serverDeps) wireSites() error {
	app.dash = dashboardHandler()
	app.marketing = marketingHandler()
	// Guncellemeler sayfalari, RSS ve /u/announcements (abonelikten cik):
	// yalniz Postgres depoda; tanitim hostunda statik siteden ONCE yakalanir.
	announceKey := deriveKey([]byte(app.visitorSecret), keyPurposeAnnounce)
	app.apiSrv.AnnounceKey = announceKey
	if us, ok := app.st.(store.UpdatesStore); ok {
		// Onceki surecte yarim kalan duyuru gonderimleri "interrupted" olur;
		// otomatik devam ETMEZ (panelde "Devam et" ile surdurulur).
		if n, merr := us.MarkInterruptedUpdateSends(context.Background()); merr != nil {
			app.log.Warn("yarim kalan duyuru gonderimleri isaretlenemedi", "hata", merr)
		} else if n > 0 {
			app.log.Warn("yarim kalan duyuru gonderimi kesildi olarak isaretlendi", "adet", n)
		}
		if mfs, ferr := fs.Sub(marketingFS, "marketing"); ferr == nil {
			app.marketing = (&updates.Site{
				Store: us, FS: mfs, Key: announceKey,
				BaseURL: "https://" + firstNonEmpty(app.apiSrv.PlatformDomain, "zorven.app"), Log: app.log,
			}).Wrap(app.marketing)
		}
	}
	// www -> kok alan adi: surum notu yollari dahil tum tanitim hostu istekleri.
	app.marketing = wwwRedirect(app.marketing)

	// Tanitim (pazarlama) hostlari: kok domain + www. Bu hostlarda panel
	// yerine tanitim sitesi gosterilir; panel panel.zorven.app'tedir.
	// Bayrak > env; ikisi de bossa platform domaininden turetilir.
	if len(app.marketingHosts) == 0 {
		if env := strings.TrimSpace(os.Getenv("ZORVEN_MARKETING_HOST")); env != "" {
			for _, h := range strings.Split(env, ",") {
				if h = strings.TrimSpace(h); h != "" {
					app.marketingHosts = append(app.marketingHosts, h)
				}
			}
		}
	}
	if pd := firstNonEmpty(app.platformDomain, os.Getenv("ZORVEN_PLATFORM_DOMAIN")); len(app.marketingHosts) == 0 && pd != "" {
		app.marketingHosts = []string{pd, "www." + pd}
	}
	if len(app.marketingHosts) > 0 {
		app.log.Info("tanitim sitesi hostlari", "hosts", app.marketingHosts)
	}
	return nil
}

// wirePlatformHosts, platformun kendi hostlari listesini (hicbir kiraci tuneline gitmeyen adlar) ve
// rezerve-host denetimini kurar.
func (app *serverDeps) wirePlatformHosts() error {
	// Platformun KENDI hostlari (control/panel, tanitim, analytics, ziyaretci
	// OAuth callback'i). Bu hostlar ASLA bir kiraci tuneline gitmez: ne :443
	// SNI demux'u (ham TCP+SNI tunel) ne de mTLS istemci sertifikasi istegi
	// bir kiraci kaydina gore karar verebilir. Aksi halde `panel` adini alan
	// bir kiraci panel TLS trafigini (oturum cerezleri dahil) kendi ajanina
	// cekebilir veya panele sertifika zorunlulugu koyup erisilemez kilabilirdi.
	app.platformHostList = append([]string{}, app.controlHosts...)
	app.platformHostList = append(app.platformHostList, app.marketingHosts...)
	app.platformHostList = append(app.platformHostList, app.analyticsHosts...)
	if app.visitorHost != "" {
		app.platformHostList = append(app.platformHostList, app.visitorHost)
	}
	// door4/door6 yan kanal hostlari platformundur; kiraci tuneline gitmez.
	for _, dh := range []string{app.doorV4Host, app.doorV6Host} {
		if dh != "" {
			app.platformHostList = append(app.platformHostList, dh)
		}
	}
	app.isPlatformHost = func(host string) bool {
		return ingress.HostMatchesAny(host, app.platformHostList) || ingress.IsIPHost(host)
	}
	app.apiSrv.ReservedHost = app.isPlatformHost
	if app.tenantHosts != nil {
		app.tenantHosts.Reserved = app.isPlatformHost // platform hostlari icerik alaninda da kiraciya cozulmez
	}
	// Rezerve listesine sonradan eklenen adlarla catisan eski kayitlari
	// raporla (silme yok; trafik zaten platforma birakilir).
	for _, ph := range app.platformHostList {
		if rt, ok := app.router.Lookup(ph); ok && rt.TenantID != "" {
			app.log.Warn("platform hostu bir kiraci kaydiyla catisiyor; kiraciya YONLENDIRILMEZ",
				"fqdn", ph, "tenant", rt.TenantID, "tunnel", rt.TunnelID)
		}
	}
	return nil
}
