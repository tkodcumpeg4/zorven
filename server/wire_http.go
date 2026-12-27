package main

// Baslatma adimlari: ana istek dagiticisi, http.Server, yonlendirme sunucusu ve dinleyici.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/api"
	"github.com/tkodcumpeg4/zorven/server/ingress"
	"github.com/tkodcumpeg4/zorven/server/mcpserver"
	"github.com/tkodcumpeg4/zorven/server/oauthas"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/rawproxy"
	"github.com/tkodcumpeg4/zorven/server/store"
)

// wireMux, host ayrimini yapan ana istek dagiticisini (kontrol/panel/tanitim/tunel) kurar.
func (app *serverDeps) wireMux() error {
	app.cspMode = cspModeFromEnvs(os.Getenv("ZORVEN_CSP_MODE"), os.Getenv("ZORVEN_CSP_REPORT_ONLY"))
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Mail istemcisi otomatik yapilandirma (Thunderbird autoconfig, Outlook
		// Autodiscover): public, IP basina hiz sinirli; yalnizca kendi hostlarinda.
		if app.mailAuto != nil && app.mailAuto.Match(r) {
			if !app.publicLimiter.Allow(ipOf(r)) {
				tooManyRequests(w)
				return
			}
			app.mailAuto.ServeHTTP(w, r)
			return
		}
		// analytics.<domain>: tum istekler Umami'ye (kok yolda). Control/tunel
		// yonlendirmesinden ONCE, kendi host'unda calisir.
		if app.analyticsProxy != nil && ingress.HostMatchesAny(r.Host, app.analyticsHosts) {
			app.analyticsProxy.ServeHTTP(w, r)
			return
		}
		// door4/door6: diger IP ailesini ogrenen yan kanal (IP basina hiz sinirli).
		if app.doorSvc.AddrEnabled() && ingress.HostMatchesAny(r.Host, []string{app.doorV4Host, app.doorV6Host}) {
			if !app.publicLimiter.Allow(ipOf(r)) {
				tooManyRequests(w)
				return
			}
			app.doorSvc.AddrHandler(ipOf).ServeHTTP(w, r)
			return
		}
		if ingress.HostMatchesAny(r.Host, app.controlHosts) || ingress.IsIPHost(r.Host) {
			// API metrikleri + istek kimligi + panik kurtarma (O17, A5 #6/#7): /api/*
			// istekleri bir kez InstrumentAPI'den gecip ayni dagiticiya geri girer
			// (baglam isareti tekrar sarmayi onler). Kimlik dogrulama reddi (401/429)
			// de boylece sayilir.
			if strings.HasPrefix(r.URL.Path, "/api/") && r.Context().Value(apiObsKey{}) == nil {
				app.controlAPIObs.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), apiObsKey{}, true)))
				return
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
			// F-20: CSP (ZORVEN_CSP_MODE) + Permissions-Policy (yalniz kontrol/site; tunel yanitina degil).
			setControlSecurityHeaders(w.Header(), analyticsOrigins(app.analyticsHosts), r.URL.Path, app.cspMode)
			// HSTS yalniz TLS'te ve yalniz kontrol hostlari icin. includeSubDomains
			// YOK: kiraci tunel alt alanlarinin davranisini burada belirlemeyiz.
			if r.TLS != nil && !ingress.IsIPHost(r.Host) {
				w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			}
			switch {
			case strings.HasPrefix(r.URL.Path, "/_tunnel/"):
				// Tunel WSS ucunun KENDI kimlik dogrulamasi var (istemci
				// token'i); admin anahtari middleware'inden gecmemeli.
				app.control.ServeHTTP(w, r)
			case r.URL.Path == "/install.sh" || r.URL.Path == "/install.ps1" || strings.HasPrefix(r.URL.Path, "/bin/"):
				// Tek komutla kurulum scriptleri ve ikili dagitimi (public).
				// IP basina hiz sinirli: indirme selini engelle.
				if !app.publicLimiter.Allow(ipOf(r)) {
					tooManyRequests(w)
					return
				}
				app.control.ServeHTTP(w, r)
			case r.URL.Path == "/readyz":
				// Kimliksiz hazir olma ucu (govdede sir yok); /api/v1/health degismedi.
				obs.ReadyHandler().ServeHTTP(w, r)
			case r.URL.Path == "/_zva/callback":
				// Ziyaretçi OAuth callback'i (SABİT kayıtlı redirect_uri).
				// Public: kendi state HMAC'i doğrular. IP başına hız sınırlı.
				if !app.publicLimiter.Allow(ipOf(r)) {
					tooManyRequests(w)
					return
				}
				app.visitorMgr.HandleCallback(w, r)
			case captchaPublic(r.URL.Path):
				// Zorven CAPTCHA: widget (api.js), sorgu/cozum/yenileme ve siteverify
				// KIMLIKSIZ. Widget uclari IP basina hiz sinirli; siteverify sunucudan
				// sunucuya oldugu icin kendi (gecersiz-secret) sinirina sahiptir.
				if _, s2s := api.IsCaptchaPublicPath(r.URL.Path); !s2s && !app.publicLimiter.Allow(ipOf(r)) {
					tooManyRequests(w)
					return
				}
				app.apiRoutes.ServeHTTP(w, r)
			case r.URL.Path == "/api/v1/abuse" && r.Method == http.MethodPost:
				// Kötüye kullanım bildirimi: PUBLIC (kimlik doğrulama yok).
				// IP başına hız sınırlı: bildirim spam'ini engelle.
				if !app.publicLimiter.Allow(ipOf(r)) {
					tooManyRequests(w)
					return
				}
				app.apiRoutes.ServeHTTP(w, r)
			case r.URL.Path == "/api/v1/device/code" || r.URL.Path == "/api/v1/device/token":
				// Masaustu "tarayicidan giris" eslestirmesi: auth'suz (public).
				// device/approve GUARDED kalir (asagidaki /api/v1/ dalinda).
				// IP basina hiz sinirli: user_code brute-force / kod spam'ini engelle.
				if !app.publicLimiter.Allow(ipOf(r)) {
					tooManyRequests(w)
					return
				}
				app.apiRoutes.ServeHTTP(w, r)
			case app.oauthSrv != nil && oauthas.Match(r.URL.Path):
				// OAuth AS: metadata, DCR, authorize/token/revoke, onay + grant uclari.
				// Kimliksiz uclar IP basina hiz sinirli (token/register kendi
				// sinirlayicisina da sahip).
				if !app.publicLimiter.Allow(ipOf(r)) {
					tooManyRequests(w)
					return
				}
				app.oauthSrv.ServeHTTP(w, r)
			case r.URL.Path == mcpserver.Path || r.URL.Path == mcpserver.Path+"/":
				app.mcpHandler.ServeHTTP(w, r)
			case strings.HasPrefix(r.URL.Path, "/api/v1/"):
				app.guarded.ServeHTTP(w, r)
			case strings.HasPrefix(r.URL.Path, "/api/auth/") && app.authProxy != nil:
				app.authProxy.ServeHTTP(w, r)
			case len(app.marketingHosts) > 0 && ingress.HostMatchesAny(r.Host, app.marketingHosts):
				// Kok domain / www: herkese acik tanitim sitesi. Public
				// oldugu icin IP basina hiz sinirli (comert; statik + az asset).
				if !app.publicLimiter.Allow(ipOf(r)) {
					tooManyRequests(w)
					return
				}
				app.marketing.ServeHTTP(w, r)
			default:
				// Diger control hostlar (panel.zorven.app vb.): panel SPA'si.
				app.dash.ServeHTTP(w, r)
			}
			return
		}
		app.proxyObs.ServeHTTP(w, r)
	})
	app.controlAPIObs = obs.InstrumentAPI(mux, func(r *http.Request) string {
		// Rota etiketi: ServeMux kalibi (ham yol DEGIL; kardinalite sabit).
		if _, p := app.apiRoutes.Handler(r); p != "" {
			return p
		}
		if strings.HasPrefix(r.URL.Path, "/api/auth/") {
			return "/api/auth/*"
		}
		return ""
	}, app.log)

	app.rootHandler = mux
	return nil
}

