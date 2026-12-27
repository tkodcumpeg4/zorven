package usage

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

type hit struct {
	method, path string
	header       http.Header
	body         []byte
}

type sink struct {
	mu     sync.Mutex
	hits   []hit
	status int
}

func (s *sink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.hits = append(s.hits, hit{r.Method, r.URL.Path, r.Header.Clone(), b})
	st := s.status
	s.mu.Unlock()
	if st == 0 {
		st = 204
	}
	w.WriteHeader(st)
}

func (s *sink) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.hits) }

func setup(t *testing.T, level, version string) *Recorder {
	t.Helper()
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("ZORVEN_TELEMETRY", "")
	t.Setenv(testURLEnv, "")
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	writeLevel(t, p, level)
	return NewAt(AppCLI, version, p)
}

func writeLevel(t *testing.T, path, level string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(`{"token":"zrv_live_gizli","telemetry":"`+level+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func stateExists(r *Recorder) bool {
	_, err := os.Stat(filepath.Join(r.dir, stateName))
	return err == nil
}

func decode(t *testing.T, b []byte) telemetry.Report {
	t.Helper()
	var rep telemetry.Report
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(&rep); err != nil {
		t.Fatal(err)
	}
	if err := rep.Validate(); err != nil {
		t.Fatalf("gecersiz: %s", b)
	}
	return rep
}

// Uctan uca: yayin surumu, TLS sunucu + CA; basliklar ve govde denetlenir.
func TestSendEndToEndHeadersAndBody(t *testing.T) {
	s := &sink{}
	srv := httptest.NewTLSServer(s)
	defer srv.Close()
	r := setup(t, "all", "0.5.3")
	ca := filepath.Join(r.dir, "ca.pem")
	_ = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	tgt := Target{Server: strings.TrimPrefix(srv.URL, "https://"), CACertPath: ca}

	r.Inc("start")
	r.Inc("connect_ok")
	r.Inc("listede_yok")
	r.Flush()
	if err := r.Send(context.Background(), tgt); err != nil {
		t.Fatal(err)
	}
	if s.count() != 1 {
		t.Fatalf("istek sayisi %d", s.count())
	}
	h := s.hits[0]
	if h.method != "POST" || h.path != telemetry.Path {
		t.Fatalf("%s %s", h.method, h.path)
	}
	for k := range h.header {
		switch k {
		case "User-Agent", "Content-Type", "Content-Length", "Connection":
		default:
			t.Errorf("fazladan baslik: %s=%v", k, h.header[k])
		}
	}
	if h.header.Get("User-Agent") != "zorven" {
		t.Fatalf("UA %q", h.header.Get("User-Agent"))
	}
	if strings.Contains(string(h.body), "zrv_live") {
		t.Fatal("jeton govdede")
	}
	rep := decode(t, h.body)
	if !rep.Daily || !rep.New || !rep.Month || rep.App != "cli" || rep.Version != "0.5.3" || rep.Counters["start"] != 1 || rep.Counters["connect_ok"] != 1 || len(rep.Counters) != 2 {
		t.Fatalf("rapor %s", h.body)
	}
	fi, err := os.Stat(filepath.Join(r.dir, stateName))
	if err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("durum dosyasi: %v %v", err, fi)
	}
	// Ayni gun ikinci rapor yok.
	r.Inc("start")
	if err := r.Send(context.Background(), tgt); err != nil || s.count() != 1 {
		t.Fatalf("ikinci: %v %d", err, s.count())
	}
	// Ertesi gun: yeni/ay bayraklari kalkar, yalniz yeni sayaclar.
	r.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	if err := r.Send(context.Background(), tgt); err != nil || s.count() != 2 {
		t.Fatalf("ertesi gun: %v %d", err, s.count())
	}
	rep = decode(t, s.hits[1].body)
	if rep.New || rep.Counters["start"] != 1 || rep.Counters["connect_ok"] != 0 {
		t.Fatalf("rapor 2 %+v", rep)
	}
}

func TestNoRequestWhenNotAllowed(t *testing.T) {
	s := &sink{}
	srv := httptest.NewServer(s)
	defer srv.Close()
	cases := map[string]func(*testing.T) (*Recorder, Target){
		"off": func(t *testing.T) (*Recorder, Target) {
			r := setup(t, "off", "0.5.3")
			t.Setenv(testURLEnv, srv.URL)
			return r, Target{}
		},
		"unset": func(t *testing.T) (*Recorder, Target) {
			r := setup(t, "", "0.5.3")
			t.Setenv(testURLEnv, srv.URL)
			return r, Target{}
		},
		"dnt": func(t *testing.T) (*Recorder, Target) {
			r := setup(t, "all", "0.5.3")
			t.Setenv(testURLEnv, srv.URL)
			t.Setenv("DO_NOT_TRACK", "1")
			return r, Target{}
		},
		"env off": func(t *testing.T) (*Recorder, Target) {
			r := setup(t, "all", "0.5.3")
			t.Setenv(testURLEnv, srv.URL)
			t.Setenv("ZORVEN_TELEMETRY", "off")
			return r, Target{}
		},
		"dev": func(t *testing.T) (*Recorder, Target) {
			return setup(t, "all", "dev"), Target{Server: strings.TrimPrefix(srv.URL, "http://")}
		},
		"insecure": func(t *testing.T) (*Recorder, Target) {
			return setup(t, "all", "0.5.3"), Target{Server: strings.TrimPrefix(srv.URL, "http://"), Insecure: true}
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			r, tgt := mk(t)
			_ = os.WriteFile(filepath.Join(r.dir, stateName), []byte(`{"counters":{"start":3}}`), 0o600)
			r.Inc("start")
			r.Flush()
			if err := r.Send(context.Background(), tgt); err != nil {
				t.Fatal(err)
			}
			if s.count() != 0 {
				t.Fatalf("istek gonderildi: %s", s.hits[0].body)
			}
			if name != "dev" && name != "insecure" && stateExists(r) {
				t.Fatal("durum dosyasi silinmedi")
			}
		})
	}
}

