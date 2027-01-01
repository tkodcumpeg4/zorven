package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/mail"
	"github.com/tkodcumpeg4/zorven/server/ratelimit"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/store/pgstore"
)

type bugFake struct {
	store.Store
	mu    sync.Mutex
	saved []store.BugReport
	msgs  []store.BugMessage
	seenR map[string]int // rapor -> gorulen mesaj sayisi (bildiren)
	seenA map[string]int
}

func (f *bugFake) CreateBugReport(_ context.Context, b store.BugReport) (store.BugReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b.ID, b.Status = fmt.Sprintf("bug_%016d", len(f.saved)+1), "open"
	f.saved = append(f.saved, b)
	return b, nil
}

func (f *bugFake) find(id string) *store.BugReport {
	for i := range f.saved {
		if f.saved[i].ID == id {
			return &f.saved[i]
		}
	}
	return nil
}

func (f *bugFake) GetBugReport(_ context.Context, id string) (store.BugReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b := f.find(id); b != nil {
		return *b, nil
	}
	return store.BugReport{}, store.ErrNotFound
}

func (f *bugFake) unread(id, author string, seen map[string]int) bool {
	for i, m := range f.msgs {
		if m.ReportID == id && m.Author == author && !(author == "admin" && m.Internal) && i >= seen[id] {
			return true
		}
	}
	return false
}

func (f *bugFake) count(id string, internal bool) (n int) {
	for _, m := range f.msgs {
		if m.ReportID == id && (internal || !m.Internal) {
			n++
		}
	}
	return n
}

func (f *bugFake) ListBugReportsPage(_ context.Context, flt store.BugReportFilter, _ store.Page) ([]store.BugReport, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []store.BugReport{}
	for _, b := range f.saved {
		if (flt.Status == "" || b.Status == flt.Status) && strings.Contains(b.Title+b.Description+b.Email+b.UserEmail, flt.Query) {
			b.MessageCount, b.Unread = f.count(b.ID, true), f.unread(b.ID, "reporter", f.seenA)
			out = append(out, b)
		}
	}
	return out, len(out), nil
}

func (f *bugFake) ListUserBugReportsPage(_ context.Context, userID, status string, _ store.Page) ([]store.BugReport, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []store.BugReport{}
	for _, b := range f.saved {
		if userID != "" && b.UserID == userID && (status == "" || (status == "closed") == (b.Status == "closed")) {
			b.MessageCount, b.Unread = f.count(b.ID, false), f.unread(b.ID, "admin", f.seenR)
			out = append(out, b)
		}
	}
	return out, len(out), nil
}