// wireServer, gozlemlenebilirlik girdilerini baslatir ve ana http.Server'i olusturur.
func (app *serverDeps) wireServer() error {
	ctx := app.ctx
	// Gozlemlenebilirlik: /readyz girdileri, gauge'lar ve (yalniz ZORVEN_METRICS_ADDR
	// verilirse) ayri metrik/pprof dinleyicisi. Ana porta metrik baglanmaz.
	setupObsReadiness(app.st)
	registerObsGauges(app.st, app.hub, app.router)
	obs.Serve(ctx, obs.ConfigFromEnv(os.Getenv), app.log)

	app.srv = &http.Server{
		Addr:              app.addr,
		Handler:           app.rootHandler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1 MB baslik siniri (slowloris/DoS korumasi)
		// A5 #3: TLS el sikisma hatalari std log yerine slog'a (DEBUG + dakikada bir WARN + sayac).
		ErrorLog: newHTTPErrorLog(app.log),
		// B3: kapanan baglantinin TLS parmak izi girdisini serbest birak.
		// Ekran izleyici baglantisinda soket ayari icin (api/sendbacklog.go).
		ConnContext: api.ContextWithConn,
		ConnState: func(c net.Conn, cs http.ConnState) {
			if cs == http.StateClosed || cs == http.StateHijacked {
				app.proxy.TLSFP.Forget(c.RemoteAddr().String())
			}
		},
		// WriteTimeout YOK: tunel baglantilari uzun omurludur,
		// yazma zaman asimi onlari koparirdi.
	}
	return nil
}

