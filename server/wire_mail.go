package main

// Baslatma adimlari: webmail (gelen SMTP alicisi, IMAP/SMTP istemci sunuculari).

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/tkodcumpeg4/zorven/server/mail"
	"github.com/tkodcumpeg4/zorven/server/obs"
)

// wireMailInbound, ZORVEN_MAIL_DOMAIN varsa giden gondericiyi ve gelen SMTP alicisini kurar.
// IMAP/SMTP istemci sunuculari TLS yuklendikten sonra baslar (bkz. wireMailClient).
func (app *serverDeps) wireMailInbound() error {
	ctx := app.ctx
	// Webmail: ZORVEN_MAIL_DOMAIN ayarliysa gelen mail alicisini baslat ve
	// giden gonderici'yi kur. Bos ise webmail tamamen kapalidir.
	app.mailDomain = strings.ToLower(strings.TrimSpace(os.Getenv("ZORVEN_MAIL_DOMAIN")))
	// Mail istemcisi (IMAP / SMTP gonderim) sunuculari TLS yuklendikten sonra baslar.
	// Gelen SMTP (:25) STARTTLS sertifika kaynagi; TLS yoneticisi asagida
	// kurulunca doldurulur. MTA-STS "enforce" yayinlandiginda MX'in STARTTLS
	// sunmasi sarttir; yoksa Gmail/Outlook gibi gondericiler teslimi reddeder.
	if app.mailDomain != "" {
		relay := firstNonEmpty(os.Getenv("ZORVEN_MAIL_RELAY"), "mail:587")
		inboundAddr := firstNonEmpty(os.Getenv("ZORVEN_MAIL_INBOUND_ADDR"), ":25")
		app.apiSrv.MailDomain = app.mailDomain
		app.apiSrv.MailSender = mail.NewSender(relay, app.mailDomain)
		app.mailSender = app.apiSrv.MailSender
		// Site sistem posta kutulari (info@, sales@ ... @platformDomain). Owner
		// bunlara gelenleri ten_default'ta gorur ve bunlardan gonderir.
		sysLocalParts := strings.Fields(strings.ReplaceAll(firstNonEmpty(
			os.Getenv("ZORVEN_SYSTEM_MAILBOXES"),
			"info hello contact support sales abuse admin kvkk legal privacy security postmaster no-reply",
		), ",", " "))
		extraFile := firstNonEmpty(os.Getenv("ZORVEN_SYSTEM_MAILBOXES_FILE"), "/app/state/system-mailboxes")
		if b, err := os.ReadFile(extraFile); err == nil {
			sysLocalParts = addMailboxes(sysLocalParts, string(b))
		} else if !errors.Is(err, os.ErrNotExist) {
			app.log.Warn("webmail: ek posta kutusu dosyasi okunamadi", "dosya", extraFile, "hata", err)
		}
		app.mailSysLocalParts = sysLocalParts
		if app.apiSrv.PlatformDomain != "" {
			for _, lp := range sysLocalParts {
				app.apiSrv.SystemMailboxes = append(app.apiSrv.SystemMailboxes, lp+"@"+app.apiSrv.PlatformDomain)
			}
		}
		// Yerel alicilar (slug@mail.<domain>, info@<platform>) relay'e gitmez,
		// dogrudan INBOX'a teslim edilir (gelen :25 ile ayni kurallar).
		mailLocal := mail.NewLocal(app.st, app.mailDomain, app.apiSrv.PlatformDomain, sysLocalParts)
		app.apiSrv.MailSender.Local = mailLocal
		// Gelen posta kimlik dogrulamasi (SPF/DKIM/DMARC + Authentication-Results):
		// ZORVEN_MAIL_AUTH = enforce (vars.) | monitor (yalniz basliga yaz, ret/Onemsiz yok) | off.
		authMode, authKnown := mail.ParseInboundAuthMode(os.Getenv("ZORVEN_MAIL_AUTH"))
		if !authKnown {
			app.log.Warn("webmail: ZORVEN_MAIL_AUTH taninmiyor, varsayilan (enforce) kullaniliyor",
				"deger", os.Getenv("ZORVEN_MAIL_AUTH"))
		}
		mailSrv := mail.NewServerLocalAuth(mailLocal, inboundAddr, mail.NewInboundAuth(mailLocal, authMode, nil))
		if app.useTLS {
			// STARTTLS istege bagli kalir (TLS'siz gondericiler duz metinle teslim eder).
			mailSrv.TLSConfig = &tls.Config{
				MinVersion: tls.VersionTLS12,
				GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
					if m := app.inboundCertMgr.Load(); m != nil {
						return m.GetCertificate(h)
					}
					return nil, errors.New("gelen SMTP: TLS sertifikasi henuz hazir degil")
				},
			}
		}
		// B2: dinleyici bir kez acilir; kabul dongusu paniklerse ayni dinleyiciyle
		// ussel bekleyip yeniden baslar (ListenAndServe yeniden cagrilsa port
		// hala acik oldugu icin "address in use" ile sessizce dururdu). Kapanista
		// (mailSrv.Close) Serve nil doner ve yeniden baslatilmaz.
		if mailLn, lerr := net.Listen("tcp", inboundAddr); lerr != nil {
			app.log.Warn("webmail: SMTP alicisi durdu", "hata", lerr)
		} else {
			app.log.Info("webmail: gelen SMTP alicisi baslatildi", "adres", inboundAddr, "domain", app.mailDomain,
				"kimlik_dogrulama", string(authMode), "starttls", app.useTLS)
			obs.GoRestart(ctx, app.log, "mail.inbound_smtp", func(context.Context) {
				if err := mailSrv.Serve(mailLn); err != nil {
					app.log.Warn("webmail: SMTP alicisi durdu", "hata", err)
				}
			})
		}
		go func() {
			<-ctx.Done()
			_ = mailSrv.Close()
		}()
	}
	return nil
}

