package tunnel

import "testing"

func TestDeviceNameFromHostname(t *testing.T) {
	for in, want := range map[string]string{
		"DESKTOP-FU6TVDF":             "desktop-fu6tvdf",
		"dev-ubuntu":                  "dev-ubuntu",
		"web01.ornek.com":             "web01",
		"  Ali'nin MacBook Pro  ":     "ali-nin-macbook-pro",
		"a--b":                        "a-b", // cift tire kiraci ayracidir, olusmamali
		"---":                         "",
		"":                            "",
		"localhost":                   "",
		"çalışma_istasyonu":           "al-ma-istasyonu",
		"x" + string(make([]byte, 0)): "x",
		"sunucu-0123456789-0123456789-0123456789-0123456789": "sunucu-0123456789-0123456789-0123456789",
	} {
		got := deviceNameFromHostname(in)
		if got != want {
			t.Errorf("%q -> %q, beklenen %q", in, got, want)
		}
		if len(got) > 40 || (got != "" && (got[0] == '-' || got[len(got)-1] == '-')) {
			t.Errorf("%q -> %q: uzunluk ya da kenar tiresi", in, got)
		}
	}
}
