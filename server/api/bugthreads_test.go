package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/mail"
	"github.com/tkodcumpeg4/zorven/server/store"
)

const (
	bugID     = "bug_0000000000000001"
	bugAnon   = "bug_0000000000000002"
	bugThread = bugReportPath + "/" + bugID
)

func bugUser(tenant, id, email, name string) context.Context {
	return withUser(withTenant(context.Background(), tenant), &AuthUser{ID: id, Email: email, Name: name, TenantID: tenant, Role: "member"})
}

// bugThreadRig: bir oturumlu (usr_rep) ve bir kimliksiz bildirim.
func bugThreadRig(t *testing.T) (f *bugFake, mux http.Handler, rep, other, admin context.Context) {
	t.Helper()
	f, mux, _ = bugRig()
	rep = bugUser("ten_a", "usr_rep", "rep@example.com", "Rep Kisi")
	other = bugUser("ten_a", "usr_oth", "oth@example.com", "Baska Uye")
	admin = withPlatformAdmin(bugUser(store.DefaultTenantID, "usr_adm", "adm@example.com", "Yonetici"))
	if w := bugRequest(mux, "POST", bugReportPath, bugOK, rep); w.Code != http.StatusCreated {
		t.Fatalf("olustur: %d %s", w.Code, w.Body)
	}
	if w := bugRequest(mux, "POST", bugReportPath, bugOK, nil); w.Code != http.StatusCreated {
		t.Fatalf("kimliksiz olustur: %d", w.Code)
	}
	return f, mux, rep, other, admin
}

