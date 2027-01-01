package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tkodcumpeg4/zorven/server/mail"
	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
)

// Hata bildirimleri: POST ucu HERKESE ACIKTIR (oturum/anahtar varsa kiraci ve kullanici eklenir);
// listeleme/kapatma yalniz platform yoneticisinindir.

const (
	bugReportPath    = "/api/v1/bug-reports"
	bugReportMaxBody = 64 << 10
	bugPerHour       = 5
	bugPerDay        = 20
	bugMaxIPs        = 20000 // hiz sinirlayici bellek tavani
)

func (s *Server) registerBugReports(mux *http.ServeMux) {
	if s.bugHourly == nil {
		s.bugHourly = ratelimit.NewBounded(float64(bugPerHour)/3600, bugPerHour, time.Hour, bugMaxIPs)
		s.bugDaily = ratelimit.NewBounded(float64(bugPerDay)/86400, bugPerDay, 24*time.Hour, bugMaxIPs)
	}
	mux.HandleFunc("POST /api/v1/bug-reports", s.createBugReport)
	mux.HandleFunc("GET /api/v1/admin/bug-reports", s.adminListBugReports)
	mux.HandleFunc("POST /api/v1/admin/bug-reports/{id}/close", s.adminCloseBugReport)
	mux.HandleFunc("POST /api/v1/admin/bug-reports/{id}/reopen", s.adminReopenBugReport)
	s.registerBugThreads(mux)
}

// identityProbe, kimlik zincirinin urettigi baglami yakalar (bkz. Middleware.next).
type identityProbe struct{ ctx context.Context }

type identityProbeKey struct{}

// serveBugReport: kimlik ZORUNLU DEGIL. Kimlik bilgisi varsa normal dogrulama zinciri tamponlu calisir
// ve yalniz baglami alinir; gecersizse (ya da CSRF reddi) istek kimliksiz ilerler.
func (m *Middleware) serveBugReport(w http.ResponseWriter, r *http.Request) {
	if m.Limiter != nil && !m.Limiter.Allow(clientIP(r)) {
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited",
			"cok fazla istek, lutfen biraz sonra tekrar deneyin")
		return
	}
	if hasCredentials(r) {
		p := &identityProbe{}
		m.serveAuthenticated(&probeWriter{h: http.Header{}}, r.WithContext(context.WithValue(r.Context(), identityProbeKey{}, p)))
		if p.ctx != nil {
			r = r.WithContext(p.ctx)
		}
	}
	m.Next.ServeHTTP(w, r)
}

type bugReportBody struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Email       string `json:"email"`
	Source      string `json:"source"`
	Version     string `json:"version"`
	Platform    string `json:"platform"`
	Page        string `json:"page"`
	Diagnostics string `json:"diagnostics"`
	Website     string `json:"website"` // tuzak alan
}

// validate, alanlari kirpar ve denetler; hatali alanin adini ve aciklamasini doner.
func (b *bugReportBody) validate() (field, msg string) {
	// Tek satirlik alanlar: satir sonu ve fazla bosluk atilir (e-posta konusu/basligi).
	for _, p := range []*string{&b.Title, &b.Version, &b.Platform, &b.Page} {
		*p = strings.Join(strings.Fields(*p), " ")
	}
	b.Description = strings.TrimSpace(b.Description)
	b.Diagnostics = strings.TrimSpace(b.Diagnostics)
	b.Email = strings.TrimSpace(b.Email)
	for _, f := range []struct {
		name, v  string
		min, max int
	}{
		{"title", b.Title, 3, 160},
		{"description", b.Description, 10, 8000},
		{"email", b.Email, 0, 254},
		{"version", b.Version, 0, 40},
		{"platform", b.Platform, 0, 80},
		{"page", b.Page, 0, 300},
		{"diagnostics", b.Diagnostics, 0, 16000},
	} {
		n := utf8.RuneCountInString(f.v)
		switch {
		case strings.ContainsRune(f.v, 0): // Postgres text NUL kabul etmez
			return f.name, "gecersiz karakter"
		case n < f.min || n > f.max:
			return f.name, fmt.Sprintf("%d..%d karakter olmali", f.min, f.max)
		}
	}
	switch b.Source {
	case "site", "panel", "cli", "desktop":
	default:
		return "source", "site, panel, cli ya da desktop olmali"
	}
	if b.Email != "" {
		if a, err := mail.ParseAddress(b.Email); err != nil || !strings.EqualFold(a, b.Email) {
			return "email", "gecersiz e-posta"
		}
	}
	return "", ""
}

