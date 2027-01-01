package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tkodcumpeg4/zorven/server/mail"
	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/store"
)

// Hata bildirimi yazismasi. "Bildiren" = bildirimi oturumla gonderen kullanici (bug_reports.user_id);
// ayni kiracidaki baskalari dahil herkes 404 alir. "Yonetici" = gercek platform yoneticisi.
// Programatik API token'lari bu uclara erisemez (tokenPublicRoutes'ta yoklar).

const (
	bugMessageMax       = 8000
	bugMessagePerMinute = 10
)

func (s *Server) registerBugThreads(mux *http.ServeMux) {
	if s.bugMessages == nil {
		s.bugMessages = ratelimit.NewBounded(float64(bugMessagePerMinute)/60, bugMessagePerMinute, time.Hour, bugMaxIPs)
	}
	mux.HandleFunc("GET /api/v1/bug-reports/mine", s.myBugReports)
	mux.HandleFunc("GET /api/v1/bug-reports/unread-count", s.bugUnreadCount)
	mux.HandleFunc("GET /api/v1/bug-reports/{id}", s.getBugReport)
	mux.HandleFunc("POST /api/v1/bug-reports/{id}/messages", s.postBugMessage)
	mux.HandleFunc("POST /api/v1/bug-reports/{id}/status", s.postBugStatus)
}

// bugCaller, istegi yapanin bu uclardaki kimligi.
type bugCaller struct {
	userID string // bos: yonetici anahtari
	name   string // yazisma satirinda gorunen ad
	admin  bool
}

// bugCallerOf: kullanici oturumu (ya da OAuth full) veya yonetici anahtari; degilse 403.
func (s *Server) bugCallerOf(w http.ResponseWriter, r *http.Request) (bugCaller, bool) {
	ctx := r.Context()
	c := bugCaller{admin: isPlatformAdmin(ctx)}
	u, ok := userFromContext(ctx)
	_, scoped := apiScopesFromContext(ctx)
	if scoped || (ok && u.Role == "api_token") || (!ok && !c.admin) {
		writeJSONError(w, http.StatusForbidden, "forbidden", "Bu islem panel oturumu gerektirir")
		return c, false
	}
	if !ok {
		c.name = "Zorven"
		return c, true
	}
	c.userID, c.name = u.ID, strings.TrimSpace(u.Name)
	if c.name == "" {
		if c.admin {
			c.name = "Zorven" // yonetici e-postasi bildirene sizmasin
		} else {
			c.name = u.Email
		}
	}
	return c, true
}

func (c bugCaller) owns(b store.BugReport) bool { return c.userID != "" && b.UserID == c.userID }

// bugReportFor, bildirimi okur; yoneticinin ya da bildirenin degilse (403 degil) 404.
func (s *Server) bugReportFor(w http.ResponseWriter, r *http.Request, c bugCaller) (store.BugReport, bool) {
	b, err := s.Store.GetBugReport(r.Context(), r.PathValue("id"))
	if err == nil && !c.admin && !c.owns(b) {
		err = store.ErrNotFound
	}
	if err != nil {
		s.failBug(w, err)
		return b, false
	}
	return b, true
}

func (s *Server) failBug(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "report_not_found", "Bildirim bulunamadi")
		return
	}
	s.fail(w, err)
}

