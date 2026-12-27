package main

// Baslatma adimi: OAuth 2.1 yetkilendirme sunucusu ve /mcp.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/mcpserver"
	"github.com/tkodcumpeg4/zorven/server/oauthas"
	"github.com/tkodcumpeg4/zorven/server/obs"
	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
)

// wireMCP, OAuth 2.1 yetkilendirme sunucusunu (yalniz Postgres'te) ve /mcp isleyicisini kurar.
func (app *serverDeps) wireMCP() error {
	ctx := app.ctx
	// MCP (streamable HTTP, /mcp): API token ile; arac cagrilari api.Middleware
	// zincirine surec-ici gider (kapsam/kota/denetim REST ile ayni).
	// OAuth 2.1 yetkilendirme sunucusu (Claude ozel baglayici): yalniz
	// Postgres'te (istemci/grant/refresh kaliciligi icin) etkin.
	if pgSt, ok := app.st.(*pgstore.Store); ok && pgSt.Pool() != nil {
		issuer := strings.TrimRight(strings.TrimSpace(os.Getenv("ZORVEN_OAUTH_ISSUER")), "/")
		consentBase := strings.TrimRight(strings.TrimSpace(os.Getenv("ZORVEN_OAUTH_CONSENT_BASE")), "/")
		if isProductionDomain(app.apiSrv.PlatformDomain) {
			issuer = firstNonEmpty(issuer, "https://"+app.apiSrv.PlatformDomain)
			consentBase = firstNonEmpty(consentBase, "https://panel."+app.apiSrv.PlatformDomain)
		}
		// mcpUserInfo: kullanicinin DOGRULANMIS e-postasi + kiraci uyeligi.
		mcpUserInfo := func(uctx context.Context, tenantID, userID string) (string, bool, error) {
			var email string
			var verified bool
			if err := pgSt.Pool().QueryRow(uctx, `SELECT coalesce("email",''), coalesce("emailVerified",false) FROM "user" WHERE "id" = $1`, userID).
				Scan(&email, &verified); err != nil {
				return "", false, err
			}
			if !verified {
				email = ""
			}
			role, err := pgSt.GetMemberRole(uctx, tenantID, userID)
			return email, err == nil && role != "", nil
		}
		registerLimiter := ratelimit.New(0.1, 5) // IP basina dakikada ~6 kayit
		app.onExit(func() { registerLimiter.Close() })
		tokenLimiter := ratelimit.New(2, 30)
		app.onExit(func() { tokenLimiter.Close() })
		oas, oerr := oauthas.New(oauthas.Config{
			Store:       pgSt.OAuth(),
			SigningSeed: deriveKey([]byte(app.visitorSecret), keyPurposeOAuth),
			Issuer:      issuer,
			ConsentBase: consentBase,
			Session: func(r *http.Request) (oauthas.Session, bool) {
				if app.betterAuthVerifier == nil {
					return oauthas.Session{}, false
				}
				token := auth.SessionCookieValue(r)
				if token == "" {
					return oauthas.Session{}, false
				}
				sess, err := app.betterAuthVerifier.VerifySession(r.Context(), app.betterAuthVerifier.CookieToken(token))
				if err != nil || sess == nil {
					return oauthas.Session{}, false
				}
				return oauthas.Session{UserID: sess.UserID, Email: sess.Email, Name: sess.Name, AuthTime: sess.CreatedAt}, true
			},
			Orgs:                  pgSt.ListUserOrgs,
			ResolveResource:       mcpResolveResource(app.router),
			UserInfo:              mcpUserInfo,
			OriginTrusted:         app.guarded.OriginTrusted,
			ClientIP:              ipOf,
			Audit:                 app.apiSrv.AuditExternal,
			RegisterLimiter:       registerLimiter,
			RegisterGlobalLimiter: ratelimit.New(1, 30), // tum kaynaklar: dakikada ~60
			TokenLimiter:          tokenLimiter,
		})
		if oerr != nil {
			return fmt.Errorf("oauth yetkilendirme sunucusu kurulamadi: %w", oerr)
		}
		app.oauthSrv, app.oauthVerifier = oas, oas
		// Tunel MCP modu: ayni AS tunel kaynaklarinin token'larini dogrular.
		app.proxy.MCPVerifier = mcpTokenAdapter{srv: oas}
		app.proxy.MCPIssuer = issuer
		app.proxy.MCPUsers = mcpUserInfo
		app.apiSrv.MCPOAuthReady = issuer != ""
		app.apiSrv.MCPRevokeGrants = oas.RevokeByResource
		obs.GoRestart(ctx, app.log, "oauth_cleanup", func(ctx context.Context) {
			t := time.NewTicker(time.Hour)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if !app.jobOK() {
						continue
					}
					if err := oas.Prune(ctx); err != nil {
						app.log.Warn("oauth temizligi basarisiz", "hata", err)
					}
				}
			}
		})
		app.log.Info("OAuth yetkilendirme sunucusu etkin (MCP ozel baglayici)", "issuer", issuer, "consent", consentBase)
	}
	app.mcpHandler = mcpserver.New(mcpserver.Config{
		API:           app.guarded,
		OriginTrusted: app.guarded.OriginTrusted,
		Audit:         app.apiSrv.AuditExternal,
		FailLimiter:   app.adminLimiter,
		ClientIP:      ipOf,
		Version:       buildVersion,
		Logger:        app.log,
		OAuth:         app.oauthVerifier,
	})
	app.mcpIdent.Store(app.mcpHandler)
	return nil
}
