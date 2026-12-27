// Package usage, YALNIZ IZINLE toplanan kimliksiz kullanim sayaclarini ve cokme izlerini yerel dosyada
// tutar ve gunde en cok bir rapor olarak gonderir (bicim: shared/telemetry). Duzey bos ya da off iken
// sayac tutulmaz ve durum dosyasi silinir. Raporda kurulum, cihaz ya da hesap kimligi yoktur.
package usage

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tkodcumpeg4/zorven/client/config"
	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

const (
	AppCLI     = "cli"
	AppDesktop = "desktop"
	AppService = "service"

	stateName   = "telemetry.json"
	lockName    = "telemetry.lock"
	flushEvery  = 5 * time.Second
	lockWait    = 2 * time.Second
	lockStale   = 10 * time.Second
	maxStateLen = 256 << 10
)

// state, telemetry.json icerigi. Tarihler UTC "2006-01-02".
type state struct {
	Installed string                  `json:"installed,omitempty"`
	DailyTry  string                  `json:"daily_try,omitempty"` // gunluk raporun son denendigi gun
	CrashFail string                  `json:"crash_fail,omitempty"`
	Sent      bool                    `json:"sent,omitempty"`  // en az bir gunluk rapor gitti
	Month     string                  `json:"month,omitempty"` // "2006-01"
	Counters  map[string]int          `json:"counters,omitempty"`
	Crashes   []telemetry.CrashReport `json:"crashes,omitempty"`
	CrashDay  string                  `json:"crash_day,omitempty"`
	CrashSent int                     `json:"crash_sent,omitempty"`
	Claim     int64                   `json:"claim,omitempty"` // gonderim suruyor (unix, bitis)
}

// Recorder, bir uygulamanin (cli | desktop | service) sayac ve rapor durumu.
type Recorder struct {
	app, version string
	configPath   string // duzeyin okundugu ayar dosyasi
	dir          string // telemetry.json dizini

	now func() time.Time

	mu        sync.Mutex
	pending   map[string]int
	lastFlush time.Time
	timer     *time.Timer
}

// New, kapsama gore kayitci kurar: system = servis (sistem ayar dosyasi ve dizini).
func New(app, version string, system bool) *Recorder {
	p := config.SystemPath()
	if !system {
		up, err := config.Path()
		if err != nil {
			up = ""
		}
		p = up
	}
	return NewAt(app, version, p)
}

// NewAt, verilen ayar dosyasinin yaninda calisan kayitci (testler ve masaustu).
func NewAt(app, version, configPath string) *Recorder {
	r := &Recorder{app: app, version: strings.TrimPrefix(version, "v"), configPath: configPath, now: time.Now, pending: map[string]int{}}
	if configPath != "" {
		r.dir = filepath.Dir(configPath)
	}
	return r
}

var def atomic.Pointer[Recorder]

// Init, surecin varsayilan kayitcisini belirler. Cagrilmadiysa Inc hicbir sey yapmaz.
func Init(r *Recorder) { def.Store(r) }

// Default, varsayilan kayitci (yoksa nil).
func Default() *Recorder { return def.Load() }

// Inc, varsayilan kayitcida sayaci artirir.
func Inc(name string) {
	if r := def.Load(); r != nil {
		r.Inc(name)
	}
}

// Flush, bekleyen sayaclari diske yazar (surec cikmadan once).
func Flush() {
	if r := def.Load(); r != nil {
		r.Flush()
	}
}

// EnvDisabled: DO_NOT_TRACK=1 ya da ZORVEN_TELEMETRY=off her seyi kapatir.
func EnvDisabled() bool {
	v := strings.TrimSpace(os.Getenv("DO_NOT_TRACK"))
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(strings.TrimSpace(os.Getenv("ZORVEN_TELEMETRY")), "off")
}

// ConfiguredLevel, ayar dosyasindaki secim (ortam degiskeni hesaba katilmaz).
func (r *Recorder) ConfiguredLevel() telemetry.Level {
	if r.configPath == "" {
		return telemetry.Unset
	}
	_, l := ReadChoice(r.configPath)
	return l
}

