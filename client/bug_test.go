package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tkodcumpeg4/zorven/client/bugreport"
)

func bugServer(t *testing.T, status int) (bugreport.Target, *[]bugreport.Report) {
	t.Helper()
	var got []bugreport.Report
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rep bugreport.Report
		_ = json.NewDecoder(r.Body).Decode(&rep)
		got = append(got, rep)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"id":"bug_00112233445566aa"}`)
	}))
	t.Cleanup(srv.Close)
	return bugreport.Target{Server: strings.TrimPrefix(srv.URL, "http://"), Insecure: true}, &got
}

func fakeDiag() string { return "TANI-METNI" }

func TestBugNonInteractive(t *testing.T) {
	target, got := bugServer(t, 201)
	run := func(o bugOpts, tty bool) (string, error) {
		var out bytes.Buffer
		err := runBug(context.Background(), o, target, strings.NewReader(""), &out, tty, fakeDiag)
		return out.String(), err
	}
	// Eksik alan: --yes terminalde de, boru girdisinde de hata; hicbir sey gonderilmez.
	for _, c := range []struct {
		o   bugOpts
		tty bool
	}{{bugOpts{yes: true, title: "Baslik"}, true}, {bugOpts{description: "Yeterince uzun aciklama"}, false}} {
		if _, err := run(c.o, c.tty); err == nil || !strings.Contains(err.Error(), "--title") {
			t.Errorf("%+v: %v", c.o, err)
		}
	}
	if len(*got) != 0 {
		t.Fatal("gonderilmemeliydi")
	}
	ok := bugOpts{yes: true, title: "Baslik", description: "Yeterince uzun aciklama"}
	out, err := run(ok, true)
	if err != nil || !strings.Contains(out, "bug_00112233445566aa") {
		t.Fatal(out, err)
	}
	if r := (*got)[0]; r.Source != "cli" || r.Page != "zorven bug" || r.Diagnostics != "" {
		t.Errorf("%+v", r)
	}
	ok.diagnostics = true
	if _, err := run(ok, false); err != nil || (*got)[1].Diagnostics != "TANI-METNI" {
		t.Fatal(err, *got)
	}
}

func TestBugInteractive(t *testing.T) {
	target, got := bugServer(t, 201)
	var out bytes.Buffer
	in := "ab\nBir baslik\nilk satir aciklama\nikinci satir\n\nben@ornek.com\ny\n"
	if err := runBug(context.Background(), bugOpts{}, target, strings.NewReader(in), &out, true, fakeDiag); err != nil {
		t.Fatal(err, out.String())
	}
	r := (*got)[0]
	if r.Title != "Bir baslik" || r.Description != "ilk satir aciklama\nikinci satir" || r.Email != "ben@ornek.com" || r.Diagnostics != "TANI-METNI" {
		t.Errorf("%+v", r)
	}
	if !strings.Contains(out.String(), "TANI-METNI") {
		t.Error("tani metni gosterilmedi")
	}
	// Onay vermeyince eklenmez (varsayilan hayir).
	in = "Bir baslik\nuzun bir aciklama metni\n\n\n\n"
	if err := runBug(context.Background(), bugOpts{}, target, strings.NewReader(in), io.Discard, true, fakeDiag); err != nil {
		t.Fatal(err)
	}
	if r := (*got)[1]; r.Diagnostics != "" || r.Email != "" {
		t.Errorf("%+v", r)
	}
	// Girdi erken biterse gonderilmez.
	if err := runBug(context.Background(), bugOpts{}, target, strings.NewReader(""), io.Discard, true, fakeDiag); err == nil || len(*got) != 2 {
		t.Error(err)
	}
}

func TestBugServerFailureReturnsError(t *testing.T) {
	target, _ := bugServer(t, 429)
	o := bugOpts{yes: true, title: "Baslik", description: "Yeterince uzun aciklama"}
	if err := runBug(context.Background(), o, target, strings.NewReader(""), io.Discard, false, fakeDiag); err == nil {
		t.Fatal("429 hata donmeli")
	}
}

func TestBugCommandRegistered(t *testing.T) {
	c, _, err := buildRoot().Find([]string{"report-bug"})
	if err != nil || c.Name() != "bug" {
		t.Fatal(c, err)
	}
}
