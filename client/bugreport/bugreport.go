// Package bugreport, hata bildirimini sunucuya gonderen ortak koddur: CLI
// ("zorven bug") ve masaustu uygulamasi ayni gondericiyi kullanir.
//
// Sozlesme: POST {sunucu}/api/v1/bug-reports. Istek kimliksizdir (token
// gonderilmez).
package bugreport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tkodcumpeg4/zorven/client/agent"
	"github.com/tkodcumpeg4/zorven/client/i18n"
)

// Alan sinirlari (karakter).
const (
	TitleMin       = 3
	TitleMax       = 160
	DescriptionMin = 10
	DescriptionMax = 8000
	EmailMax       = 254
)

// Report, gonderilen govde.
type Report struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Email       string `json:"email,omitempty"`
	Source      string `json:"source"` // "cli" | "desktop"
	Version     string `json:"version,omitempty"`
	Platform    string `json:"platform,omitempty"`
	Page        string `json:"page,omitempty"`
	Diagnostics string `json:"diagnostics,omitempty"`
}

// Target, gonderilecek sunucu.
type Target struct {
	Server     string // "host[:port]" (bos = varsayilan)
	Insecure   bool   // http (TLS yok)
	CACertPath string
}

// FieldError, tek bir alanin gecersizligi (yerelde ya da sunucuda 422).
type FieldError struct {
	Field   string // "title" | "description" | "email" | ""
	Message string // sunucunun iletisi (yerel denetimde bos)
}

func (e *FieldError) Error() string {
	if e.Message != "" {
		return i18n.T("bug.err.server_field", FieldName(e.Field), e.Message)
	}
	switch e.Field {
	case "title":
		return i18n.T("bug.err.title_len", TitleMin, TitleMax)
	case "description":
		return i18n.T("bug.err.description_len", DescriptionMin, DescriptionMax)
	case "email":
		return i18n.T("bug.err.email")
	}
	return i18n.T("bug.err.invalid")
}

// ErrRateLimited, 429 yaniti.
var ErrRateLimited error = rateLimited{}

type rateLimited struct{}

func (rateLimited) Error() string { return i18n.T("bug.err.rate") }

// FieldName, alan adinin etkin dildeki karsiligi.
func FieldName(field string) string {
	switch field {
	case "title", "description", "email":
		return i18n.T("bug.field." + field)
	case "":
		return i18n.T("bug.field.other")
	}
	return field
}

// ValidateField, tek alani sunucu sinirlarina gore denetler (deger kirpilmis olmali).
func ValidateField(field, v string) error {
	n := utf8.RuneCountInString(v)
	ok := true
	switch field {
	case "title":
		ok = n >= TitleMin && n <= TitleMax
	case "description":
		ok = n >= DescriptionMin && n <= DescriptionMax
	case "email":
		if v != "" {
			a, err := mail.ParseAddress(v)
			ok = err == nil && a.Address == v && len(v) <= EmailMax
		}
	}
	if !ok {
		return &FieldError{Field: field}
	}
	return nil
}

// Platform, "linux/amd64" bicimi.
func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// BaseURL, sunucu adresinden API tabanini kurar (istemcinin diger HTTP
// cagrilariyla ayni kural: insecure ise http, varsayilan port yazilmaz).
func BaseURL(server string, insecure bool) string {
	s := strings.TrimSpace(server)
	for _, p := range []string{"https://", "http://", "wss://", "ws://"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimRight(s, "/")
	if s == "" || s == "localhost:8443" {
		s = "zorven.app:443"
	}
	scheme, def := "https", "443"
	if insecure {
		scheme, def = "http", "80"
	}
	if host, port, err := net.SplitHostPort(s); err == nil && port == def {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		s = host
	}
	return scheme + "://" + s
}

// Send, raporu dogrulayip gonderir ve rapor kimligini doner. Tani metni burada
// da maskelenir.
func Send(ctx context.Context, t Target, r Report) (string, error) {
	r.Title = strings.TrimSpace(r.Title)
	r.Description = strings.TrimSpace(r.Description)
	r.Email = strings.TrimSpace(r.Email)
	for _, f := range [][2]string{{"title", r.Title}, {"description", r.Description}, {"email", r.Email}} {
		if err := ValidateField(f[0], f[1]); err != nil {
			return "", err
		}
	}
	if r.Platform == "" {
		r.Platform = Platform()
	}
	r.Version = truncate(r.Version, 40)
	if r.Diagnostics != "" {
		r.Diagnostics = truncate(Redact(r.Diagnostics), maxDiagnostics)
	}

	hc := agent.NewHTTPClient()
	if t.CACertPath != "" && !t.Insecure {
		c, err := agent.HTTPClientWithCA(t.CACertPath)
		if err != nil {
			return "", fmt.Errorf("%s: %w", i18n.T("bug.err.network"), err)
		}
		hc = c
	}

	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false) // 64 KiB sinirini bos yere sisirme
	if err := enc.Encode(r); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL(t.Server, t.Insecure)+"/api/v1/bug-reports", &body)
	if err != nil {
		return "", fmt.Errorf("%s: %w", i18n.T("bug.err.network"), err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "zorven-"+r.Source+"/"+r.Version)
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("%s: %w", i18n.T("bug.err.network"), err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK:
		var out struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(data, &out) != nil || out.ID == "" {
			return "", errors.New(i18n.T("bug.err.bad_response"))
		}
		return out.ID, nil
	case http.StatusTooManyRequests:
		return "", ErrRateLimited
	case http.StatusUnprocessableEntity:
		return "", parseFieldError(data)
	}
	return "", errors.New(i18n.T("bug.err.http", resp.StatusCode))
}

// parseFieldError, 422 govdesini cozer: {"error":{code,message,field?}}. "field"
// yoksa alan adi kod ya da iletiden cikarilir.
func parseFieldError(data []byte) *FieldError {
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Field   string `json:"field"`
		} `json:"error"`
		Field string `json:"field"`
	}
	_ = json.Unmarshal(data, &out)
	fe := &FieldError{Field: out.Error.Field, Message: out.Error.Message}
	if fe.Field == "" {
		fe.Field = out.Field
	}
	if fe.Field == "" {
		hint := strings.ToLower(out.Error.Code + " " + out.Error.Message)
		for _, f := range []string{"description", "title", "email"} {
			if strings.Contains(hint, f) {
				fe.Field = f
				break
			}
		}
	}
	// Sunucu iletisi "alan: metin" bicimindedir; alan adi zaten yaziliyor.
	fe.Message = strings.TrimPrefix(fe.Message, fe.Field+": ")
	// Sunucu metni terminale basilacak: denetim karakterleri atilir.
	fe.Message = truncate(strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return ' '
		}
		return r
	}, fe.Message), 300)
	return fe
}

// truncate, s'yi UTF-8 sinirinda en fazla n bayta kirpar.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
