// Package ratelimit, anahtar basina token-bucket hiz sinirlamasi saglar.
//
// Iki yerde kullanilir:
//   - Kimlik dogrulama denemeleri (anahtar: istemci IP'si)
//   - Tunellenen istekler (anahtar: tunel ID'si)
package ratelimit

import (
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// defaultTTL, bir kova bu sure boyunca kullanilmazsa dusurulur.
const defaultTTL = 10 * time.Minute

// Limiter, anahtar basina ayri bir token-bucket tutar.
//
// Kovalar sonsuza kadar birikmez: her benzersiz anahtar bellek tuketir ve
// saldirgan rastgele anahtarlarla (or. sahte IP'lerle) bellegi sisirebilirdi.
// Bu yuzden bir temizlik goroutine'i kullanilmayan kovalari duserur.
type Limiter struct {
	limit rate.Limit
	burst int
	ttl   time.Duration

	mu      sync.Mutex
	buckets map[string]*bucket

	stop chan struct{}
	once sync.Once

	// maxKeys > 0 ise kova sayisi sinirlidir (NewBounded); nextSweep, dolulukta yapilan taramayi seyreltir.
	maxKeys   int
	nextSweep time.Time
}

type bucket struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

// New, saniyede perSecond islem ve burst kapasiteli bir sinirlayici olusturur.
// Donen sinirlayici bir temizlik goroutine'i baslatir; Close ile durdurulur.
func New(perSecond float64, burst int) *Limiter {
	l := &Limiter{
		limit:   rate.Limit(perSecond),
		burst:   burst,
		ttl:     defaultTTL,
		buckets: make(map[string]*bucket),
		stop:    make(chan struct{}),
	}
	go l.janitor()
	return l
}

// NewBounded, bellegi sinirli bir sinirlayici olusturur: kova ttl boyunca kullanilmazsa dusurulur ve en cok
// maxKeys kova tutulur. Tavan doluyken YENI anahtar reddedilir (kapali basarisizlik). Uzun pencereli kotalar
// (or. saatlik) icin ttl pencere kadar olmali; yoksa kova erken silinip kota erken dolar.
func NewBounded(perSecond float64, burst int, ttl time.Duration, maxKeys int) *Limiter {
	l := &Limiter{limit: rate.Limit(perSecond), burst: burst, ttl: ttl, maxKeys: maxKeys,
		buckets: make(map[string]*bucket), stop: make(chan struct{})}
	go l.janitor()
	return l
}

// sweepLocked, suresi dolan kovalari siler (l.mu tutulurken).
func (l *Limiter) sweepLocked(now time.Time) {
	for k, b := range l.buckets {
		if now.Sub(b.lastSeen) > l.ttl {
			delete(l.buckets, k)
		}
	}
}

// Allow, anahtarin kotasi varsa true doner ve bir jeton harcar.
func (l *Limiter) Allow(key string) bool {
	key = NormKey(key)
	l.mu.Lock()
	b, ok := l.buckets[key]
	if !ok {
		if l.maxKeys > 0 && len(l.buckets) >= l.maxKeys {
			if now := time.Now(); now.After(l.nextSweep) {
				l.sweepLocked(now)
				l.nextSweep = now.Add(time.Minute)
			}
			if len(l.buckets) >= l.maxKeys {
				l.mu.Unlock()
				return false
			}
		}
		b = &bucket{lim: rate.NewLimiter(l.limit, l.burst)}
		l.buckets[key] = b
	}
	b.lastSeen = time.Now()
	l.mu.Unlock()

	return b.lim.Allow()
}

// RetryAfter, kotasi biten bir anahtarin ne kadar beklemesi gerektigini
// kabaca soyler. 429 yanitindaki Retry-After basligi icin kullanilir.
func (l *Limiter) RetryAfter() time.Duration {
	if l.limit <= 0 {
		return time.Second
	}
	d := time.Duration(float64(time.Second) / float64(l.limit))
	if d < time.Second {
		return time.Second
	}
	return d
}

// Burst, kova kapasitesi (X-RateLimit-Limit basligi icin).
func (l *Limiter) Burst() int { return l.burst }

// Remaining, anahtarin su an kalan yaklasik jeton sayisi (X-RateLimit-Remaining).
// Anahtar hic gorulmediyse burst (dolu kova) doner. Jeton harcamaz.
func (l *Limiter) Remaining(key string) int {
	key = NormKey(key)
	l.mu.Lock()
	b, ok := l.buckets[key]
	l.mu.Unlock()
	if !ok {
		return l.burst
	}
	n := int(b.lim.Tokens())
	if n < 0 {
		return 0
	}
	return n
}

// Len, izlenen anahtar sayisi (teshis/test icin).
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// Close, temizlik goroutine'ini durdurur. Birden fazla cagri guvenlidir.
func (l *Limiter) Close() {
	l.once.Do(func() { close(l.stop) })
}

func (l *Limiter) janitor() {
	ticker := time.NewTicker(l.ttl / 2)
	defer ticker.Stop()

	for {
		select {
		case <-l.stop:
			return
		case now := <-ticker.C:
			l.mu.Lock()
			l.sweepLocked(now)
			l.mu.Unlock()
		}
	}
}

// NormKey, anahtardaki IPv6 adresini /64 onekine indirger. Tek bir IPv6
// kullanicisi genellikle bir /64'un tamamina sahiptir; ham adresle anahtarlama
// her istekte yeni adres kullanarak tum IP tabanli sinirlari asmaya izin verir.
// Taninan bicimler: "<ip>", "ip:<ip>", "<onek>|<ip>". IPv4 ve IP icermeyen
// anahtarlar (kiraci, tunel kimligi) aynen doner.
func NormKey(key string) string {
	pre, ipPart := "", key
	if i := strings.LastIndexByte(key, '|'); i >= 0 {
		pre, ipPart = key[:i+1], key[i+1:]
	} else if strings.HasPrefix(key, "ip:") {
		pre, ipPart = "ip:", key[3:]
	}
	a, err := netip.ParseAddr(ipPart)
	if err != nil || !a.Is6() || a.Is4In6() {
		return key
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return key
	}
	return pre + p.String()
}
