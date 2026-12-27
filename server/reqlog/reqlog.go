// Package reqlog, tunellerden gecen son istekleri BELLEKTE tutar.
//
// Kalici degildir (api_contract.md karar 2): sunucu yeniden baslarsa gecmis
// sifirlanir. Amac canli hata ayiklama; kalici analitik R4'te Prometheus ile.
package reqlog

import (
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ReasonTerms, Filter.Reason degerini ayirir: virgulle ayrilmis oge listesi; her
// oge tam eslesme ya da sonu '*' ise on-ek eslesmesidir ("waf:*,geo:*").
func ReasonTerms(filter string) (exact, prefixes []string) {
	for _, t := range strings.Split(filter, ",") {
		t = strings.TrimSpace(t)
		switch {
		case t == "":
		case strings.HasSuffix(t, "*"):
			if p := strings.TrimSuffix(t, "*"); p != "" {
				prefixes = append(prefixes, p)
			}
		default:
			exact = append(exact, t)
		}
	}
	return
}

// MatchReason, reject_reason degerinin filtreye uyup uymadigi.
func MatchReason(filter, reason string) bool {
	exact, prefixes := ReasonTerms(filter)
	for _, e := range exact {
		if e == reason {
			return true
		}
	}
	for _, p := range prefixes {
		if strings.HasPrefix(reason, p) {
			return true
		}
	}
	return false
}

// DefaultCapacity, kontratla ayni: 1000 kayit, ~200 bayt/kayit -> ~200 KB tavan.
const DefaultCapacity = 1000

// Entry, tek bir tunellenmis istegin ozeti. Alan adlari api_contract.md §1
// "RequestLog" ile birebir ayni (JSON etiketleri Nuxt tarafina gider).
type Entry struct {
	ID         string    `json:"id"`
	TunnelID   string    `json:"tunnel_id"`
	TenantID   string    `json:"tenant_id,omitempty"`
	Hostname   string    `json:"hostname,omitempty"`
	ClientIP   string    `json:"client_ip,omitempty"`
	TS         time.Time `json:"ts"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	Status     int       `json:"status"`
	DurationMS int64     `json:"duration_ms"`
	BytesIn    int64     `json:"bytes_in"`
	BytesOut   int64     `json:"bytes_out"`
	// RejectReason, istek tunele proxy'lenmeden ingress tarafindan reddedildiyse
	// (ip_forbidden, auth_required, policy_deny, rate_limited, client_offline ...)
	// nedenidir; bos = normal proxy'lenen istek. Reddedilenlerin upstream gecikmesi
	// yoktur: P95/ortalama sure hesaplarina katilmaz.
	RejectReason string `json:"reject_reason,omitempty"`
	// Worker, istegi (kismen ya da tamamen) bir ek katman (worker) karsiladiysa
	// worker'in adi; bos = istek tunele proxy'lendi ya da reddedildi. Worker yaniti
	// normal bir yanittir (RejectReason bos), bu yuzden gecikme istatistiklerine katilir.
	Worker string `json:"worker,omitempty"`
	// ViaContent, istek kiraci adinin icerik alanindaki karsiligindan (ZORVEN_TUNNEL_DOMAIN) geldi mi.
	// Yalniz ic olcum (platform alanindaki adlari emekliye ayirma karari); API/disa aktarimda gorunmez.
	ViaContent bool `json:"-"`
	// ClientID, istegi karsilayan istemci (birincil ya da replika); reddedilen istekte tunelin birincil
	// istemcisi; istemciye gitmeyen yanitta bos. Yalniz platform trafik dokumu icin; API/disa aktarimda gorunmez.
	ClientID string `json:"-"`
}

// MetricBucket, bir zaman dilimindeki (bucket) toplu istek metrikleri (FAZ 6.3).
// Panel per-tunel metrik grafiklerini bununla cizer.
type MetricBucket struct {
	Bucket     time.Time `json:"bucket"`      // dilim baslangici (UTC)
	Count      int64     `json:"count"`       // toplam istek
	ErrorCount int64     `json:"error_count"` // status >= 500
	AvgMs      float64   `json:"avg_ms"`      // ortalama sure
	MaxMs      int64     `json:"max_ms"`      // en yuksek sure
	BytesIn    int64     `json:"bytes_in"`
	BytesOut   int64     `json:"bytes_out"`
}

// Filter, kalici log sorgusu icin gelismis filtre olcutleri. Bos alanlar
// (sifir deger) o boyutta filtre uygulanmadigi anlamina gelir.
type Filter struct {
	TenantID  string    // zorunlu kapsam (bos = tum kiracilar, yalnizca platform admin)
	TunnelID  string    // belirli tunel
	ProjectID string    // yalniz bu projenin tunelleri (TenantID ile birlikte kullanilir; bos = proje suzmesi yok)
	Hostname  string    // belirli hostname
	Method    string    // GET/POST/...
	StatusMin int       // dahil (or. 400)
	StatusMax int       // dahil (or. 499)
	Query     string    // path icinde arama (ILIKE)
	Since     time.Time // bu andan sonra
	Until     time.Time // bu ana kadar
	MinDurMS  int64     // en az sure
	MaxDurMS  int64     // en fazla sure (0 = sinirsiz)
	ClientIP  string    // istemci IP'si: tam adres ya da onek ("84.38." gibi)
	Rejected  bool      // true: yalnizca ingress'in reddettigi istekler
	Reason    string    // belirli reject_reason (Rejected'i da ima eder)
	Limit     int       // sayfa boyutu
	Offset    int       // sayfalama
}

// Ring, sabit kapasiteli halka tampon.
//
// Sabit kapasite bilincli: sinirsiz bir gunluk, yogun trafikte sunucu
// bellegini tuketirdi — yani gunlugun kendisi bir DoS vektoru olurdu.
type Ring struct {
	mu   sync.RWMutex
	buf  []Entry
	next int  // bir sonraki yazma konumu
	full bool // tampon en az bir kez tamamen doldu mu

}

func New(capacity int) *Ring {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	return &Ring{buf: make([]Entry, capacity)}
}

// sanitizeEntry, metin alanlarindaki kontrol karakterlerini (CR, LF, NUL...) yuzde
// kodlamasina cevirir (A5 #13). Neden: yol ham saklaniyordu; %0d%0a iceren bir istek
// request_logs satirini ikiye boluyor, panel/CSV gibi satir tabanli tuketicilerde
// sahte kayit uretebiliyordu. Kacis (silme degil) ham degeri geri okunabilir tutar.
func sanitizeEntry(e Entry) Entry {
	e.Path = escapeControl(e.Path)
	e.Method = escapeControl(e.Method)
	e.Hostname = escapeControl(e.Hostname)
	return e
}

func escapeControl(s string) string {
	i := 0
	for ; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f {
			break
		}
	}
	if i == len(s) {
		return s // sicak yol: kontrol karakteri yok, tahsis yok
	}
	const hex = "0123456789ABCDEF"
	b := make([]byte, 0, len(s)+8)
	b = append(b, s[:i]...)
	for ; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			b = append(b, '%', hex[c>>4], hex[c&0xf])
			continue
		}
		b = append(b, c)
	}
	return string(b)
}

// Add, kaydi ekler ve uretilen ID'yi doner. En eski kayit sessizce dusurulur.
func (r *Ring) Add(e Entry) Entry {
	e = sanitizeEntry(e)
	if e.ID == "" {
		e.ID = NewID()
	}
	if e.TS.IsZero() {
		e.TS = time.Now().UTC()
	}

	r.mu.Lock()
	r.buf[r.next] = e
	r.next = (r.next + 1) % len(r.buf)
	if r.next == 0 {
		r.full = true
	}
	r.mu.Unlock()
	return e
}

// List, en YENIDEN eskiye dogru en fazla limit kayit doner.
// tunnelID bos degilse yalnizca o tunelin kayitlari sizilir.
func (r *Ring) List(limit int, tunnelID string) []Entry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	n := len(r.buf)
	count := r.next
	if r.full {
		count = n
	}
	if limit <= 0 || limit > count {
		limit = count
	}

	out := make([]Entry, 0, limit)
	// En son yazilandan geriye dogru yuru.
	for i := 0; i < count && len(out) < limit; i++ {
		idx := (r.next - 1 - i + n) % n
		e := r.buf[idx]
		if tunnelID != "" && e.TunnelID != tunnelID {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Len, tamponda tutulan kayit sayisi.
func (r *Ring) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.full {
		return len(r.buf)
	}
	return r.next
}

// NewID, surecler arasi benzersiz bir istek kimligi uretir. Eskiden surec ici
// sirali sayac kullaniliyordu (req_00000001...); sunucu her yeniden basladiginda
// sayac sifirlandigi icin yeni kayitlar Postgres'teki eski kimliklerle cakisip
// (ON CONFLICT DO NOTHING) sessizce kayboluyordu.
func NewID() string {
	var b [8]byte
	if _, err := crand.Read(b[:]); err != nil {
		return fmt.Sprintf("req_t%x", time.Now().UnixNano())
	}
	return "req_" + hex.EncodeToString(b[:])
}