func bugJSON[T any](t *testing.T, w *httptest.ResponseRecorder, code int) T {
	t.Helper()
	var v T
	if w.Code != code {
		t.Fatalf("beklenen %d, alinan %d %s", code, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

type bugDetail struct {
	Report   map[string]any   `json:"report"`
	Messages []map[string]any `json:"messages"`
}

type bugMine struct {
	Reports []map[string]any `json:"reports"`
}

func TestBugThreadOwnership(t *testing.T) {
	f, mux, rep, other, admin := bugThreadRig(t)
	stranger := bugUser("ten_b", "usr_x", "x@example.com", "X")
	for name, ctx := range map[string]context.Context{"ayni kiraci": other, "baska kiraci": stranger} {
		for _, c := range [][3]string{
			{"GET", bugThread, ""},
			{"POST", bugThread + "/messages", `{"body":"merhaba"}`},
			{"POST", bugThread + "/status", `{"status":"closed"}`},
			{"POST", bugThread + "/status", `{"status":"in_progress"}`},
			{"GET", bugReportPath + "/" + bugAnon, ""},
		} {
			w := bugRequest(mux, c[0], c[1], c[2], ctx)
			if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "report_not_found") {
				t.Errorf("%s %v: %d %s", name, c, w.Code, w.Body)
			}
		}
		if l := bugJSON[bugMine](t, bugRequest(mux, "GET", bugReportPath+"/mine", "", ctx), 200); len(l.Reports) != 0 {
			t.Errorf("%s listede gormemeli: %v", name, l.Reports)
		}
	}
	// Bildiren kimliksiz bildirimi goremez; yonetici ikisini de gorur.
	if w := bugRequest(mux, "GET", bugReportPath+"/"+bugAnon, "", rep); w.Code != http.StatusNotFound {
		t.Errorf("kimliksiz bildirim: %d", w.Code)
	}
	bugJSON[bugDetail](t, bugRequest(mux, "GET", bugReportPath+"/"+bugAnon, "", admin), 200)
	if w := bugRequest(mux, "GET", bugReportPath+"/bug_yok", "", admin); w.Code != http.StatusNotFound {
		t.Errorf("olmayan: %d", w.Code)
	}
	d := bugJSON[bugDetail](t, bugRequest(mux, "GET", bugThread, "", rep), 200)
	for _, k := range []string{"id", "title", "description", "diagnostics", "ip", "user_agent", "status", "updated_at", "message_count", "unread"} {
		if _, ok := d.Report[k]; !ok {
			t.Errorf("alan eksik: %s", k)
		}
	}
	if d.Messages == nil || len(f.msgs) != 0 {
		t.Errorf("bos mesaj listesi: %v %v", d.Messages, f.msgs)
	}
	l := bugJSON[bugMine](t, bugRequest(mux, "GET", bugReportPath+"/mine", "", rep), 200)
	if len(l.Reports) != 1 || l.Reports[0]["id"] != bugID || len(l.Reports[0]) != 8 {
		t.Errorf("mine: %v", l.Reports)
	}
	// Kimliksiz yonetici anahtari: /mine bos, literal yollar {id}'ye dusmez.
	keyCtx := withPlatformAdmin(withTenant(context.Background(), store.DefaultTenantID))
	if l := bugJSON[bugMine](t, bugRequest(mux, "GET", bugReportPath+"/mine", "", keyCtx), 200); len(l.Reports) != 0 {
		t.Errorf("anahtar mine: %v", l.Reports)
	}
	if w := bugRequest(mux, "GET", bugReportPath+"/mine?status=x", "", rep); w.Code != http.StatusBadRequest {
		t.Errorf("mine status: %d", w.Code)
	}
}

func TestBugThreadInternalUnreadAndReopen(t *testing.T) {
	f, mux, rep, _, admin := bugThreadRig(t)
	post := func(ctx context.Context, body string) map[string]any {
		return bugJSON[map[string]any](t, bugRequest(mux, "POST", bugThread+"/messages", body, ctx), 201)
	}
	counts := func(ctx context.Context) map[string]int {
		return bugJSON[map[string]int](t, bugRequest(mux, "GET", bugReportPath+"/unread-count", "", ctx), 200)
	}

	if m := post(admin, `{"body":"gizli not","internal":true}`); m["internal"] != true || m["author"] != "admin" {
		t.Fatalf("ic not: %v", m)
	}
	if c := counts(rep); c["mine"] != 0 || c["admin"] != 0 {
		t.Errorf("ic not sayilmamali: %v", c)
	}
	d := bugJSON[bugDetail](t, bugRequest(mux, "GET", bugThread, "", rep), 200)
	if len(d.Messages) != 0 || d.Report["message_count"] != float64(0) {
		t.Fatalf("ic not bildirene sizdi: %v", d.Messages)
	}

	post(admin, `{"body":"  yanit  "}`)
	if c := counts(rep); c["mine"] != 1 {
		t.Errorf("okunmamis: %v", c)
	}
	l := bugJSON[bugMine](t, bugRequest(mux, "GET", bugReportPath+"/mine", "", rep), 200)
	if l.Reports[0]["unread"] != true || l.Reports[0]["message_count"] != float64(1) {
		t.Errorf("mine: %v", l.Reports)
	}
	d = bugJSON[bugDetail](t, bugRequest(mux, "GET", bugThread, "", rep), 200)
	if len(d.Messages) != 1 || d.Messages[0]["body"] != "yanit" {
		t.Fatalf("mesajlar: %v", d.Messages)
	}
	if _, leak := d.Messages[0]["author_user_id"]; leak || len(d.Messages[0]) != 6 {
		t.Errorf("mesaj sekli: %v", d.Messages[0])
	}
	if c := counts(rep); c["mine"] != 0 {
		t.Errorf("okundu: %v", c)
	}

	// Bildiren ic not yazamaz; yonetici okunmamisi.
	if m := post(rep, `{"body":"cevap","internal":true}`); m["internal"] != false || m["author"] != "reporter" || m["author_name"] != "Rep Kisi" {
		t.Errorf("bildiren mesaji: %v", m)
	}
	if c := counts(admin); c["admin"] != 1 {
		t.Errorf("yonetici okunmamis: %v", c)
	}
	bugJSON[bugDetail](t, bugRequest(mux, "GET", bugThread, "", admin), 200)
	if c := counts(admin); c["admin"] != 0 {
		t.Errorf("yonetici okudu: %v", c)
	}

	// Kapali bildirime bildiren yazinca yeniden acilir.
	if w := bugRequest(mux, "POST", bugThread+"/status", `{"status":"closed"}`, rep); w.Code != http.StatusOK {
		t.Fatalf("kapat: %d %s", w.Code, w.Body)
	}
	before := len(f.msgs)
	post(rep, `{"body":"hala oluyor"}`)
	got, _ := f.GetBugReport(context.Background(), bugID)
	last := f.msgs[len(f.msgs)-1]
	if got.Status != "open" || len(f.msgs) != before+2 || last.Author != "system" || last.Body != "Durum: Açık" {
		t.Fatalf("yeniden acilmadi: %s %+v", got.Status, last)
	}
	// Yonetici mesaji kapali bildirimi acmaz.
	bugRequest(mux, "POST", bugThread+"/status", `{"status":"closed"}`, admin)
	post(admin, `{"body":"kapali kalir"}`)
	if got, _ := f.GetBugReport(context.Background(), bugID); got.Status != "closed" {
		t.Errorf("yonetici mesaji acmamali: %s", got.Status)
	}
}

func TestBugThreadStatusPermissions(t *testing.T) {
	f, mux, rep, _, admin := bugThreadRig(t)
	set := func(ctx context.Context, body string) *httptest.ResponseRecorder {
		return bugRequest(mux, "POST", bugThread+"/status", body, ctx)
	}
	if w := set(rep, `{"status":"in_progress"}`); w.Code != http.StatusForbidden {
		t.Errorf("bildiren in_progress: %d", w.Code)
	}
	if w := set(rep, `{"status":"x"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_request") {
		t.Errorf("gecersiz: %d %s", w.Code, w.Body)
	}
	if w := set(rep, `{`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_json") {
		t.Errorf("bozuk json: %d %s", w.Code, w.Body)
	}
	for _, c := range []struct {
		ctx    context.Context
		status string
	}{{admin, "in_progress"}, {rep, "closed"}, {rep, "closed"}, {rep, "open"}, {admin, "closed"}, {admin, "open"}} {
		w := set(c.ctx, `{"status":"`+c.status+`"}`)
		if got := bugJSON[map[string]any](t, w, 200); got["status"] != c.status || got["ok"] != true {
			t.Fatalf("%s: %v", c.status, got)
		}
	}
	if len(f.msgs) != 5 { // tekrar eden "closed" mesaj eklemez
		t.Fatalf("sistem mesajlari: %+v", f.msgs)
	}
	if m := f.msgs[0]; m.Author != "system" || m.Body != "Durum: İşlemde" || m.AuthorName != "Yonetici" {
		t.Errorf("sistem mesaji: %+v", m)
	}
	// Eski yonetici uclari da sistem mesaji ekler.
	base := "/api/v1/admin/bug-reports/" + bugID
	if w := bugRequest(mux, "POST", base+"/close", "", admin); w.Code != 200 || len(f.msgs) != 6 {
		t.Errorf("eski kapat: %d %d", w.Code, len(f.msgs))
	}
	// Yonetici listesi: in_progress suzgeci, q aramasi, message_count/unread.
	set(admin, `{"status":"in_progress"}`)
	list := bugJSON[bugMine](t, bugRequest(mux, "GET", "/api/v1/admin/bug-reports?status=in_progress", "", admin), 200)
	if len(list.Reports) != 1 || list.Reports[0]["message_count"] != float64(7) || list.Reports[0]["unread"] != false {
		t.Errorf("in_progress: %v", list.Reports)
	}
	if l := bugJSON[bugMine](t, bugRequest(mux, "GET", "/api/v1/admin/bug-reports?status=all&q=rep@example", "", admin), 200); len(l.Reports) != 1 {
		t.Errorf("q: %v", l.Reports)
	}
	if w := bugRequest(mux, "GET", "/api/v1/admin/bug-reports?q="+strings.Repeat("a", 201), "", admin); w.Code != 400 {
		t.Errorf("uzun q: %d", w.Code)
	}
}

func TestBugThreadValidationAndRateLimit(t *testing.T) {
	_, mux, rep, other, admin := bugThreadRig(t)
	send := func(ctx context.Context, body string) *httptest.ResponseRecorder {
		return bugRequest(mux, "POST", bugThread+"/messages", body, ctx)
	}
	for _, body := range []string{`{"body":""}`, `{"body":"   "}`, `{"body":"` + strings.Repeat("a", 8001) + `"}`} {
		if w := send(rep, body); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"field":"body"`) {
			t.Errorf("dogrulama: %d", w.Code)
		}
	}
	if w := send(rep, `{"body":"`+strings.Repeat("ş", 8000)+`"}`); w.Code != http.StatusCreated {
		t.Errorf("8000 karakter: %d %s", w.Code, w.Body)
	}
	for i := 1; i < bugMessagePerMinute; i++ {
		if w := send(rep, `{"body":"m"}`); w.Code != http.StatusCreated {
			t.Fatalf("%d. mesaj: %d", i+1, w.Code)
		}
	}
	if w := send(rep, `{"body":"m"}`); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("kota: %d", w.Code)
	}
	if w := send(admin, `{"body":"m"}`); w.Code != http.StatusCreated {
		t.Errorf("kota kullanici basina olmali: %d", w.Code)
	}
	if w := send(other, `{"body":"m"}`); w.Code != http.StatusNotFound {
		t.Errorf("baskasi: %d", w.Code)
	}
}

func TestBugThreadAuthThroughMiddleware(t *testing.T) {
	f, _, mw := bugRig()
	for _, c := range [][2]string{
		{"GET", bugReportPath + "/mine"}, {"GET", bugReportPath + "/unread-count"}, {"GET", bugThread},
		{"POST", bugThread + "/messages"}, {"POST", bugThread + "/status"}, {"GET", bugReportPath}, {"POST", bugReportPath + "/"},
	} {
		if w := bugRequest(mw, c[0], c[1], `{}`, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%v: kimliksiz %d", c, w.Code)
		}
	}
	if w := bugRequest(mw, "POST", bugReportPath, bugOK, nil); w.Code != http.StatusCreated || len(f.saved) != 1 {
		t.Errorf("herkese acik POST: %d", w.Code)
	}
	for _, c := range [][2]string{{"GET", "/mine"}, {"GET", "/unread-count"}, {"GET", "/" + bugID}, {"POST", "/" + bugID + "/messages"}, {"POST", "/" + bugID + "/status"}} {
		if tokenMayAccess(c[0], bugReportPath+c[1]) {
			t.Errorf("token'a kapali olmali: %v", c)
		}
	}
	// Token principal'i isleyiciye ulassa bile reddedilir.
	tok := withAPIScopes(bugUser("ten_a", "usr_rep", "rep@example.com", "R"), []string{"*"})
	_, mux, _ := bugRig()
	if w := bugRequest(mux, "GET", bugReportPath+"/mine", "", tok); w.Code != http.StatusForbidden {
		t.Errorf("token: %d", w.Code)
	}
	// Oturumsuz ve yonetici olmayan cagiran (istemci vb.) reddedilir.
	if w := bugRequest(mux, "GET", bugReportPath+"/mine", "", withTenant(context.Background(), "ten_a")); w.Code != http.StatusForbidden {
		t.Errorf("kullanicisiz: %d", w.Code)
	}
	// Yonetici anahtari zincirden gecer.
	full, id, hash, err := auth.GenerateAdmin()
	if err != nil {
		t.Fatal(err)
	}
	mw.Key = AdminKey{TokenID: id, Hash: hash}
	r := httptest.NewRequest("GET", bugThread, nil)
	r.Header.Set("Authorization", "Bearer "+full)
	w := httptest.NewRecorder()
	mw.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Errorf("anahtar: %d %s", w.Code, w.Body)
	}
}