// createBugReport, POST /api/v1/bug-reports.
func (s *Server) createBugReport(w http.ResponseWriter, r *http.Request) {
	// application/json sarti: baska sitelerden preflight'siz "basit istek" gonderilemesin.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "unsupported_media_type",
			"Content-Type: application/json olmali")
		return
	}
	var body bugReportBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bugReportMaxBody)).Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "body_too_large", "Istek govdesi en fazla 64 KiB olabilir")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Gecersiz istek govdesi")
		return
	}
	if strings.TrimSpace(body.Website) != "" { // bot: basarili gibi gorunur, kaydedilmez
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		writeJSON(w, http.StatusCreated, map[string]string{"id": "bug_" + hex.EncodeToString(b)})
		return
	}
	if field, msg := body.validate(); field != "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": map[string]string{
			"code": "validation", "field": field, "message": field + ": " + msg}})
		return
	}
	// Kota yalniz gecerli bildirimlerde harcanir: yazim hatasi duzelten kullanici kilitlenmez.
	ip := clientIP(r)
	if retry := s.bugReportLimited(ip); retry != "" {
		w.Header().Set("Retry-After", retry)
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited",
			"cok fazla hata bildirimi, lutfen daha sonra tekrar deneyin")
		return
	}
	report := store.BugReport{
		Title: body.Title, Description: body.Description, Email: body.Email, Source: body.Source,
		Version: body.Version, Platform: body.Platform, Page: body.Page, Diagnostics: body.Diagnostics,
		IP: ip, UserAgent: clipRunes(strings.ToValidUTF8(strings.ReplaceAll(r.UserAgent(), "\x00", ""), ""), 400),
	}
	report.TenantID, _ = s.tenantFor(r)
	if u, ok := userFromContext(r.Context()); ok && u != nil {
		report.UserID, report.UserEmail = u.ID, u.Email
	}
	saved, err := s.Store.CreateBugReport(r.Context(), report)
	if err != nil {
		s.fail(w, err)
		return
	}
	if saved.TenantID != "" {
		s.auditFor(r, saved.TenantID, "bug.report", saved.ID, "source="+saved.Source)
	}
	go s.notifyBugReport(saved)
	writeJSON(w, http.StatusCreated, map[string]string{"id": saved.ID})
}

// bugReportLimited, kota doluysa Retry-After (saniye) degerini doner.
func (s *Server) bugReportLimited(ip string) string {
	if !s.bugHourly.Allow(ip) {
		return "3600"
	}
	if !s.bugDaily.Allow(ip) {
		return "86400"
	}
	return ""
}

// clipRunes, metni en cok n karaktere indirir.
func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// bugNotifyFile: bildirim alicilari (satir basina bir adres). Her gonderimde okunur.
func bugNotifyFile() string {
	if f := os.Getenv("ZORVEN_BUG_NOTIFY_FILE"); f != "" {
		return f
	}
	return "/app/state/bug-notify"
}

// tenantOwnerLister, platform sahiplerinin adreslerini veren depo (pgstore).
type tenantOwnerLister interface {
	TenantOwners(ctx context.Context, tenantID string) ([]pgstore.TenantOwner, error)
}

// bugRecipients: bug-notify dosyasi; yoksa/bossa platform sahipleri; o da yoksa support@<alan adi>.
func (s *Server) bugRecipients(ctx context.Context, domain string) []string {
	if to := readRecipientsFile(bugNotifyFile()); len(to) > 0 {
		return to
	}
	var to []string
	if n, ok := s.Store.(tenantOwnerLister); ok {
		owners, err := n.TenantOwners(ctx, store.DefaultTenantID)
		if err != nil {
			s.logger().Warn("hata bildirimi: platform sahipleri okunamadi", "hata", err)
		}
		for _, o := range owners {
			to = append(to, o.Email)
		}
	}
	if len(to) == 0 {
		to = []string{"support@" + domain}
	}
	return to
}

// readRecipientsFile, dosyadaki gecerli e-posta adresleri (dosya yoksa bos).
func readRecipientsFile(path string) []string {
	var to []string
	if b, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if a, err := mail.ParseAddress(strings.TrimSpace(line)); err == nil {
				to = append(to, a)
			}
		}
	}
	return to
}

