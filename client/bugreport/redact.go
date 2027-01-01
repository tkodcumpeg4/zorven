package bugreport

import (
	"os"
	"regexp"
	"strings"
)

const masked = "[redacted]"

var redactRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	// PEM ozel anahtar bloklari (kesik blok dahil).
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|\z)`), masked},
	// Zorven token'lari ve yaygin saglayici onekleri.
	{regexp.MustCompile(`(?i)\b(zrv|rpsh|zorven|zv)_(live|api|test|agent|dev|node|partner|deploy)_[A-Za-z0-9_\-]+`), masked},
	{regexp.MustCompile(`\b(ghp|gho|ghs|ghu|github_pat|glpat|sk_live|sk_test|xoxb|xoxp)[_\-][A-Za-z0-9_\-]{8,}`), masked},
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), masked},
	// JWT.
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]*`), masked},
	// URL icindeki kullanici:parola.
	{regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.\-]*://)[^/\s"'@]+@`), "${1}" + masked + "@"},
	// Authorization / Cookie basliklari: satirin kalani.
	{regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|set-cookie|cookie)(["']?\s*[:=]\s*)[^\r\n]+`), "${1}${2}" + masked},
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/\-]{8,}=*`), "${1} " + masked},
	// ad=deger / "ad":"deger" (token, parola, anahtar, sir).
	{regexp.MustCompile(`(?i)((?:token|passw(?:or)?d|passwd|secret|api[_\-]?key|private[_\-]?key|preshared[_\-]?key|auth[_\-]?key|user[_\-]?code|device[_\-]?code)["']?\s*[:=]\s*)(\[redacted\]|"[^"\r\n]*"|'[^'\r\n]*'|[^\s"'&,;}]+)`), "${1}" + masked},
	// WireGuard ve benzeri 32 baytlik base64 anahtarlar.
	{regexp.MustCompile(`(^|[^A-Za-z0-9+/])[A-Za-z0-9+/]{43}=`), "${1}" + masked},
}

// longSecretRe, onceki kurallara takilmayan uzun rastgele dizileri yakalar.
var longSecretRe = regexp.MustCompile(`[A-Za-z0-9_+\-]{32,}={0,2}`)

// Redact, metindeki token, parola ve anahtara benzeyen her seyi maskeler; ayrica
// ev dizinini "~" yapar (kullanici adi tasinmasin). Bilerek fazla maskeler.
func Redact(s string) string {
	for _, r := range redactRules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	s = longSecretRe.ReplaceAllStringFunc(s, func(m string) string {
		if strings.ContainsAny(m, "0123456789") && strings.IndexFunc(m, isLetter) >= 0 && looksRandom(m) {
			return masked
		}
		return m
	})
	if home, err := os.UserHomeDir(); err == nil && len(home) > 3 {
		s = strings.ReplaceAll(s, home, "~")
	}
	return s
}

func isLetter(r rune) bool { return (r|0x20) >= 'a' && (r|0x20) <= 'z' }

// looksRandom: tire/alt cizgiyle ayrilmis kisa sozcuklerden olusan uzun adlar
// (dosya, hizmet adi) sir sayilmaz; en az bir parcasi 20 karakterden uzunsa ya da
// UUID bicimindeyse sayilir.
func looksRandom(m string) bool {
	if uuidRe.MatchString(m) {
		return false
	}
	for _, p := range strings.FieldsFunc(m, func(r rune) bool { return r == '-' || r == '_' }) {
		if len(p) >= 20 {
			return true
		}
	}
	return false
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
