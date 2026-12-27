package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkodcumpeg4/zorven/client/config"
	"github.com/tkodcumpeg4/zorven/client/i18n"
	"github.com/tkodcumpeg4/zorven/client/internal/tui"
	"github.com/tkodcumpeg4/zorven/client/usage"
	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

func privacyEnv(t *testing.T, tty, admin bool, input string) (user, system string) {
	t.Helper()
	isolateHome(t)
	t.Setenv("ProgramData", t.TempDir())
	t.Setenv("SUDO_USER", "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("ZORVEN_TELEMETRY", "")
	oldT, oldP, oldIn := askIsTTY, privilegedFn, askIn
	t.Cleanup(func() { askIsTTY, privilegedFn, askIn = oldT, oldP, oldIn })
	askIsTTY = func() bool { return tty }
	privilegedFn = func() bool { return admin }
	askIn = strings.NewReader(input)
	user, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return user, config.SystemPath()
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestAskAnswers(t *testing.T) {
	for _, c := range []struct {
		name, in string
		share    bool
		level    telemetry.Level
	}{
		{"bos = hayir", "\n\n", false, telemetry.Off},
		{"evet hepsi", "e\n1\n", true, telemetry.All},
		{"yes crash", "y\n2\n", true, telemetry.Crash},
		{"taninmayan", "belki\nbelki\n", false, telemetry.Off},
	} {
		t.Run(c.name, func(t *testing.T) {
			user, system := privacyEnv(t, true, false, c.in)
			var out bytes.Buffer
			if err := runAsk(&out, false); err != nil {
				t.Fatal(err)
			}
			share, level := usage.ReadChoice(user)
			if share == nil || *share != c.share || level != c.level {
				t.Fatalf("%v %q\n%s", share, level, out.String())
			}
			if exists(system) {
				t.Fatal("yetkisiz sistem dosyasi yazdi")
			}
		})
	}
}

func TestAskNoTTYAndEOFWriteNothing(t *testing.T) {
	for _, tty := range []bool{false, true} {
		user, system := privacyEnv(t, tty, true, "")
		var out bytes.Buffer
		if err := runAsk(&out, false); err != nil {
			t.Fatal(err)
		}
		if exists(user) || exists(system) {
			t.Fatal("dosya yazildi")
		}
		if !tty && out.Len() != 0 {
			t.Fatalf("sessiz degil: %q", out.String())
		}
	}
	// Yarim yanit: ikinci soruda girdi biterse hicbir sey yazilmaz.
	user, _ := privacyEnv(t, true, false, "y\n")
	_ = runAsk(&bytes.Buffer{}, false)
	if exists(user) {
		t.Fatal("yarim yanit yazildi")
	}
}

func TestAskPrivilegedWritesSystemAndServiceInherits(t *testing.T) {
	user, system := privacyEnv(t, true, true, "y\n1\n")
	if err := runAsk(&bytes.Buffer{}, false); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{user, system} {
		if s, l := usage.ReadChoice(p); s == nil || !*s || l != telemetry.All {
			t.Fatalf("%s: %v %q", p, s, l)
		}
	}
	// Ikinci calistirma sormaz (girdi bitmis olsa da secim korunur).
	var out bytes.Buffer
	_ = runAsk(&out, false)
	if !strings.Contains(out.String(), "ask --again") {
		t.Fatal(out.String())
	}
	// Servis kurulumu: sistemde yoksa kullanicidan devralir, varsa dokunmaz.
	_ = os.Remove(system)
	if err := saveServiceOpts(installOpts{}); err != nil {
		t.Fatal(err)
	}
	if s, l := usage.ReadChoice(system); s == nil || !*s || l != telemetry.All {
		t.Fatalf("devralinmadi: %v %q", s, l)
	}
	no, off := false, telemetry.Off
	_ = usage.WriteChoice(system, &no, &off)
	_ = saveServiceOpts(installOpts{terminal: true})
	if s, l := usage.ReadChoice(system); s == nil || *s || l != telemetry.Off {
		t.Fatalf("ezildi: %v %q", s, l)
	}
}

func TestTelemetryCommand(t *testing.T) {
	user, _ := privacyEnv(t, false, false, "")
	prevLang := i18n.Lang()
	i18n.Set(i18n.TR)
	t.Cleanup(func() { i18n.Set(prevLang) })
	var out bytes.Buffer
	old := outW
	outW = &out
	t.Cleanup(func() { outW = old })
	run := func(args ...string) string {
		out.Reset()
		c := buildRoot()
		c.SetArgs(args)
		if err := c.Execute(); err != nil {
			t.Fatal(args, err)
		}
		return out.String()
	}
	if s := run("telemetry", "show"); !strings.Contains(s, `"v": 1`) || !strings.Contains(s, `"app": "cli"`) {
		t.Fatal(s)
	}
	t.Log(out.String())
	run("telemetry", "on")
	if _, l := usage.ReadChoice(user); l != telemetry.All {
		t.Fatal(l)
	}
	state := filepath.Join(filepath.Dir(user), "telemetry.json")
	_ = os.WriteFile(state, []byte(`{}`), 0o600)
	run("telemetry", "off")
	if exists(state) {
		t.Fatal("durum dosyasi kaldi")
	}
	if s := run("telemetry"); !strings.Contains(s, "seçilmedi") {
		t.Fatal(s)
	}
	run("config", "set", "share_device_specs", "false")
	if s, _ := usage.ReadChoice(user); s == nil || *s {
		t.Fatal(s)
	}
	run("config", "unset", "share_device_specs")
	if s, _ := usage.ReadChoice(user); s != nil {
		t.Fatal(*s)
	}
	c := buildRoot()
	c.SetArgs([]string{"config", "set", "telemetry", "hepsi"})
	c.SetOut(&bytes.Buffer{})
	c.SetErr(&bytes.Buffer{})
	if c.Execute() == nil {
		t.Fatal("gecersiz duzey kabul edildi")
	}
}

func TestPrivacyNoticeOnce(t *testing.T) {
	user, _ := privacyEnv(t, true, false, "")
	rec := usage.NewAt(usage.AppCLI, "0.5.3", user)
	var out bytes.Buffer
	privacyNotice(&out, rec, nil, telemetry.Unset)
	first := out.String()
	privacyNotice(&out, rec, nil, telemetry.Unset)
	if first == "" || out.String() != first || strings.Count(first, "\n") != 1 {
		t.Fatalf("%q", out.String())
	}
}

func TestSettingsPrivacyRows(t *testing.T) {
	user, _ := privacyEnv(t, true, false, "")
	m := newSettingsModel("0.5.3")
	m.probe = func() string { return i18n.T("set.notrunning") }
	m.running = m.probe()
	if m.cfg.ShareDeviceSpecs != nil || m.cfg.Telemetry != "" {
		t.Fatal("on secim var")
	}
	m.cursor = siTelemetry
	m.handle(tui.Key{Kind: tui.KeyEnter})
	if _, l := usage.ReadChoice(user); l != telemetry.Off {
		t.Fatal(l)
	}
	m.handle(tui.Key{Kind: tui.KeyRight})
	if _, l := usage.ReadChoice(user); l != telemetry.Crash {
		t.Fatal(l)
	}
	m.cursor = siSpecs
	m.handle(tui.Key{Kind: tui.KeyEnter})
	if s, _ := usage.ReadChoice(user); s == nil || !*s {
		t.Fatal(s)
	}
}

// Servisin ayari ayridir: yetkisiz "off" basarili gibi bitmemeli, yetkili "off" ikisini de degistirmeli.
func TestTelemetryOffCoversService(t *testing.T) {
	all := telemetry.All
	run := func(admin bool) (user, system telemetry.Level, err error) {
		u, s := privacyEnv(t, false, admin, "")
		for _, p := range []string{u, s} {
			if e := usage.WriteChoice(p, nil, &all); e != nil {
				t.Skip("sistem ayari bu ortamda yazilamiyor:", e)
			}
		}
		old := systemConfigExists
		systemConfigExists = func() bool { return true }
		defer func() { systemConfigExists = old }()
		cmd := newTelemetryCmd()
		cmd.SetArgs([]string{"off"})
		cmd.SilenceErrors = true
		err = cmd.Execute()
		_, user = usage.ReadChoice(u)
		_, system = usage.ReadChoice(s)
		return
	}
	if u, s, err := run(false); err == nil || u != telemetry.Off || s != telemetry.All {
		t.Fatalf("yetkisiz: kullanici=%q servis=%q err=%v (servis icin uyari beklenir)", u, s, err)
	}
	if u, s, err := run(true); err != nil || u != telemetry.Off || s != telemetry.Off {
		t.Fatalf("yetkili: kullanici=%q servis=%q err=%v", u, s, err)
	}
}