// notifyBugReport, alicilara duz metin e-posta atar. Kayit zaten durdugu icin hata yalniz loglanir.
func (s *Server) notifyBugReport(b store.BugReport) {
	if s.MailSender == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	domain := s.platformDomainOr("zorven.app")
	subject, text := bugReportMail(b, domain)
	hdr := bugReplyTo(b)
	for _, addr := range s.bugRecipients(ctx, domain) {
		if _, err := s.MailSender.SendWithHeaders("Zorven <no-reply@"+domain+">", addr, subject, text, "", "", hdr, nil); err != nil {
			s.logger().Warn("hata bildirimi e-postasi gonderilemedi", "bildirim", b.ID, "hata", err)
		}
	}
}

func bugReportMail(b store.BugReport, domain string) (subject, text string) {
	or := func(v string) string {
		if v == "" {
			return "-"
		}
		return v
	}
	crlf := func(v string) string {
		return strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\n", "\r\n")
	}
	subject = fmt.Sprintf("Hata bildirimi (%s): %s", b.Source, b.Title)
	text = fmt.Sprintf("Kimlik: %s\r\nTarih: %s\r\nBaşlık: %s\r\nKaynak: %s\r\nSürüm: %s\r\nPlatform: %s\r\nSayfa: %s\r\n"+
		"E-posta: %s\r\nKuruluş: %s (%s)\r\nKullanıcı: %s\r\nIP: %s\r\nTarayıcı/istemci: %s\r\n\r\n"+
		"Açıklama:\r\n%s\r\n\r\nTanı bilgisi:\r\n%s\r\n\r\nYazışma: https://panel.%s/bugs/%s\r\n",
		b.ID, b.CreatedAt.UTC().Format(time.RFC3339), b.Title, b.Source, or(b.Version), or(b.Platform), or(b.Page),
		or(b.Email), or(b.TenantName), or(b.TenantID), or(b.UserEmail), or(b.IP), or(b.UserAgent),
		crlf(b.Description), crlf(or(b.Diagnostics)), domain, b.ID)
	return subject, text
}

// adminListBugReports, GET /api/v1/admin/bug-reports?status=open|in_progress|closed|all&q= (varsayilan open).
func (s *Server) adminListBugReports(w http.ResponseWriter, r *http.Request) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden", "Bu islem platform admin yetkisi gerektirir")
		return
	}
	status := r.URL.Query().Get("status")
	switch status {
	case "":
		status = "open"
	case "all":
		status = ""
	case "open", "in_progress", "closed":
	default:
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "status: open, in_progress, closed ya da all olmali")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 200 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "q en fazla 200 karakter olmali")
		return
	}
	pg, ok := pageOf(w, r)
	if !ok {
		return
	}
	reports, total, err := s.Store.ListBugReportsPage(r.Context(), store.BugReportFilter{Status: status, Query: q}, pg)
	if err != nil {
		s.fail(w, err)
		return
	}
	setPageTotals(w, pg, len(reports), total)
	writeJSON(w, http.StatusOK, map[string]any{"reports": reports})
}

// adminCloseBugReport, POST /api/v1/admin/bug-reports/{id}/close.
func (s *Server) adminCloseBugReport(w http.ResponseWriter, r *http.Request) {
	s.setBugReportStatus(w, r, "closed")
}

// adminReopenBugReport, POST /api/v1/admin/bug-reports/{id}/reopen.
func (s *Server) adminReopenBugReport(w http.ResponseWriter, r *http.Request) {
	s.setBugReportStatus(w, r, "open")
}

// setBugReportStatus, eski yonetici uclari: durum ucuyla ayni mantik (sistem mesaji + denetim).
func (s *Server) setBugReportStatus(w http.ResponseWriter, r *http.Request, status string) {
	if !isPlatformAdmin(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "forbidden", "Bu islem platform admin yetkisi gerektirir")
		return
	}
	c, ok := s.bugCallerOf(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	b, changed, err := s.Store.SetBugReportStatus(r.Context(), id, status, auditActor(r), bugStatusNote(id, status, c))
	if err != nil {
		s.failBug(w, err)
		return
	}
	if changed {
		s.auditBugStatus(r, b, status)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