// Level, etkin duzey.
func (r *Recorder) Level() telemetry.Level {
	if EnvDisabled() {
		return telemetry.Off
	}
	return r.ConfiguredLevel()
}

func collects(l telemetry.Level) bool { return l == telemetry.Crash || l == telemetry.All }

// Inc, listedeki bir sayaci artirir. Yazim en cok flushEvery'de bir yapilir.
func (r *Recorder) Inc(name string) {
	if !slices.Contains(telemetry.Counters, name) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending[name]++
	if wait := flushEvery - time.Since(r.lastFlush); wait <= 0 {
		r.flushLocked()
	} else if r.timer == nil {
		r.timer = time.AfterFunc(wait, r.Flush)
	}
}

// Flush, bekleyen sayaclari yazar; duzey all degilse atar.
func (r *Recorder) Flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushLocked()
}

func (r *Recorder) flushLocked() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if len(r.pending) == 0 {
		return
	}
	r.lastFlush = time.Now()
	add := r.pending
	r.pending = map[string]int{}
	switch l := r.Level(); {
	case !collects(l):
		r.Purge()
	case l == telemetry.All:
		_ = r.update(func(s *state) {
			if s.Counters == nil {
				s.Counters = map[string]int{}
			}
			for k, n := range add {
				s.Counters[k] = min(s.Counters[k]+n, telemetry.MaxCount)
			}
		})
	}
}

// Purge, durum dosyasini siler (duzey off/bos).
func (r *Recorder) Purge() {
	if r.dir == "" {
		return
	}
	p := filepath.Join(r.dir, stateName)
	if _, err := os.Stat(p); err != nil {
		return
	}
	if unlock, err := r.lock(); err == nil {
		defer unlock()
	}
	_ = os.Remove(p)
}

// lock, surecler arasi kilit (O_EXCL dosyasi; bayat kilit kirilir).
func (r *Recorder) lock() (func(), error) {
	p := filepath.Join(r.dir, lockName)
	deadline := time.Now().Add(lockWait)
	for {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { _ = os.Remove(p) }, nil
		}
		// Windows'ta silinmekte olan dosya ErrPermission verebilir: beklenip yeniden denenir.
		if (!errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission)) || time.Now().After(deadline) {
			return nil, err
		}
		if fi, serr := os.Stat(p); serr == nil && time.Since(fi.ModTime()) > lockStale {
			_ = os.Remove(p)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (r *Recorder) read() state {
	var s state
	if r.dir == "" {
		return s
	}
	b, err := os.ReadFile(filepath.Join(r.dir, stateName))
	if err != nil || len(b) > maxStateLen || json.Unmarshal(b, &s) != nil {
		return state{}
	}
	return s
}

// update, durumu kilit altinda okuyup degistirir ve atomik yazar (0600).
func (r *Recorder) update(fn func(*state)) error {
	if r.dir == "" {
		return errors.New("usage: dizin yok")
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return err
	}
	unlock, err := r.lock()
	if err != nil {
		return err
	}
	defer unlock()
	s := r.read()
	if s.Installed == "" {
		s.Installed = day(r.now())
	}
	fn(&s)
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(r.dir, stateName+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(b)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	return os.Rename(tmp.Name(), filepath.Join(r.dir, stateName))
}

func day(t time.Time) string { return t.UTC().Format("2006-01-02") }

// NoticeOnce, adli tek seferlik bildirim isaretini koyar; ilk kez ise true. Isaret telemetry.json'dan
// ayridir (o dosya duzey secilmeden tutulmaz).
func (r *Recorder) NoticeOnce(name string) bool {
	if r.dir == "" || os.MkdirAll(r.dir, 0o700) != nil {
		return false
	}
	f, err := os.OpenFile(filepath.Join(r.dir, "privacy."+name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// Status, `zorven telemetry status` icin ozet.
type Status struct {
	Configured, Effective telemetry.Level
	LastTry               string
	PendingCrashes        int
}

// Status, anlik durum.
func (r *Recorder) Status() Status {
	s := r.read()
	return Status{Configured: r.ConfiguredLevel(), Effective: r.Level(), LastTry: s.DailyTry, PendingCrashes: len(s.Crashes)}
}
