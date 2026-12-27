package usage

// Cokme izi: debug.SetCrashOutput ile crash.log'a yazilir, sonraki acilista ayristirilir. Rapora yalniz
// fonksiyon adi ve dosya ADI:satir girer; panik iletisi, argumanlar ve dizinler ATILIR.

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

const (
	versionMark  = "zv-version "
	maxCrashFile = 1 << 20
)

var (
	goroutineRe = regexp.MustCompile(`^goroutine \d+( [^\[\]]*)? \[[^\]]*\]:$`)
	fileLineRe  = regexp.MustCompile(`^\t(.+):(\d+)(?: \+0x[0-9a-f]+)?(?: fp=.*)?$`)
)

// funcName, "pkg.(*T).m(0xc000, {0x1})" satirindan "pkg.(*T).m" cikarir.
func funcName(line string) string {
	if rest, ok := strings.CutPrefix(line, "created by "); ok {
		name, _, _ := strings.Cut(rest, " in goroutine ")
		return name
	}
	if !strings.HasSuffix(line, ")") {
		return ""
	}
	depth := 0
	for i := len(line) - 1; i >= 0; i-- {
		switch line[i] {
		case ')':
			depth++
		case '(':
			if depth--; depth == 0 {
				return line[:i]
			}
		}
	}
	return ""
}

// ParseCrash, Go cokme ciktisindan arindirilmis izleri cikarir (en cok MaxCrashes, sondakiler).
// Panik iletisinin devam satirlari Go tarafindan sekme ile girintilenir; yalniz sutun 0'daki
// "panic:" / "fatal error:" ve goroutine basliklari taninir.
func ParseCrash(data []byte, version string) []telemetry.CrashReport {
	var out []telemetry.CrashReport
	var cur *telemetry.CrashReport
	inStack, fn := false, ""
	done := func() {
		if cur != nil && len(cur.Frames) > 0 {
			out = append(out, *cur)
		}
		cur, inStack, fn = nil, false, ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, versionMark):
			done()
			version = strings.TrimSpace(strings.TrimPrefix(line, versionMark))
		case strings.HasPrefix(line, "panic: "), strings.HasPrefix(line, "fatal error: "):
			if cur != nil && len(cur.Frames) == 0 {
				continue // ayni cokmenin ikinci baslik satiri
			}
			done()
			kind := "panic"
			if strings.HasPrefix(line, "fatal") {
				kind = "fatal"
			}
			cur = &telemetry.CrashReport{Version: version, Kind: kind}
		case cur == nil:
		case goroutineRe.MatchString(line):
			if len(cur.Frames) > 0 {
				done() // yalniz cokmeyi tetikleyen ilk goroutine
				continue
			}
			inStack = true
		case !inStack:
		case line == "":
			if len(cur.Frames) > 0 {
				done()
			}
			inStack = false
		case line[0] == '\t':
			if m := fileLineRe.FindStringSubmatch(line); m != nil && fn != "" {
				file := m[1][strings.LastIndexAny(m[1], `/\`)+1:]
				f := fn + " " + file + ":" + m[2]
				if telemetry.ValidFrame(f) && len(cur.Frames) < telemetry.MaxFrames {
					cur.Frames = append(cur.Frames, f)
				}
			}
			fn = ""
		default:
			fn = funcName(line)
		}
	}
	done()
	valid := out[:0]
	for _, c := range out {
		probe := telemetry.Report{V: telemetry.FormatVersion, App: AppCLI, Version: "0.0.0", OS: "linux", Arch: "amd64", Crashes: []telemetry.CrashReport{c}}
		if probe.Validate() == nil {
			valid = append(valid, c)
		}
	}
	if n := len(valid) - telemetry.MaxCrashes; n > 0 {
		valid = valid[n:]
	}
	return valid
}

// CaptureCrash, onceki cokme ciktisini isler ve bu surecin cokme ciktisini dir/name'e yonlendirir.
//
// appendTo dolu (servis): onceki icerik mevcut gunluge (agent.log) eklenir, cikti her zaman yakalanir
// (eski davranis: cokme izi gunlukte). Bossa (CLI, masaustu) icerik <name>.prev olarak yerelde kalir ve
// yalniz izin verildiyse yakalanir. Yakalama kurulamadiysa false.
func (r *Recorder) CaptureCrash(dir, name, appendTo string) bool {
	if dir == "" {
		return false
	}
	path := filepath.Join(dir, name)
	level := r.Level()
	if data := readCrashFile(path); len(data) > 0 {
		if collects(level) {
			if found := ParseCrash(data, r.version); len(found) > 0 {
				_ = r.update(func(s *state) {
					s.Crashes = append(s.Crashes, found...)
					if n := len(s.Crashes) - telemetry.MaxCrashes; n > 0 {
						s.Crashes = s.Crashes[n:]
					}
				})
			}
		}
		if appendTo != "" {
			if f, err := os.OpenFile(appendTo, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600); err == nil {
				_, _ = f.Write(data)
				_ = f.Close()
			}
		} else {
			_ = os.Remove(path + ".prev")
			_ = os.Rename(path, path+".prev")
		}
	}
	if !collects(level) {
		r.Purge()
		if appendTo == "" {
			_ = os.Remove(path)
			return false
		}
	}
	if os.MkdirAll(dir, 0o700) != nil {
		return false
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return false
	}
	defer f.Close() // SetCrashOutput tanimlayiciyi kopyalar
	_, _ = io.WriteString(f, versionMark+r.version+"\n")
	return debug.SetCrashOutput(f, debug.CrashOptions{}) == nil
}

// Dir, kayitcinin durum dizini.
func (r *Recorder) Dir() string { return r.dir }

// readCrashFile, dosyayi sinirli okur; yalniz surum basligi varsa bos sayar.
func readCrashFile(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCrashFile))
	if err != nil {
		return nil
	}
	rest := string(b)
	if strings.HasPrefix(rest, versionMark) {
		_, rest, _ = strings.Cut(rest, "\n")
	}
	if strings.TrimSpace(rest) == "" {
		return nil
	}
	return b
}
