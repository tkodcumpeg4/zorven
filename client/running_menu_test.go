package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAskRunningClientChoices(t *testing.T) {
	for in, want := range map[string]runningChoice{
		"\n":        choiceSettings, // yalniz Enter: varsayilan ayarlar
		"1\n":       choiceSettings,
		"2\n":       choiceStatus,
		"3\n":       choiceNew,
		"4\n":       choiceCancel,
		"q\n":       choiceCancel,
		"x\n3\n":    choiceNew,    // gecersiz, sonra gecerli
		"x\ny\nz\n": choiceCancel, // uc gecersiz: vazgec
		"":          choiceCancel, // girdi kapali: yeni ajan ASLA kendiliginden baslamaz
		"3":         choiceNew,    // satir sonu olmadan EOF
	} {
		var out bytes.Buffer
		if got := askRunningClient(strings.NewReader(in), &out, "servis", true, ""); got != want {
			t.Errorf("girdi %q: %d, beklenen %d", in, got, want)
		}
		if !strings.Contains(out.String(), "1)") || !strings.Contains(out.String(), "4)") {
			t.Errorf("menu yazilmadi: %q", out.String())
		}
	}
}

func TestAskRunningClientShowsDeniedAndTarget(t *testing.T) {
	var a, b bytes.Buffer
	askRunningClient(strings.NewReader("4\n"), &a, "servis", true, "")
	askRunningClient(strings.NewReader("4\n"), &b, "servis", false, "8080")
	if b.Len() <= a.Len() || !strings.Contains(b.String(), "8080") {
		t.Errorf("erisim yok ve hedef notlari eklenmeli:\n%s", b.String())
	}
}

func TestAllowSecondClient(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "1": true, "true": true} {
		t.Setenv("ZORVEN_ALLOW_SECOND_CLIENT", v)
		if got := allowSecondClient(); got != want {
			t.Errorf("ZORVEN_ALLOW_SECOND_CLIENT=%q: %v, beklenen %v", v, got, want)
		}
	}
}