type myBugReport struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Source       string    `json:"source"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	MessageCount int       `json:"message_count"`
	Unread       bool      `json:"unread"`
}

// myBugReports, GET /api/v1/bug-reports/mine?status=open|closed|all (varsayilan all; open = kapali olmayan).
func (s *Server) myBugReports(w http.ResponseWriter, r *http.Request) {
	c, ok := s.bugCallerOf(w, r)
	if !ok {
		return
	}
	status := r.URL.Query().Get("status")
	switch status {
	case "", "all":
		status = ""
	case "open", "closed":
	default:
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "status: open, closed ya da all olmali")
		return
	}
	pg, ok := pageOf(w, r)
	if !ok {
		return
	}
	reports, total, err := s.Store.ListUserBugReportsPage(r.Context(), c.userID, status, pg)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]myBugReport, 0, len(reports))
	for _, b := range reports {
		out = append(out, myBugReport{b.ID, b.Title, b.Source, b.Status, b.CreatedAt, b.UpdatedAt, b.MessageCount, b.Unread})
	}
	setPageTotals(w, pg, len(out), total)
	writeJSON(w, http.StatusOK, map[string]any{"reports": out})
}

// bugUnreadCount, GET /api/v1/bug-reports/unread-count.
func (s *Server) bugUnreadCount(w http.ResponseWriter, r *http.Request) {
	c, ok := s.bugCallerOf(w, r)
	if !ok {
		return
	}
	mine, admin, err := s.Store.BugUnreadCounts(r.Context(), c.userID, c.admin)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"mine": mine, "admin": admin})
}

// getBugReport, GET /api/v1/bug-reports/{id}: bildirim + yazisma; okumak gorulmus sayar.
func (s *Server) getBugReport(w http.ResponseWriter, r *http.Request) {
	c, ok := s.bugCallerOf(w, r)
	if !ok {
		return
	}
	b, ok := s.bugReportFor(w, r, c)
	if !ok {
		return
	}
	// Once isaretle, sonra oku: arada gelen mesaj gorulmemis sayilmaya devam eder.
	if err := s.Store.MarkBugReportSeen(r.Context(), b.ID, c.owns(b), c.admin); err != nil {
		s.fail(w, err)
		return
	}
	msgs, err := s.Store.ListBugMessages(r.Context(), b.ID, c.admin)
	if err != nil {
		s.fail(w, err)
		return
	}
	b.MessageCount, b.Unread = len(msgs), false
	writeJSON(w, http.StatusOK, map[string]any{"report": b, "messages": msgs})
}

// decodeBugBody, kucuk JSON govdesini cozer.
func decodeBugBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bugReportMaxBody)).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "body_too_large", "Istek govdesi en fazla 64 KiB olabilir")
			return false
		}
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "Gecersiz istek govdesi")
		return false
	}
	return true
}

var bugStatusLabels = map[string]string{"open": "Açık", "in_progress": "İşlemde", "closed": "Kapalı"}

// bugStatusNote, durum degisikliginin sistem mesaji.
func bugStatusNote(reportID, status string, c bugCaller) store.BugMessage {
	return store.BugMessage{ReportID: reportID, Author: "system", AuthorUserID: c.userID, AuthorName: c.name,
		Body: "Durum: " + bugStatusLabels[status]}
}

// auditBugStatus, durum degisikligini bildirimin kiracisinin gunlugune yazar.
func (s *Server) auditBugStatus(r *http.Request, b store.BugReport, status string) {
	action := map[string]string{"open": "bug.report_reopen", "in_progress": "bug.report_in_progress", "closed": "bug.report_close"}[status]
	tenantID := b.TenantID
	if tenantID == "" {
		tenantID = store.DefaultTenantID
	}
	s.auditFor(r, tenantID, action, b.ID, "source="+b.Source)
}

// postBugMessage, POST /api/v1/bug-reports/{id}/messages {"body":"..","internal":false}.
func (s *Server) postBugMessage(w http.ResponseWriter, r *http.Request) {
	c, ok := s.bugCallerOf(w, r)
	if !ok {
		return
	}
	b, ok := s.bugReportFor(w, r, c)
	if !ok {
		return
	}
	var body struct {
		Body     string `json:"body"`
		Internal bool   `json:"internal"`
	}
	if !decodeBugBody(w, r, &body) {
		return
	}
	text := strings.TrimSpace(body.Body)
	if n := utf8.RuneCountInString(text); n < 1 || n > bugMessageMax || strings.ContainsRune(text, 0) {
		msg := fmt.Sprintf("1..%d karakter olmali", bugMessageMax)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": map[string]string{
			"code": "validation", "field": "body", "message": "body: " + msg}})
		return
	}
	key := c.userID
	if key == "" {
		key = "admin-key"
	}
	if !s.bugMessages.Allow(key) {
		w.Header().Set("Retry-After", "60")
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "cok fazla mesaj, lutfen biraz sonra tekrar deneyin")
		return
	}
	m := store.BugMessage{ReportID: b.ID, Author: "reporter", AuthorUserID: c.userID, AuthorName: c.name, Body: text}
	var reopen *store.BugMessage
	if c.admin {
		m.Author, m.Internal = "admin", body.Internal
	} else { // bildiren ic not yazamaz; kapali bildirime yazmasi yeniden acar
		note := bugStatusNote(b.ID, "open", c)
		reopen = &note
	}
	saved, reopened, err := s.Store.AddBugMessage(r.Context(), m, reopen)
	if err != nil {
		s.failBug(w, err)
		return
	}
	// Yazan konusmayi gormustur.
	if err := s.Store.MarkBugReportSeen(r.Context(), b.ID, c.owns(b), c.admin); err != nil {
		s.logger().Warn("hata bildirimi gorulme zamani yazilamadi", "bildirim", b.ID, "hata", err)
	}
	if reopened {
		s.auditBugStatus(r, b, "open")
	}
	switch {
	case m.Internal: // ic not e-posta gondermez
	case !c.admin:
		go s.notifyBugReporterReply(b, saved)
	case !c.owns(b):
		go s.notifyBugAdminReply(b, saved)
	}
	writeJSON(w, http.StatusCreated, saved)
}

// postBugStatus, POST /api/v1/bug-reports/{id}/status {"status":"open|in_progress|closed"}.
func (s *Server) postBugStatus(w http.ResponseWriter, r *http.Request) {
	c, ok := s.bugCallerOf(w, r)
	if !ok {
		return
	}
	b, ok := s.bugReportFor(w, r, c)
	if !ok {
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if !decodeBugBody(w, r, &body) {
		return
	}
	if bugStatusLabels[body.Status] == "" {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "status: open, in_progress ya da closed olmali")
		return
	}
	if !c.admin && body.Status == "in_progress" {
		writeJSONError(w, http.StatusForbidden, "forbidden", "Bu durumu yalniz yonetici ayarlayabilir")
		return
	}
	updated, changed, err := s.Store.SetBugReportStatus(r.Context(), b.ID, body.Status, auditActor(r), bugStatusNote(b.ID, body.Status, c))
	if err != nil {
		s.failBug(w, err)
		return
	}
	if changed {
		s.auditBugStatus(r, updated, body.Status)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": updated.Status})
}

func bugMailCRLF(v string) string {
	return strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\n", "\r\n")
}

// notifyBugAdminReply, yoneticinin herkese acik yanitini bildirene yollar (user_email, yoksa email).
func (s *Server) notifyBugAdminReply(b store.BugReport, m store.BugMessage) {
	var to string
	for _, candidate := range []string{b.UserEmail, b.Email} {
		if a, err := mail.ParseAddress(candidate); err == nil {
			to = a
			break
		}
	}
	if s.MailSender == nil || to == "" {
		return
	}
	domain := s.platformDomainOr("zorven.app")
	subject, text, hdr := bugAdminReplyMail(b, m, domain)
	if _, err := s.MailSender.SendWithHeaders("Zorven <no-reply@"+domain+">", to, subject, text, "", "", hdr, nil); err != nil {
		s.logger().Warn("hata bildirimi yaniti e-postasi gonderilemedi", "bildirim", b.ID, "hata", err)
	}
}

func bugAdminReplyMail(b store.BugReport, m store.BugMessage, domain string) (subject, text string, hdr []string) {
	subject = "Re: Hata bildirimi " + b.Title
	var tr, en string
	if b.UserID != "" {
		link := "https://panel." + domain + "/bugs/" + b.ID
		tr = "Yanıtlamak için: " + link
		en = "Reply here: " + link
	} else {
		// Kimliksiz bildirimin panelde sahibi yok; destek adresi sitede yayinlidir.
		tr = fmt.Sprintf("Yanıtlamak için bu e-postayı yanıtlayın (support@%s) ya da yeni bir hata bildirimi gönderin.", domain)
		en = fmt.Sprintf("To reply, answer this e-mail (support@%s) or file a new bug report.", domain)
		hdr = []string{"Reply-To: support@" + domain}
	}
	text = fmt.Sprintf("\"%s\" başlıklı hata bildiriminize yanıt verildi.\r\nThere is a reply to your bug report \"%s\".\r\n\r\n"+
		"%s\r\n\r\n%s\r\n%s\r\n", b.Title, b.Title, bugMailCRLF(m.Body), tr, en)
	return subject, text, hdr
}

// notifyBugReporterReply, bildirenin mesajini yonetici alicilarina yollar (yeni bildirimle ayni zincir).
func (s *Server) notifyBugReporterReply(b store.BugReport, m store.BugMessage) {
	if s.MailSender == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	domain := s.platformDomainOr("zorven.app")
	subject := "Re: Hata bildirimi " + b.Title
	text := fmt.Sprintf("Kimlik: %s\r\nBaşlık: %s\r\nYazan: %s (%s)\r\n\r\n%s\r\n\r\nYazışma: https://panel.%s/bugs/%s\r\n",
		b.ID, b.Title, m.AuthorName, b.UserEmail, bugMailCRLF(m.Body), domain, b.ID)
	hdr := bugReplyTo(b)
	for _, addr := range s.bugRecipients(ctx, domain) {
		if _, err := s.MailSender.SendWithHeaders("Zorven <no-reply@"+domain+">", addr, subject, text, "", "", hdr, nil); err != nil {
			s.logger().Warn("hata bildirimi e-postasi gonderilemedi", "bildirim", b.ID, "hata", err)
		}
	}
}

// bugReplyTo, yonetici e-postalarinin Reply-To'su: bildirenin adresi.
func bugReplyTo(b store.BugReport) []string {
	for _, candidate := range []string{b.Email, b.UserEmail} {
		if a, err := mail.ParseAddress(candidate); err == nil {
			return []string{"Reply-To: " + a}
		}
	}
	return nil
}
