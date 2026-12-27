package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	clientcfg "github.com/tkodcumpeg4/zorven/client/config"
	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

func privacyHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("ProgramData", t.TempDir())
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("ZORVEN_TELEMETRY", "")
	p, err := configPath()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConsentNeedsBothAnswers(t *testing.T) {
	for _, bad := range [][2]string{{"", ""}, {"true", ""}, {"", "all"}, {"yes", "all"}, {"true", "hepsi"}} {
		c := &ConsentApp{}
		if c.accept(bad[0], bad[1]) || c.res.OK {
			t.Errorf("%v kabul edildi", bad)
		}
	}
	c := &ConsentApp{}
	if !c.accept("false", "crash") || c.res.Share || c.res.Level != telemetry.Crash {
		t.Fatalf("%+v", c.res)
	}
}

func TestSetPrivacyKeepsOtherFieldsAndPrompt(t *testing.T) {
	p := privacyHome(t)
	fresh := &App{}
	if got := fresh.PrivacyPrompt(); got != "first" {
		t.Fatal(got)
	}
	cfg := defaultConfig()
	cfg.Theme, cfg.Token = "dark", "zrv_live_x"
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	old := &App{hadToken: true}
	if got := old.PrivacyPrompt(); got != "banner" {
		t.Fatal(got)
	}
	if got := old.PrivacyPrompt(); got != "" {
		t.Fatal("hatirlatma bir kez: " + got)
	}
	if info := old.GetPrivacy(); info.Specs != "" || info.Level != "" {
		t.Fatalf("on secim: %+v", info)
	}
	if r := old.SetPrivacy("false", "all"); r.Error != "" {
		t.Fatal(r.Error)
	}
	// Masaustunun kendi kaydi secimleri silmemeli.
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	for _, want := range []string{`"share_device_specs": false`, `"telemetry": "all"`, `"theme": "dark"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s yok:\n%s", want, b)
		}
	}
	if fresh.PrivacyPrompt() != "" {
		t.Fatal("secilmisken soruldu")
	}
	if pv := old.GetTelemetryPreview(); !pv.Sending || !strings.Contains(pv.JSON, `"app": "desktop"`) {
		t.Fatalf("%+v", pv)
	}
	if r := old.SetPrivacy("", "belki"); r.Error == "" {
		t.Fatal("gecersiz kabul")
	}
}

func TestInstalledSetPrivacyGoesToService(t *testing.T) {
	privacyHome(t)
	oldMode, oldApply := installedMode, applySvcPerms
	t.Cleanup(func() { installedMode, applySvcPerms = oldMode, oldApply })
	installedMode = func() bool { return true }
	var patch map[string]bool
	applySvcPerms = func(m map[string]bool) error { patch = m; return validatePermPatch(m) }
	if r := (&App{}).SetPrivacy("true", "crash"); r.Error != "" {
		t.Fatal(r.Error)
	}
	var cfg clientcfg.Config
	changed, deploy := applyPermPatch(&cfg, patch)
	if !changed || deploy || cfg.ShareDeviceSpecs == nil || !*cfg.ShareDeviceSpecs || cfg.Telemetry != "crash" {
		t.Fatalf("%v %v %+v", changed, deploy, cfg)
	}
}

func TestInstallWritesPrivacyBeforeServiceStart(t *testing.T) {
	f := newFake()
	yes := true
	err := (&installer{sys: f, paths: testPaths()}).Install(setupParams{Self: "x.exe", CLISrc: "c", Version: "1", ShareSpecs: &yes, Telemetry: "off"})
	if err != nil {
		t.Fatal(err)
	}
	i, j := slices.Index(f.calls, "privacy true off"), slices.Index(f.calls, "cli service start")
	if i < 0 || j < 0 || i > j {
		t.Fatal(f.calls)
	}
	f = newFake()
	_ = (&installer{sys: f, paths: testPaths()}).Install(setupParams{Self: "x.exe", CLISrc: "c", Version: "1"})
	if slices.ContainsFunc(f.calls, func(s string) bool { return strings.HasPrefix(s, "privacy") }) {
		t.Fatal("yanitsiz kurulumda yazildi")
	}
}