var mailboxLocalPart = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)

// addMailboxes, dosyadaki ek kutu adlarini (satir basina bir ad, "#" yorum) listeye ekler.
// Dosya, ortam degiskeninden farkli olarak yerinde guncellemede (SIGUSR2) yeniden okunur.
// Gecersiz ve yinelenen adlar atlanir.
func addMailboxes(base []string, file string) []string {
	out := append([]string(nil), base...)
	for _, line := range strings.Split(file, "\n") {
		name, _, _ := strings.Cut(line, "#")
		name = strings.ToLower(strings.TrimSpace(name))
		if len(name) <= 64 && mailboxLocalPart.MatchString(name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// wireMailClient, IMAP + kimlik dogrulamali SMTP gonderim sunucularini baslatir (yalniz
// ZORVEN_MAIL_DOMAIN + TLS varken; wireTLS icinden cagrilir).
func (app *serverDeps) wireMailClient() {
	ctx := app.ctx
	// Mail istemcisi erisimi: IMAP (993) + kimlik dogrulamali SMTP gonderim
	// (587 STARTTLS, 465 TLS). Yalnizca ZORVEN_MAIL_DOMAIN + TLS varken.
	// Adres degeri "off" ise ilgili sunucu kapali; bos ise varsayilan.
	if app.mailDomain != "" {
		addrOr := func(env, def string) string {
			v := strings.TrimSpace(os.Getenv(env))
			if v == "" {
				v = def
			}
			if mail.DisabledAddr(v) {
				return ""
			}
			return v
		}
		cc, mcErr := mail.StartClientServers(ctx, mail.ClientServersConfig{
			Store:            app.st,
			MailDomain:       app.mailDomain,
			PlatformDomain:   app.apiSrv.PlatformDomain,
			SystemLocalParts: app.mailSysLocalParts,
			Relay:            app.mailSender,
			TLS: &tls.Config{
				MinVersion:     tls.VersionTLS12,
				GetCertificate: app.dualCertMgr.GetCertificate,
			},
			Logger:           app.log,
			Host:             os.Getenv("ZORVEN_MAIL_CLIENT_HOST"),
			IMAPAddr:         addrOr("ZORVEN_IMAP_ADDR", ":993"),
			IMAPStartTLSAddr: addrOr("ZORVEN_IMAP_STARTTLS_ADDR", "off"),
			SubmissionAddr:   addrOr("ZORVEN_SUBMISSION_ADDR", ":587"),
			SubmissionsAddr:  addrOr("ZORVEN_SUBMISSIONS_ADDR", ":465"),
		})
		if mcErr != nil {
			app.log.Warn("mail istemcisi sunuculari baslatilamadi", "hata", mcErr)
		} else if cc != nil {
			app.apiSrv.MailClient = cc
			app.mailAuto = mail.NewAutoConfigHandler(*cc)
			_, stsID, stsWarns := mail.MTASTSPolicyFromEnv(cc.Host)
			for _, sw := range stsWarns {
				app.log.Warn("mta-sts", "uyari", sw)
			}
			app.log.Info("mta-sts politika kimligi", "id", stsID, "txt", "v=STSv1; id="+stsID)
			app.platformHostList = append(app.platformHostList, app.mailAuto.Hosts()...)
			// autoconfig.mail.<platform> gibi iki seviyeli adlar wildcard'a
			// girmez; kendi ACME sertifikalarini alsinlar (yoksa telefon/Outlook
			// otomatik ayari TLS ad uyusmazligiyla basarisiz olur).
			if app.dualCertMgr != nil {
				app.dualCertMgr.SetExtraACMEHosts(app.mailAuto.Hosts())
			}
		}
	}
}
