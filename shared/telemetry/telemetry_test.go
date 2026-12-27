package telemetry

import "testing"

func TestValidate(t *testing.T) {
	ok := Report{V: 1, App: "cli", Version: "0.5.3", OS: "linux", Arch: "amd64", Daily: true, Month: true, Threads: ThreadsBucket(8), Memory: MemoryBucket(15874), Counters: map[string]int{"start": 2}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	crash := Report{V: 1, App: "service", Version: "0.5.3", OS: "windows", Arch: "amd64", Crashes: []CrashReport{{Version: "0.5.2", Kind: "panic", Frames: []string{"github.com/x/client/agent.(*Agent).Run conn.go:120", "runtime.gopanic panic.go:838"}}}}
	if err := crash.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(*Report){
		"bilinmeyen sayac":     func(r *Report) { r.Counters = map[string]int{"hostname": 1} },
		"asiri sayi":           func(r *Report) { r.Counters = map[string]int{"start": MaxCount + 1} },
		"serbest surum":        func(r *Report) { r.Version = "0.5.3-ali" },
		"kova disi bellek":     func(r *Report) { r.Memory = "15874" },
		"gunluk olmadan sayac": func(r *Report) { r.Daily = false; r.Month = false },
		"yol iceren cerceve": func(r *Report) {
			r.Crashes = []CrashReport{{Version: "0.5.3", Kind: "panic", Frames: []string{"main.main /home/ali/x.go:1"}}}
		},
		"ileti iceren cerceve": func(r *Report) {
			r.Crashes = []CrashReport{{Version: "0.5.3", Kind: "panic", Frames: []string{"panic: parola=1234"}}}
		},
		"windows yolu iceren cerceve": func(r *Report) {
			r.Crashes = []CrashReport{{Version: "0.5.3", Kind: "panic", Frames: []string{`main.main C:\Users\ali\x.go:1`}}}
		},
	}
	for name, f := range bad {
		r := ok
		f(&r)
		if r.Validate() == nil {
			t.Errorf("%s kabul edildi", name)
		}
	}
	if (Report{V: 1, App: "cli", Version: "0.5.3", OS: "linux", Arch: "amd64"}).Validate() == nil {
		t.Error("bos rapor kabul edildi")
	}
}

func TestBuckets(t *testing.T) {
	for mb, want := range map[uint64]string{0: "", 2968: "<4", 3915: "4-8", 7900: "8-16", 15874: "16-32", 32000: "32+"} {
		if got := MemoryBucket(mb); got != want {
			t.Errorf("%d MB: %q, beklenen %q", mb, got, want)
		}
	}
}
