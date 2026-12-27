package api

// Kurulum betiklerinin izin adimi: ikili kurulduktan sonra, servisten ONCE `zorven telemetry ask`. install.sh
// sahte curl/id ve sahte zorven ile bastan sona calistirilir (terminalli: script(1); terminalsiz: setsid).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstallScriptsAskOrder(t *testing.T) {
	mux := (&Server{}).Routes()
	for path, marks := range map[string][3]string{
		"/install.sh":  {`ok "$INSTALL_PATH yazildi."`, "\nask_permissions\n", `service install --server`},
		"/install.ps1": {`yazildi." -ForegroundColor`, "& $exePath telemetry ask", `@("service", "install"`},
	} {
		req := httptest.NewRequest("GET", path, nil)
		req.Host = "zorven.example"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		body := rec.Body.String()
		a, b, c := strings.Index(body, marks[0]), strings.Index(body, marks[1]), strings.Index(body, marks[2])
		if a < 0 || b < a || c < b {
			t.Errorf("%s: sira yanlis (kurulum=%d izin=%d servis=%d)", path, a, b, c)
		}
		if !strings.Contains(body, "DO_NOT_TRACK") || !strings.Contains(body, "ZORVEN_TELEMETRY") {
			t.Errorf("%s: DO_NOT_TRACK / ZORVEN_TELEMETRY gozetilmeli", path)
		}
	}
}

func TestInstallShPermissionPrompt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("yalniz Linux")
	}
	for _, tool := range []string{"sh", "script", "setsid"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " yok")
		}
	}
	if out, err := exec.Command("sh", "-n", "templates/install.sh").CombinedOutput(); err != nil {
		t.Fatalf("sh -n: %v\n%s", err, out)
	}

	run := func(t *testing.T, tty, oldClient, askFails bool, env ...string) (calls, out string) {
		t.Helper()
		dir := t.TempDir()
		write := func(name, body string) string {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			return p
		}
		log := filepath.Join(dir, "calls.log")
		fake := "#!/bin/sh\n"
		if oldClient {
			fake += fmt.Sprintf("[ \"$1\" != telemetry ] || { echo \"eski $2\" >>%q; echo 'bilinmeyen komut' >&2; exit 1; }\n", log)
		}
		fake += fmt.Sprintf(`case "$1 $2" in
"telemetry ask") t=notty; [ -t 0 ] && [ -t 1 ] && t=tty; echo "ask $t" >>%[1]q; echo IZIN-SORUSU; exit %[2]d ;;
*) echo "$1 $2" >>%[1]q ;;
esac
`, log, map[bool]int{true: 3}[askFails])
		bin := write("zorven.bin", fake)
		sum := sha256.Sum256([]byte(fake))
		arch := map[string]string{"amd64": "amd64", "arm64": "arm64", "arm": "arm"}[runtime.GOARCH]
		manifest := write("manifest.json", fmt.Sprintf("{\n\"version\": \"9.9.9\",\n\"files\": {\n\"linux/%s\": {\"name\": \"zorven-linux-%s\", \"sha256\": \"%s\"}\n}\n}\n",
			arch, arch, hex.EncodeToString(sum[:])))
		write("stub/curl", fmt.Sprintf(`#!/bin/sh
while [ "$#" -gt 0 ]; do case "$1" in -o) dest="$2"; shift ;; https://*) url="$1" ;; esac; shift; done
case "$url" in */manifest.json) cp %q "$dest" ;; *) cp %q "$dest" ;; esac
`, manifest, bin))
		write("stub/id", "#!/bin/sh\necho 0\n")

		tpl, err := os.ReadFile("templates/install.sh")
		if err != nil {
			t.Fatal(err)
		}
		// Gercek sistem dizinlerine dokunulmaz.
		src := strings.ReplaceAll(string(tpl), "/usr/local/bin", filepath.Join(dir, "root"))
		src = strings.ReplaceAll(src, "/etc/zorven", filepath.Join(dir, "etc"))
		src = strings.ReplaceAll(src, "__INJECTED_TOKEN__", "zrv_live_test")
		src = strings.ReplaceAll(src, "__INJECTED_SERVER__", "zorven.example")
		script := write("install.sh", src)

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pipe := "cat " + script + " | sh" // curl | sh: betik stdin'den okunur
		cmd := exec.CommandContext(ctx, "setsid", "-w", "sh", "-c", pipe)
		if tty {
			cmd = exec.CommandContext(ctx, "script", "-qec", pipe, "/dev/null")
		}
		cmd.Env = append([]string{"PATH=" + filepath.Join(dir, "stub") + ":" + os.Getenv("PATH"), "TMPDIR=" + dir}, env...)
		cmd.WaitDelay = 5 * time.Second
		got, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("kurulum basarisiz: %v\n%s", err, got)
		}
		b, _ := os.ReadFile(log)
		return strings.TrimSpace(string(b)), string(got)
	}

	const service = "service install\nservice start"
	cases := []struct {
		name                     string
		tty, oldClient, askFails bool
		env                      []string
		want                     string
	}{
		{name: "terminalli", tty: true, want: "telemetry status\nask tty\n" + service},
		{name: "terminalli ask hata", tty: true, askFails: true, want: "telemetry status\nask tty\n" + service},
		{name: "terminalli eski istemci", tty: true, oldClient: true, want: "eski status\n" + service},
		{name: "terminalli telemetri kapali", tty: true, env: []string{"ZORVEN_TELEMETRY=off"}, want: service},
		{name: "terminalli do not track", tty: true, env: []string{"DO_NOT_TRACK=1"}, want: service},
		{name: "terminalsiz", want: service},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			calls, out := run(t, c.tty, c.oldClient, c.askFails, c.env...)
			if calls != c.want {
				t.Errorf("cagrilar:\n%s\nbeklenen:\n%s\ncikti:\n%s", calls, c.want, out)
			}
			if strings.Contains(out, "bilinmeyen komut") {
				t.Errorf("eski istemci hatasi kullaniciya gorunmemeli:\n%s", out)
			}
		})
	}
}