func (f *bugFake) ListBugMessages(_ context.Context, id string, internal bool) ([]store.BugMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []store.BugMessage{}
	for _, m := range f.msgs {
		if m.ReportID == id && (internal || !m.Internal) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *bugFake) add(m store.BugMessage) store.BugMessage {
	m.ID = fmt.Sprintf("bgm_%016d", len(f.msgs)+1)
	f.msgs = append(f.msgs, m)
	return m
}

func (f *bugFake) AddBugMessage(_ context.Context, m store.BugMessage, reopen *store.BugMessage) (store.BugMessage, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.find(m.ReportID)
	if b == nil {
		return m, false, store.ErrNotFound
	}
	saved := f.add(m)
	if reopen != nil && b.Status == "closed" {
		b.Status = "open"
		f.add(*reopen)
		return saved, true, nil
	}
	return saved, false, nil
}

func (f *bugFake) SetBugReportStatus(_ context.Context, id, status, _ string, note store.BugMessage) (store.BugReport, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.find(id)
	if b == nil {
		return store.BugReport{}, false, store.ErrNotFound
	}
	changed := b.Status != status
	if changed {
		b.Status = status
		note.ReportID = id
		f.add(note)
	}
	return *b, changed, nil
}

func (f *bugFake) MarkBugReportSeen(_ context.Context, id string, reporter, admin bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.seenR == nil {
		f.seenR, f.seenA = map[string]int{}, map[string]int{}
	}
	if reporter {
		f.seenR[id] = len(f.msgs)
	}
	if admin {
		f.seenA[id] = len(f.msgs)
	}
	return nil
}

func (f *bugFake) BugUnreadCounts(_ context.Context, userID string, includeAdmin bool) (mine, admin int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.saved {
		if userID != "" && b.UserID == userID && f.unread(b.ID, "admin", f.seenR) {
			mine++
		}
		if includeAdmin && f.unread(b.ID, "reporter", f.seenA) {
			admin++
		}
	}
	return mine, admin, nil
}

func (f *bugFake) GetDefaultProject(context.Context, string) (store.Project, error) {
	return store.Project{}, store.ErrNotFound
}

func bugRequest(h http.Handler, method, path, body string, ctx context.Context) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if ctx != nil {
		r = r.WithContext(ctx)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const bugOK = `{"title":"Baslik","description":"Yeterince uzun aciklama","source":"site"}`

func bugRig() (*bugFake, http.Handler, *Middleware) {
	fake := &bugFake{}
	mux := (&Server{Store: fake}).Routes()
	mw := &Middleware{Limiter: ratelimit.New(1000, 1000), Next: mux, PublicPaths: map[string]bool{}}
	return fake, mux, mw
}

func TestBugReportValidationAndHoneypot(t *testing.T) {
	fake, _, mw := bugRig()
	for field, body := range map[string]string{
		"title":       `{"title":"ab","description":"Yeterince uzun aciklama","source":"site"}`,
		"description": `{"title":"Baslik","description":"kisa","source":"site"}`,
		"source":      `{"title":"Baslik","description":"Yeterince uzun aciklama","source":"x"}`,
		"email":       `{"title":"Baslik","description":"Yeterince uzun aciklama","source":"site","email":"bozuk"}`,
		"version":     `{"title":"Baslik","description":"Yeterince uzun aciklama","source":"cli","version":"` + strings.Repeat("1", 41) + `"}`,
		"diagnostics": `{"title":"Baslik","description":"Yeterince uzun aciklama","source":"cli","diagnostics":"` + strings.Repeat("d", 16001) + `"}`,
	} {
		w := bugRequest(mw, "POST", bugReportPath, body, nil)
		var e struct {
			Error struct{ Code, Message, Field string } `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		if w.Code != http.StatusUnprocessableEntity || e.Error.Code != "validation" || e.Error.Field != field || e.Error.Message == "" {
			t.Errorf("%s: %d %s", field, w.Code, w.Body)
		}
	}
	big := `{"title":"Baslik","description":"` + strings.Repeat("a", bugReportMaxBody) + `","source":"site"}`
	if w := bugRequest(mw, "POST", bugReportPath, big, nil); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("buyuk govde: %d", w.Code)
	}
	w := bugRequest(mw, "POST", bugReportPath, `{"title":"x","website":"http://spam"}`, nil)
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"id":"bug_`) {
		t.Errorf("tuzak: %d %s", w.Code, w.Body)
	}
	if len(fake.saved) != 0 {
		t.Fatalf("hicbiri kaydedilmemeliydi: %v", fake.saved)
	}
}

func TestBugReportAnonymousAndRateLimit(t *testing.T) {
	fake, _, mw := bugRig()
	// Gecersiz kimlik: istek yine kimliksiz kabul edilir.
	r := httptest.NewRequest("POST", bugReportPath, strings.NewReader(bugOK))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer bozuk")
	w := httptest.NewRecorder()
	mw.ServeHTTP(w, r)
	if w.Code != http.StatusCreated || fake.saved[0].TenantID != "" || fake.saved[0].IP == "" {
		t.Fatalf("kimliksiz: %d %s %+v", w.Code, w.Body, fake.saved)
	}
	for i := 1; i < bugPerHour; i++ {
		if w := bugRequest(mw, "POST", bugReportPath, bugOK, nil); w.Code != http.StatusCreated {
			t.Fatalf("%d. istek: %d", i+1, w.Code)
		}
	}
	w = bugRequest(mw, "POST", bugReportPath, bugOK, nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || len(fake.saved) != bugPerHour {
		t.Fatalf("kota: %d, kayit=%d", w.Code, len(fake.saved))
	}
}

func TestBugReportAttachesIdentity(t *testing.T) {
	fake, _, mw := bugRig()
	full, id, hash, err := auth.GenerateAdmin()
	if err != nil {
		t.Fatal(err)
	}
	mw.Key = AdminKey{TokenID: id, Hash: hash}
	r := httptest.NewRequest("POST", bugReportPath, strings.NewReader(bugOK))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+full)
	w := httptest.NewRecorder()
	mw.ServeHTTP(w, r)
	if w.Code != http.StatusCreated || len(fake.saved) != 1 || fake.saved[0].TenantID != store.DefaultTenantID {
		t.Fatalf("kimlikli: %d %s %+v", w.Code, w.Body, fake.saved)
	}
}

func TestBugReportAdminGateCloseReopen(t *testing.T) {
	fake, mux, _ := bugRig()
	if w := bugRequest(mux, "POST", bugReportPath, bugOK, nil); w.Code != http.StatusCreated {
		t.Fatalf("olustur: %d", w.Code)
	}
	tenant := withTenant(context.Background(), "ten_a")
	base := "/api/v1/admin/bug-reports"
	closePath := base + "/bug_0000000000000001/close"
	for _, c := range [][2]string{{"GET", base}, {"POST", closePath}, {"POST", base + "/bug_0000000000000001/reopen"}} {
		if w := bugRequest(mux, c[0], c[1], "", tenant); w.Code != http.StatusForbidden {
			t.Errorf("%v: kiraci %d", c, w.Code)
		}
	}
	admin := withPlatformAdmin(tenant)
	if w := bugRequest(mux, "POST", closePath, "", admin); w.Code != http.StatusOK || fake.saved[0].Status != "closed" {
		t.Fatalf("kapat: %d %s", w.Code, w.Body)
	}
	var list struct {
		Reports []store.BugReport `json:"reports"`
	}
	w := bugRequest(mux, "GET", base+"?status=closed", "", admin)
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Reports) != 1 || w.Header().Get("X-Total-Count") != "1" {
		t.Fatalf("liste: %s", w.Body)
	}
	if w := bugRequest(mux, "POST", base+"/bug_0000000000000001/reopen", "", admin); w.Code != http.StatusOK || fake.saved[0].Status != "open" {
		t.Fatalf("yeniden ac: %d", w.Code)
	}
	if w := bugRequest(mux, "GET", base+"?status=x", "", admin); w.Code != http.StatusBadRequest {
		t.Errorf("gecersiz status: %d", w.Code)
	}
	if w := bugRequest(mux, "POST", base+"/bug_yok/close", "", admin); w.Code != http.StatusNotFound {
		t.Errorf("olmayan: %d", w.Code)
	}
}

// bugOwnersFake, platform sahiplerini veren depo.
type bugOwnersFake struct{ bugFake }

func (*bugOwnersFake) TenantOwners(_ context.Context, tenantID string) ([]pgstore.TenantOwner, error) {
	if tenantID != store.DefaultTenantID {
		return nil, nil
	}
	return []pgstore.TenantOwner{{Email: "owner@example.com"}}, nil
}

func TestBugReportMailAndRecipients(t *testing.T) {
	bugFile := filepath.Join(t.TempDir(), "bug")
	t.Setenv("ZORVEN_BUG_NOTIFY_FILE", bugFile)
	smtpSrv, addr := startFakeSMTP(t)
	s := &Server{Store: &bugOwnersFake{}, MailSender: mail.NewSender(addr, "mail.example.test")}
	if got := s.bugRecipients(context.Background(), "example.test"); !slices.Equal(got, []string{"owner@example.com"}) {
		t.Fatalf("platform sahibi: %v", got)
	}
	none := &Server{Store: &bugFake{}}
	if got := none.bugRecipients(context.Background(), "example.test"); !slices.Equal(got, []string{"support@example.test"}) {
		t.Fatalf("varsayilan alici: %v", got)
	}
	if err := os.WriteFile(bugFile, []byte("bug@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.bugRecipients(context.Background(), "example.test"); !slices.Equal(got, []string{"bug@example.com"}) {
		t.Fatalf("bug-notify alicisi: %v", got)
	}
	s.notifyBugReport(store.BugReport{ID: "bug_1", Title: "Acilmiyor", Description: "ayrinti", Source: "cli", Email: "k@example.com"})
	if m := smtpSrv.lastMessage(t); !strings.Contains(m.subject, "(cli): Acilmiyor") {
		t.Errorf("konu: %q", m.subject)
	}
}
