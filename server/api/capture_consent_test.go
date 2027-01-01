package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tkodcumpeg4/zorven/server/auth"
	"github.com/tkodcumpeg4/zorven/server/reqlog"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tunnel"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// consentStore: bellek ici minimal depo (yalniz gereken yontemler).
type consentStore struct {
	store.Store
	tokenID, tokenHash string
}

func (c consentStore) client() store.Client {
	return store.Client{ID: "cli_a", TenantID: "ten_a", Name: "pc", TokenID: c.tokenID, TokenHash: c.tokenHash}
}
func (c consentStore) GetClientByTokenID(_ context.Context, id string) (store.Client, error) {
	if id != c.tokenID {
		return store.Client{}, store.ErrNotFound
	}
	return c.client(), nil
}
func (c consentStore) GetClient(_ context.Context, tenantID, id string) (store.Client, error) {
	if id != "cli_a" || tenantID != "ten_a" {
		return store.Client{}, store.ErrNotFound
	}
	return c.client(), nil
}
func (consentStore) ListTunnelsByClient(context.Context, string) ([]store.Tunnel, error) {
	return nil, nil
}
func (consentStore) ListHostnamesByClient(context.Context, string) ([]store.Hostname, error) {
	return nil, nil
}
func (consentStore) UpdateDeviceInfo(context.Context, string, store.DeviceInfo) error { return nil }
func (consentStore) TouchDeviceSeen(context.Context, string) error                    { return nil }
func (consentStore) GetDeviceConfigByClient(context.Context, string) (*protocol.AgentSettings, error) {
	return nil, nil
}
func (consentStore) GetMemberRole(_ context.Context, _, userID string) (string, error) {
	if userID == "u_member" {
		return "member", nil
	}
	return "owner", nil
}
func (consentStore) GetTunnel(_ context.Context, tenantID, id string) (store.Tunnel, error) {
	if tenantID != "ten_a" || id != "tun_a" {
		return store.Tunnel{}, store.ErrNotFound
	}
	return store.Tunnel{ID: "tun_a", TenantID: "ten_a", ClientID: "cli_a"}, nil
}

func consentReq(method, url, body, tenant, uid, role string) *http.Request {
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	ctx := withUser(withTenant(r.Context(), tenant), &AuthUser{ID: uid, Email: uid + "@test", Role: role})
	return r.WithContext(ctx)
}

// consentAgent, tunele gelen HTTP isteklerini sayan sahte ajan.
type consentAgent struct {
	mu   sync.Mutex
	reqs []string // yontem
}

func (a *consentAgent) seen() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.reqs...)
}