func TestFailureWaitsForNextDay(t *testing.T) {
	s := &sink{status: 500}
	srv := httptest.NewServer(s)
	defer srv.Close()
	r := setup(t, "all", "0.5.3")
	t.Setenv(testURLEnv, srv.URL)
	r.Inc("start")
	r.Flush()
	if r.Send(context.Background(), Target{}) == nil {
		t.Fatal("hata beklenirdi")
	}
	_ = r.Send(context.Background(), Target{})
	if s.count() != 1 || r.read().Counters["start"] != 1 {
		t.Fatalf("%d %v", s.count(), r.read().Counters)
	}
}

func TestConcurrentIncrements(t *testing.T) {
	r := setup(t, "all", "0.5.3")
	var wg sync.WaitGroup
	for range 8 {
		other := NewAt(AppDesktop, "0.5.3", r.configPath) // ayri surec gibi
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				other.lastFlush = time.Time{}
				other.Inc("start")
			}
		}()
	}
	wg.Wait()
	if n := r.read().Counters["start"]; n != 80 {
		t.Fatalf("sayac %d", n)
	}
}

func TestCrashLevelSendsOnlyCrashes(t *testing.T) {
	s := &sink{}
	srv := httptest.NewServer(s)
	defer srv.Close()
	r := setup(t, "crash", "0.5.3")
	t.Setenv(testURLEnv, srv.URL)
	r.Inc("start")
	if err := r.Send(context.Background(), Target{}); err != nil || s.count() != 0 {
		t.Fatal(err, s.count())
	}
	c := telemetry.CrashReport{Version: "0.5.2", Kind: "panic", Frames: []string{"main.f main.go:1"}}
	_ = r.update(func(st *state) { st.Crashes = []telemetry.CrashReport{c, c, c} })
	if err := r.Send(context.Background(), Target{}); err != nil || s.count() != 1 {
		t.Fatal(err, s.count())
	}
	rep := decode(t, s.hits[0].body)
	if rep.Daily || rep.Threads != "" || len(rep.Counters) != 0 || len(rep.Crashes) != 3 {
		t.Fatalf("%s", s.hits[0].body)
	}
	// Gunde en cok 3 cokme.
	_ = r.update(func(st *state) { st.Crashes = []telemetry.CrashReport{c} })
	if err := r.Send(context.Background(), Target{}); err != nil || s.count() != 1 {
		t.Fatal(err, s.count())
	}
}

const secret = "parola=Sup3rGizli! C:\\Users\\ayse\\Belgeler\\sifre.txt /home/ayse/.ssh/id_rsa"

// TestCrashHelper, alt surecte gercek bir panik uretir (CaptureCrash ile).
func TestCrashHelper(t *testing.T) {
	cfg := os.Getenv("ZV_CRASH_HELPER")
	if cfg == "" {
		t.Skip("yardimci")
	}
	r := NewAt(AppCLI, "0.5.3", cfg)
	if !r.CaptureCrash(r.Dir(), "crash.log", "") {
		os.Exit(3)
	}
	done := make(chan struct{})
	go func() {
		crashWith(secret + "\npanic: ikinci satir /home/ayse\ngoroutine 1 [running]:\nsizdir./home/ayse()\n\t/home/ayse/x.go:1")
		close(done)
	}()
	<-done
}

