package bugreport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func serve(t *testing.T, status int, body string, got *Report) Target {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/bug-reports" {
			t.Errorf("istek: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("kimlik gonderilmemeli")
		}
		if got != nil {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, got)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return Target{Server: strings.TrimPrefix(srv.URL, "http://"), Insecure: true}
}

func valid() Report {
	return Report{Title: "Baslik", Description: "Yeterince uzun aciklama", Source: "cli", Version: "1.2.3", Page: "zorven bug"}
}

func TestSendSuccess(t *testing.T) {
	var got Report
	target := serve(t, 201, `{"id":"bug_0123456789abcdef"}`, &got)
	r := valid()
	r.Diagnostics = "token=zrv_live_abcdef123456"
	id, err := Send(context.Background(), target, r)
	if err != nil || id != "bug_0123456789abcdef" {
		t.Fatalf("%q %v", id, err)
	}
	if got.Source != "cli" || got.Platform != Platform() || got.Version != "1.2.3" {
		t.Errorf("govde: %+v", got)
	}
	if strings.Contains(got.Diagnostics, "abcdef123456") {
		t.Errorf("token maskelenmedi: %q", got.Diagnostics)
	}
}

func TestSendFieldError(t *testing.T) {
	target := serve(t, 422, `{"error":{"code":"validation","message":"gecersiz\u001b[31m","field":"email"}}`, nil)
	_, err := Send(context.Background(), target, valid())
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "email" || !strings.Contains(err.Error(), "gecersiz") || strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("%#v", err)
	}
	// "field" yoksa iletiden cikarilir.
	target = serve(t, 422, `{"error":{"code":"validation","message":"title: too short"}}`, nil)
	if _, err = Send(context.Background(), target, valid()); !errors.As(err, &fe) || fe.Field != "title" {
		t.Fatalf("%#v", err)
	}
}

func TestSendRateLimitedAndOtherFailures(t *testing.T) {
	if _, err := Send(context.Background(), serve(t, 429, `{}`, nil), valid()); !errors.Is(err, ErrRateLimited) {
		t.Fatal(err)
	}
	if _, err := Send(context.Background(), serve(t, 500, `x`, nil), valid()); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatal(err)
	}
	if _, err := Send(context.Background(), serve(t, 201, `<html>`, nil), valid()); err == nil {
		t.Fatal("bozuk yanit kabul edildi")
	}
	if _, err := Send(context.Background(), Target{Server: "127.0.0.1:1", Insecure: true}, valid()); err == nil {
		t.Fatal("ag hatasi beklenirdi")
	}
}

func TestSendValidatesLocally(t *testing.T) {
	for field, mod := range map[string]func(*Report){
		"title":       func(r *Report) { r.Title = "ab" },
		"description": func(r *Report) { r.Description = "kisa" },
		"email":       func(r *Report) { r.Email = "yanlis" },
	} {
		r := valid()
		mod(&r)
		var fe *FieldError
		if _, err := Send(context.Background(), Target{Server: "127.0.0.1:1"}, r); !errors.As(err, &fe) || fe.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
}

func TestBaseURLAndHost(t *testing.T) {
	for _, c := range []struct {
		in       string
		insecure bool
		want     string
	}{
		{"", false, "https://zorven.app"},
		{"zorven.app:443", false, "https://zorven.app"},
		{"wss://my.host:8443/", false, "https://my.host:8443"},
		{"localhost:80", true, "http://localhost"},
		{"[::1]:443", false, "https://[::1]"},
	} {
		if got := BaseURL(c.in, c.insecure); got != c.want {
			t.Errorf("BaseURL(%q) = %q, beklenen %q", c.in, got, c.want)
		}
	}
	if got := HostOnly("https://user:pw@my.host:8443/x?token=1"); got != "my.host" {
		t.Error(got)
	}
}

func TestRedact(t *testing.T) {
	secrets := []string{
		"zrv_live_abc123DEF456", "rpsh_live_qwerty", "zrv_api_live_9f8e7d6c",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2ln",
		"hunter2secretvalue", "Zm9vYmFyZm9vYmFyZm9vYmFyZm9vYmFyZm9vYmFyZm8=",
		"0123456789abcdef0123456789abcdef", "s3cr3tpw",
	}
	in := "a " + secrets[0] + " b " + secrets[1] + " c " + secrets[2] + "\n" +
		"jwt " + secrets[3] + "\n" +
		`{"password":"` + secrets[4] + `"}` + "\n" +
		"key " + secrets[5] + "\n" +
		"id " + secrets[6] + "\n" +
		"url postgres://admin:" + secrets[7] + "@db:5432/x\n" +
		"Authorization: Bearer abcdefgh12345678\n" +
		"-----BEGIN PRIVATE KEY-----\nMIIBVsecretline\n-----END PRIVATE KEY-----"
	got := Redact(in)
	for _, s := range append(secrets, "abcdefgh12345678", "MIIBVsecretline") {
		if strings.Contains(got, s) {
			t.Errorf("maskelenmedi %q:\n%s", s, got)
		}
	}
	if Redact(got) != got {
		t.Errorf("tekrarlanabilir degil:\n%s", Redact(got))
	}
	plain := "level=INFO msg=\"tunel acildi\" host=my-long-service-name-for-testing-1.zorven.app status=200 id=3f2b8c1e-1111-2222-3333-444455556666"
	if Redact(plain) != plain {
		t.Errorf("gereksiz maskeleme: %s", Redact(plain))
	}
}

func TestDiagnostics(t *testing.T) {
	p := filepath.Join(t.TempDir(), "agent.log")
	var b strings.Builder
	for i := 0; i < 100; i++ {
		b.WriteString("eski satir\n")
	}
	b.WriteString("son satir token=zrv_live_topsecret123\n")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	d := Diagnostics(Info{App: "cli", Version: "9.9", Agent: "not running", Server: "zorven.app:443", LogPath: p})
	for _, want := range []string{"Zorven cli 9.9", "Server: zorven.app\n", "Agent: not running", "Last 40 log lines", "son satir"} {
		if !strings.Contains(d, want) {
			t.Errorf("eksik %q:\n%s", want, d)
		}
	}
	if strings.Contains(d, "topsecret") {
		t.Error("token sizdi")
	}
	// Buyuk gunluk sinira sigar; yoksa gunluk bolumu yazilmaz.
	_ = os.WriteFile(p, []byte(strings.Repeat(strings.Repeat("x ", 500)+"\n", 60)), 0o600)
	if d := Diagnostics(Info{App: "cli", LogPath: p}); len(d) > maxDiagnostics || !strings.Contains(d, "log lines") {
		t.Errorf("sinir: %d", len(d))
	}
	if d := Diagnostics(Info{App: "cli", LogPath: p + ".yok"}); strings.Contains(d, "log lines") {
		t.Error(d)
	}
}
