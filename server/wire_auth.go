package main

// Baslatma adimlari: harici giris, oturum yoneticisi, yonetici anahtari, Better Auth.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/api"
	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/session"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
)

// wireSessions, GitHub OAuth ayarini (bayrak > env) ve imzali oturum yoneticisini kurar.
func (app *serverDeps) wireSessions() error {
	// GitHub OAuth (opsiyonel): bayrak > env. Uc alan da doluysa acilir.
	app.github = api.GitHubAuth{
		ClientID:     firstNonEmpty(app.githubClientID, os.Getenv("ZORVEN_GITHUB_CLIENT_ID")),
		ClientSecret: firstNonEmpty(app.githubClientSecret, os.Getenv("ZORVEN_GITHUB_CLIENT_SECRET")),
		BaseURL:      firstNonEmpty(app.githubBaseURL, os.Getenv("ZORVEN_GITHUB_BASE_URL")),
		Allow:        parseAllowList(app.githubAllow, os.Getenv("ZORVEN_GITHUB_ALLOW")),
	}

	// Oturum yoneticisi: imzali cerezler icin gizli anahtari settings'ten
	// yukle; yoksa bir kez uret ve kaydet (yeniden baslatmalarda oturumlar korunur).
	var err error
	app.sessions, err = resolveSessionManager(app.cmd.Context(), app.st)
	if err != nil {
		return fmt.Errorf("oturum gizli anahtari cozulemedi: %w", err)
	}
	if app.github.Enabled() {
		app.log.Info("GitHub ile giris ACIK", "izinli_kullanici_sayisi", len(app.github.Allow))
	}
	return nil
}

// wireAdminKey, yonetici anahtarini cozer: bayrak > env > DB > yeni uret (bir kez yazdirilir).
func (app *serverDeps) wireAdminKey() error {
	// Admin anahtari: bayrak > env > DB > yeni uret (bir kez yazdirilir)
	if app.adminKey == "" {
		app.adminKey = os.Getenv("ZORVEN_ADMIN_KEY")
	}
	var err error
	app.key, err = api.ResolveAdminKey(app.cmd.Context(), app.st, app.adminKey, app.log)
	if err != nil {
		return fmt.Errorf("admin anahtari cozulemedi: %w", err)
	}
	return nil
}

// wireBetterAuth, Better Auth oturum dogrulayicisini kurar (yalniz Postgres depoda).
func (app *serverDeps) wireBetterAuth() error {
	if pgSt, ok := app.st.(*pgstore.Store); ok && pgSt.Pool() != nil {
		app.betterAuthVerifier = auth.NewBetterAuthVerifier(pgSt.Pool(), 30*time.Second)
		if sec := firstNonEmpty(os.Getenv("BETTER_AUTH_SECRET"), os.Getenv("ZORVEN_SESSION_SECRET")); sec != "" {
			app.betterAuthVerifier.SetSecret(sec)
			// Hesap silme ic ucu (web -> Go) ayni ana sirdan turetilen anahtarla imzalanir.
			app.apiSrv.AccountKey = deriveKey([]byte(sec), keyPurposeAccount)
		} else {
			app.log.Warn("BETTER_AUTH_SECRET tanimli degil: Better Auth cerez imzasi dogrulanamiyor (imzasiz cerez kabul); Bearer oturum token'i kapali")
		}
		app.apiSrv.BetterAuth = app.betterAuthVerifier
		app.log.Info("Better Auth oturum dogrulayici etkinlestirildi")
	}
	return nil
}

// parseAllowList, izinli GitHub kullanici adlarini kucuk harfe normalize edip
// kume olarak doner. Hem bayraktan (dilim) hem env'den (virgulle) toplar.
func parseAllowList(flag []string, env string) map[string]bool {
	out := map[string]bool{}
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" {
			out[s] = true
		}
	}
	for _, v := range flag {
		add(v)
	}
	for _, v := range strings.Split(env, ",") {
		add(v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// resolveSessionManager, imzali oturum cerezleri icin gizli anahtari settings'ten
// yukler; yoksa bir kez uretip kaydeder. Boylece sunucu yeniden baslatildiginda
// mevcut oturumlar gecerli kalir (anahtar degismedigi surece).
func resolveSessionManager(ctx context.Context, st store.Store) (*session.Manager, error) {
	stored, err := st.GetSetting(ctx, settingSessionSecret)
	var secret string
	if errors.Is(err, store.ErrNotFound) {
		secret, err = session.GenerateSecret()
		if err != nil {
			return nil, err
		}
		if err := st.SetSetting(ctx, settingSessionSecret, pgstore.SealString(secret)); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else {
		// F-17: "enc:v1:" onekli deger sifreli; onek yoksa eski duz metin okunur ve
		// anahtar varsa ilk acilista sifreli yeniden yazilir.
		secret, err = pgstore.OpenString(stored)
		if err != nil {
			return nil, fmt.Errorf("oturum gizli anahtari cozulemedi (ZORVEN_SECRET_KEY?): %w", err)
		}
		if !pgstore.IsSealed(stored) {
			if sealed := pgstore.SealString(secret); sealed != stored {
				if err := st.SetSetting(ctx, settingSessionSecret, sealed); err != nil {
					slog.Warn("oturum gizli anahtari sifreli yeniden yazilamadi", "hata", err)
				}
			}
		}
	}
	raw, err := base64.StdEncoding.DecodeString(secret)
	if err != nil {
		return nil, fmt.Errorf("oturum gizli anahtari bozuk: %w", err)
	}
	return session.NewManager(raw), nil
}

// settingSessionSecret, oturum imza anahtarinin settings'teki adi.
const settingSessionSecret = "session_secret"