// wireHTTPRedirect, --http-addr verilmisse HTTP->HTTPS yonlendirme (+ ACME HTTP-01) sunucusunu baslatir.
func (app *serverDeps) wireHTTPRedirect() error {
	// HTTP -> HTTPS yonlendirmesi (api_contract.md §3).
	// Varsayilan olarak KAPALI: :80 baglamak yonetici yetkisi ister ve
	// lokal gelistirmede gereksizdir. --http-addr ile acikca acilir.
	if app.httpAddr != "" {
		if !app.useTLS {
			return fmt.Errorf("--http-addr yonlendirme icindir; --tls-cert ve --tls-key olmadan anlamsiz")
		}
		var redirectHandler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			target := "https://" + stripPort(r.Host) + httpsPortSuffix(app.addr) + r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusMovedPermanently)
		})
		// Custom domain ACME HTTP-01 challenge'lari :80 uzerinde servis
		// edilmeli. autocert HTTPHandler, /.well-known/acme-challenge/
		// disindaki her istegi redirect handler'ina devreder; challenge
		// isteklerini ise kendisi yanitlar. Bu olmadan Let's Encrypt
		// dogrulamasi 301 https redirect'e takilir ve ozel alan adlari
		// sertifika alamaz (TLS handshake basarisiz olur).
		if app.dualCertMgr != nil && app.dualCertMgr.AutocertManager != nil {
			redirectHandler = app.dualCertMgr.AutocertManager.HTTPHandler(redirectHandler)
		}
		redirect := &http.Server{
			Addr: app.httpAddr,
			// Yalniz yonlendirme + ACME HTTP-01 sunar: siki sureler.
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       60 * time.Second,
			Handler:           redirectHandler,
		}
		go func() {
			app.log.Info("HTTP yonlendirme sunucusu basliyor", "adres", app.httpAddr)
			ln, err := net.Listen("tcp", app.httpAddr)
			if err == nil {
				err = redirect.Serve(ln)
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				app.log.Error("HTTP yonlendirme sunucusu durdu", "hata", err)
			}
		}()
		go func() {
			<-app.sigCtx.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			redirect.Shutdown(shutCtx)
		}()
	}
	return nil
}

// buildServe, app.serve'i kurar: TLS varsa :443'u SNI'ye gore ayiran (ham TCP+SNI tunelleri rawMgr'a,
// gerisi http.Server'a) dinleyici, yoksa duz ListenAndServe.
func (app *serverDeps) buildServe() error {
	if app.useTLS {
		// :443'ü SNI'ye göre ayır (FAZ 3 / D2, Mod B): ServerName bir SNI-modu
		// ham TCP-tuneline eşleşiyorsa bağlantı rawMgr'a köprülenir, değilse
		// http.Server.ServeTLS'e devredilir (peek edilmiş bağlantı; TLS'i o yapar).
		baseLn, lerr := net.Listen("tcp", app.addr)
		if lerr != nil {
			return fmt.Errorf("dinleme baslatilamadi: %w", lerr)
		}
		sniLookup := func(host string) (rawproxy.TunnelInfo, bool) {
			// K1: platformun kendi hostlari HER ZAMAN sunucunun kendi TLS'ine
			// (http.Server) birakilir; ayni adla bir kiraci kaydi olsa bile.
			if app.isPlatformHost(host) {
				return rawproxy.TunnelInfo{}, false
			}
			hr, ok := app.router.Lookup(host)
			// O5: dondurulmus (frozen) tunel ham trafik de alamaz.
			if !ok || !hr.Enabled || hr.Frozen {
				return rawproxy.TunnelInfo{}, false
			}
			// Şimdilik yalnızca TCP+SNI (UDP+SNI çerçeveleme gerektirir).
			if hr.Proto != store.ProtoTCP || hr.Exposure != store.ExposureSNI {
				return rawproxy.TunnelInfo{}, false
			}
			return rawproxy.TunnelInfo{
				TunnelID: hr.TunnelID, ClientID: hr.ClientID,
				TenantID: hr.TenantID, Proto: hr.Proto,
				Replicas: hr.ReplicaClientIDs,
			}, true
		}
		demux := rawproxy.NewDemuxListener(baseLn, app.srv.TLSConfig, sniLookup, app.rawMgr.HandleSNIConn, app.log)
		app.serve = func() error { return app.srv.ServeTLS(demux, "", "") }
	} else {
		app.serve = func() error {
			ln, err := net.Listen("tcp", app.addr)
			if err != nil {
				return err
			}
			return app.srv.Serve(ln)
		}
	}
	return nil
}

// ipOf, istegin istemci IP'sini (host kismi) doner; hiz sinirlama anahtari olur.
// Sunucu :443'u dogrudan dinledigi icin RemoteAddr gercek istemci IP'sidir.
func ipOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// tooManyRequests, 429 yaniti yazar (public uc hiz siniri asildiginda).
func tooManyRequests(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "2")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"cok fazla istek, lutfen biraz sonra tekrar deneyin"}}`))
}
