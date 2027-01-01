package bugreport

import (
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"runtime"
	"strings"
	"unicode/utf8"
)

const (
	// LogLines, tani metnine eklenen en fazla gunluk satiri.
	LogLines = 40
	// maxDiagnostics, sunucu sozlesmesindeki ust sinir (16000).
	maxDiagnostics = 16000
	maxTailBytes   = 64 << 10
)

// Info, tani metnine girecek alanlar. Token, anahtar ve ayar dosyasi icerigi
// BILEREK yoktur.
type Info struct {
	App     string // "cli" | "desktop"
	Version string
	Agent   string // "running as a service", "not running" gibi (bos = yazilmaz)
	Server  string // ayardaki sunucu adresi; yalniz host kismi yazilir
	LogPath string // bilinen gunluk dosyasi (bos/okunamaz = eklenmez)
}

// Diagnostics, kullaniciya gosterilip onayla gonderilecek tani metnini kurar
// (maskelenmis, en fazla 16000 bayt; sigmazsa en eski gunluk satirlari atilir).
func Diagnostics(in Info) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Zorven %s %s\n", in.App, in.Version)
	fmt.Fprintf(&b, "OS: %s/%s, Go %s\n", runtime.GOOS, runtime.GOARCH, runtime.Version())
	if in.Agent != "" {
		fmt.Fprintf(&b, "Agent: %s\n", in.Agent)
	}
	if h := HostOnly(in.Server); h != "" {
		fmt.Fprintf(&b, "Server: %s\n", h)
	}
	head := Redact(b.String())

	lines := tail(in.LogPath, LogLines)
	if len(lines) == 0 {
		return head
	}
	// Maskeleme butun blok uzerinde: cok satirli anahtarlar da yakalansin.
	lines = strings.Split(Redact(strings.Join(lines, "\n")), "\n")
	for len(lines) > 0 {
		out := head + fmt.Sprintf("Last %d log lines:\n", len(lines)) + strings.Join(lines, "\n") + "\n"
		if len(out) <= maxDiagnostics {
			return out
		}
		lines = lines[1:]
	}
	return head
}

// HostOnly, sunucu adresinden yalniz host adini (port, sema, kullanici ve yol
// olmadan) doner.
func HostOnly(server string) string {
	s := strings.TrimSpace(server)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	h := u.Hostname()
	if ip := net.ParseIP(h); ip != nil && ip.To4() == nil {
		return "[" + h + "]"
	}
	return h
}

// tail, dosyanin son n satirini doner; dosya yoksa ya da okunamiyorsa nil.
func tail(path string, n int) []string {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	off := fi.Size() - maxTailBytes
	if off < 0 {
		off = 0
	}
	data, err := io.ReadAll(io.NewSectionReader(f, off, fi.Size()-off))
	if err != nil {
		return nil
	}
	s := string(data)
	if off > 0 { // ilk satir yarim
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