func newConsentEnv(t *testing.T) (*Server, *consentAgent) {
	t.Helper()
	full, tokID, hash, err := auth.GenerateClient()
	if err != nil {
		t.Fatal(err)
	}
	st := consentStore{tokenID: tokID, tokenHash: hash}
	hub := tunnel.NewHub()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	tsrv := httptest.NewServer(&tunnel.Handler{Store: st, Hub: hub, Log: quiet})
	t.Cleanup(tsrv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(tsrv.URL, "http")+"/",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + full}}})
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadLimit(protocol.WSReadLimit)
	t.Cleanup(func() { conn.CloseNow() })
	hello, _ := protocol.Marshal(protocol.Hello{Type: protocol.TypeHello, ClientVersion: "0.0.0-test",
		Platform: "linux/amd64"}, protocol.TypeHello)
	if err := conn.Write(ctx, websocket.MessageText, hello); err != nil {
		t.Fatal(err)
	}
	if _, data, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	} else if pt, _ := protocol.PeekType(data); pt != protocol.TypeHelloAck {
		t.Fatalf("hello_ack bekleniyordu: %s", pt)
	}

	ag := &consentAgent{}
	go func() {
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			if pt, _ := protocol.PeekType(data); pt != protocol.TypeHTTPRequest {
				continue
			}
			var req protocol.HTTPRequest
			if json.Unmarshal(data, &req) != nil {
				return
			}
			ag.mu.Lock()
			ag.reqs = append(ag.reqs, req.Method)
			ag.mu.Unlock()
			resp, _ := protocol.Marshal(protocol.HTTPResponse{Type: protocol.TypeHTTPResponse,
				ReqID: req.ReqID, Status: 200}, protocol.TypeHTTPResponse)
			_ = conn.Write(ctx, websocket.MessageText, resp)
		}
	}()
	for i := 0; i < 200; i++ {
		if _, ok := hub.Get("cli_a"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s := &Server{Store: st, Hub: hub, Captures: reqlog.NewCaptureStore(10), Logger: quiet}
	return s, ag
}

func TestCaptureEnableRequiresAcknowledgement(t *testing.T) {
	s := &Server{Captures: reqlog.NewCaptureStore(10)}
	call := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.setCaptureSettings(w, consentReq("POST", "/c", body, "ten_x", "u_owner", "owner"))
		return w
	}
	for _, body := range []string{
		`{"enabled":true}`,
		`{"enabled":true,"acknowledged":false,"notice_version":"2027-01"}`,
		`{"enabled":true,"acknowledged":true}`,
		`{"enabled":true,"acknowledged":true,"notice_version":"2026-01"}`,
	} {
		w := call(body)
		var out struct {
			Error map[string]string `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != http.StatusUnprocessableEntity || out.Error["code"] != "acknowledgement_required" ||
			out.Error["notice_version"] != CaptureNoticeVersion {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
		if s.Captures.Enabled("ten_x") {
			t.Fatalf("%s: yakalama acilmamaliydi", body)
		}
	}
	w := call(`{"enabled":true,"acknowledged":true,"notice_version":"2027-01"}`)
	if w.Code != 200 || !s.Captures.Enabled("ten_x") || !strings.Contains(w.Body.String(), `"notice_version":"2027-01"`) {
		t.Fatalf("acilmali: %d %s", w.Code, w.Body.String())
	}
	// Kapatmak onay istemez.
	if w := call(`{"enabled":false}`); w.Code != 200 || s.Captures.Enabled("ten_x") {
		t.Fatalf("kapanmali: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.getCaptureSettings(w, consentReq("GET", "/c", "", "ten_x", "u_owner", "owner"))
	if !strings.Contains(w.Body.String(), `"notice_version":"2027-01"`) {
		t.Fatalf("GET surum donmeli: %s", w.Body.String())
	}
}

func TestReplayConfirmation(t *testing.T) {
	s, ag := newConsentEnv(t)
	put := func(id, method string) {
		s.Captures.Put(&reqlog.Capture{ID: id, TenantID: "ten_a", TunnelID: "tun_a", Method: method,
			Path: "/api/pay", Query: "token=SORGUGIZLI",
			ReqHeaders: map[string][]string{"Authorization": {"Bearer BASLIKGIZLI"}},
			ReqBody:    []byte("GOVDEGIZLI")})
	}
	put("cap_post", "POST")
	put("cap_get", "GET")
	replay := func(id, body string) *httptest.ResponseRecorder {
		r := consentReq("POST", "/r", body, "ten_a", "u_owner", "owner")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		s.replayRequest(w, r)
		return w
	}

	// Onaysiz: kayitli POST ve GET'in POST'a cevrilmesi; tunele HIC istek gitmez.
	for _, c := range [][2]string{
		{"cap_post", ""},
		{"cap_post", `{"confirm":false}`},
		{"cap_get", `{"overrides":{"method":"post"}}`},
	} {
		w := replay(c[0], c[1])
		var out struct {
			Error map[string]string `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != http.StatusConflict || out.Error["code"] != "confirmation_required" || out.Error["method"] != "POST" {
			t.Fatalf("%v: %d %s", c, w.Code, w.Body.String())
		}
	}
	time.Sleep(100 * time.Millisecond)
	if got := ag.seen(); len(got) != 0 {
		t.Fatalf("tunele istek gitmemeliydi: %v", got)
	}

	if w := replay("cap_get", ""); w.Code != 200 {
		t.Fatalf("GET onaysiz gitmeli: %d %s", w.Code, w.Body.String())
	}
	body := `{"confirm":true,"overrides":{"path":"/api/x?k=SORGUGIZLI","headers":{"X-Api-Key":"BASLIKGIZLI"},"body":"GOVDEGIZLI"}}`
	if w := replay("cap_post", body); w.Code != 200 {
		t.Fatalf("onayli POST gitmeli: %d %s", w.Code, w.Body.String())
	}
	if got := ag.seen(); len(got) != 2 || got[0] != "GET" || got[1] != "POST" {
		t.Fatalf("tunele giden: %v", got)
	}
}

func TestCaptureMemberMaskedAndTenantIsolation(t *testing.T) {
	s, ag := newConsentEnv(t)
	s.Captures.Put(&reqlog.Capture{ID: "cap_1", TenantID: "ten_a", TunnelID: "tun_a", Method: "GET", Path: "/a",
		ReqHeaders: map[string][]string{"Authorization": {"Bearer BASLIKGIZLI"}}})
	call := func(h http.HandlerFunc, method, tenant, uid, role string) *httptest.ResponseRecorder {
		r := consentReq(method, "/r", "", tenant, uid, role)
		r.SetPathValue("id", "cap_1")
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	w := call(s.getRequestDetail, "GET", "ten_a", "u_member", "member")
	if w.Code != 200 || strings.Contains(w.Body.String(), "BASLIKGIZLI") || !strings.Contains(w.Body.String(), maskedHeaderValue) {
		t.Fatalf("uye maskeli gormeli: %d %s", w.Code, w.Body.String())
	}
	if w := call(s.getRequestDetail, "GET", "ten_b", "u_other", "owner"); w.Code != http.StatusNotFound {
		t.Fatalf("baska kiraci okuma: %d %s", w.Code, w.Body.String())
	}
	if w := call(s.replayRequest, "POST", "ten_b", "u_other", "owner"); w.Code != http.StatusNotFound {
		t.Fatalf("baska kiraci replay: %d %s", w.Code, w.Body.String())
	}
	if got := ag.seen(); len(got) != 0 {
		t.Fatalf("tunele istek gitmemeliydi: %v", got)
	}
}
