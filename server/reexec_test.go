package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeExec(t *testing.T, dir, name, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBinOverridePath(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	for in, want := range map[string]string{"": binOverrideDefault, "  ": binOverrideDefault, "off": "", "OFF": "", "0": "", "false": "", "/x/y": "/x/y"} {
		if got := binOverridePath(env(in)); got != want {
			t.Errorf("binOverridePath(%q) = %q, beklenen %q", in, got, want)
		}
	}
}

func TestShouldExecOverride(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("calistirma izni bitleri yok")
	}
	d := t.TempDir()
	self := writeExec(t, d, "self", "x", 0o755)
	ok := writeExec(t, d, "override", "#!/bin/sh\n", 0o755)
	noexec := writeExec(t, d, "noexec", "#!/bin/sh\n", 0o644)
	empty := writeExec(t, d, "empty", "", 0o755)
	link := filepath.Join(d, "link")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, self, override string
		want                 bool
	}{
		{"dosya var, calisan baska", self, ok, true},
		{"dosya yok", self, filepath.Join(d, "yok"), false},
		{"ozellik kapali", self, "", false},
		{"calistirilamaz", self, noexec, false},
		{"bos dosya", self, empty, false},
		{"dizin", self, d, false},
		{"zaten o ikili calisiyor", ok, ok, false},
		{"sembolik bagla ayni dosya", self, link, false},
		{"calisan ikili bilinmiyor", "", ok, false},
	} {
		if got := shouldExecOverride(c.self, c.override); got != c.want {
			t.Errorf("%s: %v, beklenen %v", c.name, got, c.want)
		}
	}
}

// Baslangic: gecersiz kilma dosyasi varsa exec edilir; exec basarisizsa surec imajdaki ikiliyle devam eder.
func TestStartupOverride(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	d := t.TempDir()
	ov := writeExec(t, d, "zorven-server", "#!/bin/sh\n", 0o755)
	var calls [][]string
	old := execFn
	defer func() { execFn = old }()
	var gotEnv []string
	execFn = func(path string, args, env []string) error {
		calls = append(calls, append([]string{path}, args...))
		gotEnv = env
		return errors.New("exec format error")
	}
	t.Setenv(binOverrideEnv, ov)
	startupOverride() // exec "basarisiz": donmeli (panik/cikis yok)
	if len(calls) != 1 || calls[0][0] != ov || calls[0][1] != ov {
		t.Fatalf("gecersiz kilma ikilisi exec edilmeliydi: %v", calls)
	}
	self, _ := os.Executable()
	if !strings.Contains(strings.Join(gotEnv, "\n"), binImageEnv+"="+self) {
		t.Fatalf("imajdaki ikilinin yolu ortama yazilmali (geri alma icin): %s=%s", binImageEnv, self)
	}
	if got, want := calls[0][2:], os.Args[1:]; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("argumanlar aynen aktarilmali: %v != %v", got, want)
	}
	calls = nil
	t.Setenv(binOverrideEnv, "off")
	startupOverride()
	t.Setenv(binOverrideEnv, filepath.Join(d, "yok"))
	startupOverride()
	if len(calls) != 0 {
		t.Fatalf("kapaliyken ya da dosya yokken exec olmamali: %v", calls)
	}
}

func TestProbeBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	d := t.TempDir()
	good := writeExec(t, d, "good", "#!/bin/sh\necho 'zorven-server version test+1'\n", 0o755)
	bad := writeExec(t, d, "bad", "#!/bin/sh\nexit 3\n", 0o755)
	junk := writeExec(t, d, "junk", "bu bir ikili degil", 0o755)
	if v, err := probeBinary(context.Background(), good); err != nil || v != "zorven-server version test+1" {
		t.Fatalf("saglam ikili: %q %v", v, err)
	}
	for _, p := range []string{bad, junk, filepath.Join(d, "yok")} {
		if _, err := probeBinary(context.Background(), p); err == nil {
			t.Errorf("%s reddedilmeliydi", filepath.Base(p))
		}
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// SIGUSR2: saglam ikili varsa kapanis baslar ve cikista exec istenir; bozuk ikili reddedilir, sunucu calisir.
func TestWatchReexec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	d := t.TempDir()
	ov := filepath.Join(d, "zorven-server")
	t.Setenv(binOverrideEnv, ov)
	reexecTarget.Store(nil)
	defer reexecTarget.Store(nil)
	var out syncBuf
	log := slog.New(slog.NewTextHandler(&out, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan struct{})
	var once sync.Once
	watchReexec(ctx, func() { once.Do(func() { close(stopped) }) }, log)
	self, _ := os.FindProcess(os.Getpid())
	usr2 := reexecSignalForTest()

	// 1) Bozuk ikili: reddedilir, stop cagrilmaz.
	writeExec(t, d, "zorven-server", "#!/bin/sh\nexit 2\n", 0o755)
	_ = self.Signal(usr2)
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), "REDDEDILDI") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(out.String(), "REDDEDILDI") {
		t.Fatalf("bozuk ikili reddedilmeliydi: %s", out.String())
	}
	select {
	case <-stopped:
		t.Fatal("bozuk ikiliyle kapanis baslamamali")
	default:
	}
	if reexecTarget.Load() != nil {
		t.Fatal("bozuk ikili hedef olarak atanmamali")
	}

	// 2) Saglam ikili: kapanis baslar, hedef atanir.
	writeExec(t, d, "zorven-server", "#!/bin/sh\necho 'zorven-server version yeni+1'\n", 0o755)
	_ = self.Signal(usr2)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatalf("saglam ikiliyle kapanis baslamaliydi: %s", out.String())
	}
	if tg := reexecTarget.Load(); tg == nil || *tg != ov {
		t.Fatalf("hedef gecersiz kilma ikilisi olmali: %v", tg)
	}
	if !strings.Contains(out.String(), "yeni+1") {
		t.Fatalf("yeni surum gunluge yazilmali: %s", out.String())
	}

	// 3) Cikista exec edilir.
	var called []string
	old := execFn
	defer func() { execFn = old }()
	execFn = func(path string, args, _ []string) error { called = append([]string{path}, args...); return nil }
	reexecIfRequested()
	if len(called) < 2 || called[0] != ov || called[1] != ov {
		t.Fatalf("cikista yeni ikili exec edilmeliydi: %v", called)
	}
}

