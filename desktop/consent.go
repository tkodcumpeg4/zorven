package main

// Kurulumun ilk adimi: izin penceresi (Windows Setup). Iki soru yanitlanmadan "Kur" etkinlesmez;
// pencere kapatilirsa kurulum baslamaz ve hicbir sey yazilmaz. Arayuz: frontend/dist (consent.js).

import (
	"context"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wailsrt "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/tkodcumpeg4/zorven/client/i18n"
	"github.com/tkodcumpeg4/zorven/client/usage"
	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

type consentResult struct {
	Share bool
	Level telemetry.Level
	OK    bool
}

// ConsentApp, izin penceresine baglanan Go tarafi (window.go.main.ConsentApp).
type ConsentApp struct {
	ctx context.Context
	dir string
	res consentResult
}

// ConsentInfo, pencerenin gosterecegi bilgiler.
type ConsentInfo struct {
	Lang       string `json:"lang"`
	Dir        string `json:"dir"`
	PrivacyURL string `json:"privacy_url"`
}

func (c *ConsentApp) Info() ConsentInfo {
	return ConsentInfo{Lang: i18n.Lang(), Dir: c.dir, PrivacyURL: usage.PrivacyURL(i18n.Lang())}
}

// accept: iki soru da acikca yanitlanmis olmali.
func (c *ConsentApp) accept(specs, level string) bool {
	share, lvl, ok := parsePrivacy(specs, level)
	if !ok || share == nil || lvl == nil || *lvl == telemetry.Unset {
		return false
	}
	c.res = consentResult{Share: *share, Level: *lvl, OK: true}
	return true
}

// Submit, yanitlari alir ve pencereyi kapatir.
func (c *ConsentApp) Submit(specs, level string) string {
	if !c.accept(specs, level) {
		return tm("priv.invalid")
	}
	wailsrt.Quit(c.ctx)
	return ""
}

func (c *ConsentApp) Cancel() { wailsrt.Quit(c.ctx) }

func (c *ConsentApp) OpenPrivacy() { wailsrt.BrowserOpenURL(c.ctx, usage.PrivacyURL(i18n.Lang())) }

// runConsentWindow, pencereyi acar ve kapanana kadar bekler. err: pencere acilamadi (WebView yok).
func runConsentWindow(dir string) (consentResult, error) {
	c := &ConsentApp{dir: dir}
	err := wails.Run(&options.App{
		Title:       "Zorven",
		Width:       620,
		Height:      720,
		MinWidth:    520,
		MinHeight:   560,
		AssetServer: &assetserver.Options{Assets: assets},
		OnStartup:   func(ctx context.Context) { c.ctx = ctx },
		Bind:        []any{c},
	})
	return c.res, err
}
