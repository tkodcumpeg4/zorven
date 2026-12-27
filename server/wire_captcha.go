package main

// Baslatma adimi: Zorven CAPTCHA.

import (
	"context"
	"os"
	"strings"

	"github.com/tkodcumpeg4/zorven/server/captcha"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/store"
)

// wireCaptcha, Zorven CAPTCHA servisini kurar.
func (app *serverDeps) wireCaptcha() error {
	ctx := app.ctx
	// Zorven CAPTCHA: anahtar HKDF ile ayri amaclidir; platform sitesi (Zorven kaydi)
	// yalniz ZORVEN_CAPTCHA_PLATFORM_SITEKEY + _SECRET ikisi de varsa etkin.
	app.captchaSvc = captcha.New(captcha.Config{
		Key:             deriveKey([]byte(app.visitorSecret), keyPurposeCaptcha),
		PlatformSiteKey: strings.TrimSpace(os.Getenv("ZORVEN_CAPTCHA_PLATFORM_SITEKEY")),
		PlatformSecret:  strings.TrimSpace(os.Getenv("ZORVEN_CAPTCHA_PLATFORM_SECRET")),
		PlatformDomains: splitCSV(os.Getenv("ZORVEN_CAPTCHA_PLATFORM_DOMAINS")),
		Store: func() store.CaptchaStore {
			cs, _ := app.st.(store.CaptchaStore)
			return cs
		}(),
	})
	app.apiSrv.Captcha = app.captchaSvc
	obs.GoRestart(ctx, app.log, "captcha", func(ctx context.Context) { app.captchaSvc.Run(ctx) })
	if app.captchaSvc.PlatformEnabled() {
		app.log.Info("CAPTCHA platform sitesi etkin")
	}
	return nil
}