func TestBugThreadMail(t *testing.T) {
	dir := t.TempDir()
	bugFile := filepath.Join(dir, "bug")
	if err := os.WriteFile(bugFile, []byte("bug@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZORVEN_BUG_NOTIFY_FILE", bugFile)
	smtpSrv, addr := startFakeSMTP(t)
	s := &Server{Store: &bugFake{}, MailSender: mail.NewSender(addr, "mail.example.test"), PlatformDomain: "example.test"}
	raw := func() (string, string) {
		smtpSrv.mu.Lock()
		defer smtpSrv.mu.Unlock()
		return smtpSrv.rcpts[len(smtpSrv.rcpts)-1], smtpSrv.data[len(smtpSrv.data)-1]
	}
	msg := store.BugMessage{Body: "deneme yaniti", AuthorName: "Rep"}

	owned := store.BugReport{ID: "bug_1", Title: "Acilmiyor", UserID: "u", UserEmail: "oturum@example.com", Email: "form@example.com"}
	s.notifyBugAdminReply(owned, msg)
	rcpt, data := raw()
	m := smtpSrv.lastMessage(t)
	if !strings.Contains(rcpt, "oturum@example.com") || m.subject != "Re: Hata bildirimi Acilmiyor" ||
		!strings.Contains(m.text, "deneme yaniti") || !strings.Contains(m.text, "https://panel.example.test/bugs/bug_1") {
		t.Errorf("sahipli: %s %+v\n%s", rcpt, m, data)
	}

	s.notifyBugAdminReply(store.BugReport{ID: "bug_2", Title: "Anonim", Email: "form@example.com"}, msg)
	rcpt, data = raw()
	m = smtpSrv.lastMessage(t)
	if !strings.Contains(rcpt, "form@example.com") || strings.Contains(m.text, "/bugs/") || !strings.Contains(data, "Reply-To: support@example.test") {
		t.Errorf("anonim: %s\n%s", rcpt, data)
	}

	n := len(smtpSrv.data)
	s.notifyBugAdminReply(store.BugReport{ID: "bug_3", Title: "Adressiz"}, msg)
	if len(smtpSrv.data) != n {
		t.Error("adressiz bildirime e-posta gitmemeli")
	}

	s.notifyBugReporterReply(owned, msg)
	rcpt, data = raw()
	m = smtpSrv.lastMessage(t)
	if !strings.Contains(rcpt, "bug@example.com") || !strings.Contains(m.text, "https://panel.example.test/bugs/bug_1") ||
		!strings.Contains(data, "Reply-To: form@example.com") {
		t.Errorf("yoneticiye: %s\n%s", rcpt, data)
	}

	if _, text := bugReportMail(owned, "example.test"); !strings.Contains(text, "https://panel.example.test/bugs/bug_1") || strings.Contains(text, "tab=bugs") {
		t.Errorf("yeni bildirim baglantisi: %s", text)
	}

	// Gonderim hatasi istegi bozmaz; ic not e-posta gondermez.
	f := &bugFake{}
	srv := &Server{Store: f, MailSender: mail.NewSender("127.0.0.1:1", "mail.example.test")}
	mux := srv.Routes()
	admin := withPlatformAdmin(bugUser(store.DefaultTenantID, "usr_adm", "adm@example.com", "Y"))
	bugRequest(mux, "POST", bugReportPath, bugOK, bugUser("ten_a", "usr_rep", "rep@example.com", "R"))
	if w := bugRequest(mux, "POST", bugThread+"/messages", `{"body":"yanit"}`, admin); w.Code != http.StatusCreated {
		t.Errorf("mail hatasi: %d %s", w.Code, w.Body)
	}
}