//go:noinline
func crashWith(msg string) { panic("baglanti hatasi: " + msg) }

func TestRealPanicIsSanitized(t *testing.T) {
	r := setup(t, "all", "0.5.3")
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashHelper$")
	cmd.Env = append(os.Environ(), "ZV_CRASH_HELPER="+r.configPath, "GOTRACEBACK=single")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("panik beklenirdi: %s", out)
	}
	raw, err := os.ReadFile(filepath.Join(r.dir, "crash.log"))
	if err != nil || !strings.Contains(string(raw), "Sup3rGizli") || !strings.Contains(string(raw), "crashWith") {
		t.Fatalf("ham cikti: %v %s", err, raw)
	}
	// Sonraki acilis.
	r.CaptureCrash(r.Dir(), "crash.log", "")
	defer func() { _ = os.Remove(filepath.Join(r.dir, "crash.log")) }()
	s := &sink{}
	srv := httptest.NewServer(s)
	defer srv.Close()
	t.Setenv(testURLEnv, srv.URL)
	if err := r.Send(context.Background(), Target{}); err != nil || s.count() != 1 {
		t.Fatal(err, s.count())
	}
	body := string(s.hits[0].body)
	for _, bad := range []string{"Sup3rGizli", "parola", "ayse", "Users", "/home", `C:\\`, "id_rsa", "baglanti hatasi", "sizdir", "tkod/"} {
		if strings.Contains(body, bad) {
			t.Errorf("rapora sizdi %q: %s", bad, body)
		}
	}
	rep := decode(t, s.hits[0].body)
	if len(rep.Crashes) != 1 || rep.Crashes[0].Kind != "panic" || !strings.Contains(strings.Join(rep.Crashes[0].Frames, "\n"), "usage.crashWith usage_test.go:") {
		t.Fatalf("iz: %s", body)
	}
	t.Logf("rapor: %s", body)
}

func TestParseCrashFixtures(t *testing.T) {
	win := "zv-version 0.5.2\nfatal error: concurrent map writes /home/x\n\ngoroutine 7 gp=0xc000 m=3 mp=0xc001 [running]:\nmain.(*T).run(0xc000012000, {0x1, 0x2})\n\tC:/Users/Ayse Yilmaz/src/app/main.go:42 +0x1d fp=0xc sp=0xd pc=0xe\ncreated by main.start in goroutine 1\n\tC:\\Users\\Ayse Yilmaz\\src\\app\\main.go:10 +0x2\n\ngoroutine 8 [select]:\nmain.other()\n\t/home/x/o.go:1\nexit status 2\n"
	got := ParseCrash([]byte(win), "9.9.9")
	want := []string{"main.(*T).run main.go:42", "main.start main.go:10"}
	if len(got) != 1 || got[0].Kind != "fatal" || got[0].Version != "0.5.2" || strings.Join(got[0].Frames, ";") != strings.Join(want, ";") {
		t.Fatalf("%+v", got)
	}
	if len(ParseCrash([]byte("rastgele gunluk\n"), "0.5.3")) != 0 {
		t.Fatal("iz uydurdu")
	}
}

func TestServiceCaptureKeepsLog(t *testing.T) {
	r := setup(t, "off", "0.5.3")
	logs := t.TempDir()
	agentLog := filepath.Join(logs, "agent.log")
	_ = os.WriteFile(agentLog, []byte("eski\n"), 0o600)
	_ = os.WriteFile(filepath.Join(logs, "crash.log"), []byte("zv-version 0.5.2\npanic: x\n\ngoroutine 1 [running]:\nmain.f()\n\t/a/b.go:1\n"), 0o600)
	if !r.CaptureCrash(logs, "crash.log", agentLog) {
		t.Fatal("yakalama")
	}
	b, _ := os.ReadFile(agentLog)
	if !strings.Contains(string(b), "eski") || !strings.Contains(string(b), "main.f()") {
		t.Fatalf("agent.log: %s", b)
	}
	if stateExists(r) {
		t.Fatal("off iken durum dosyasi")
	}
}

func TestPreview(t *testing.T) {
	r := setup(t, "", "0.5.3")
	out, sending := r.Preview()
	if sending || !strings.Contains(out, `"daily": true`) || stateExists(r) {
		t.Fatal(sending, out)
	}
}