func TestReexecNotRequestedIsNoop(t *testing.T) {
	reexecTarget.Store(nil)
	old := execFn
	defer func() { execFn = old }()
	execFn = func(string, []string, []string) error { t.Fatal("istek yokken exec olmamali"); return nil }
	reexecIfRequested()
}

func TestShutdownHardLimit(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	for in, want := range map[string]time.Duration{"": shutdownLimitDef, "abc": shutdownLimitDef, "0s": shutdownLimitDef, "-3s": shutdownLimitDef, "40s": 40 * time.Second, "off": 0, "OFF": 0} {
		if got := shutdownHardLimit(env(in)); got != want {
			t.Errorf("shutdownHardLimit(%q) = %s, beklenen %s", in, got, want)
		}
	}
}

// Kapanis bekcisi: sinyalden sonra sure dolunca yiginlar yazilir ve surec sonlandirilir; sinyal yoksa ya da bekci
// kapaliyken hicbir sey olmaz.
func TestWatchShutdownDeadline(t *testing.T) {
	reexecTarget.Store(nil)
	oldExit := exitFn
	defer func() { exitFn = oldExit }()
	exited := make(chan int, 1)
	exitFn = func(code int) { exited <- code }
	var out syncBuf
	log := slog.New(slog.NewTextHandler(&out, nil))

	// Sinyal yok: tetiklenmez.
	// (Baglam hic iptal edilmez: test bitince iptal etmek bekciyi gercek os.Exit ile tetiklerdi.)
	watchShutdownDeadline(context.Background(), 30*time.Millisecond, log)
	// Kapali: sinyal gelse de tetiklenmez.
	off, cancelOff := context.WithCancel(context.Background())
	watchShutdownDeadline(off, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	cancelOff()
	select {
	case <-exited:
		t.Fatal("sinyal yokken / bekci kapaliyken cikis olmamali")
	case <-time.After(150 * time.Millisecond):
	}

	sig, cancel := context.WithCancel(context.Background())
	watchShutdownDeadline(sig, 60*time.Millisecond, log)
	start := time.Now()
	cancel()
	select {
	case code := <-exited:
		if code != 1 {
			t.Fatalf("cikis kodu 1 olmali: %d", code)
		}
		if d := time.Since(start); d < 50*time.Millisecond {
			t.Fatalf("bekci sure dolmadan tetiklendi: %s", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("bekci tetiklenmedi")
	}
	if !strings.Contains(out.String(), "kapanis suresinde bitmedi") {
		t.Fatalf("gunluk satiri beklenir: %s", out.String())
	}
}

// SIGUSR2 hedefi: gecersiz kilma dosyasi > imajdaki ikili (dosya kaldirildiysa: geri alma) > calisan ikili.
func TestReexecCandidate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	d := t.TempDir()
	ov := writeExec(t, d, "override", "#!/bin/sh\n", 0o755)
	img := writeExec(t, d, "image", "#!/bin/sh\n", 0o755)
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got := reexecCandidate(env(map[string]string{binOverrideEnv: ov, binImageEnv: img})); got != ov {
		t.Errorf("gecersiz kilma dosyasi varken hedef o olmali: %s", got)
	}
	if got := reexecCandidate(env(map[string]string{binOverrideEnv: filepath.Join(d, "yok"), binImageEnv: img})); got != img {
		t.Errorf("dosya kaldirildiysa hedef imajdaki ikili olmali: %s", got)
	}
	if got := reexecCandidate(env(map[string]string{binOverrideEnv: filepath.Join(d, "yok")})); got != activeBinary() {
		t.Errorf("ikisi de yoksa hedef calisan ikili olmali: %s", got)
	}
}
