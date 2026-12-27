package usage

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/client/metrics"
	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

const (
	sendTimeout = 10 * time.Second
	sendEvery   = 24 * time.Hour
	claimFor    = 30 * time.Second
	userAgent   = "zorven"
	// testURLEnv yalniz "dev" surumunde ve testlerde gecerlidir; yayin ikilisi yok sayar.
	testURLEnv = "ZORVEN_TELEMETRY_TEST_URL"
)

// Target, raporun gidecegi sunucu (ajanin kullandigi adres ve TLS ayari).
type Target struct {
	Server     string // host:port
	Insecure   bool   // yerel kip: gonderilmez
	CACertPath string
}

// Run, acilistan 1-10 dk sonra ve sonra 24 saatte bir gonderir; ctx bitince sayaclari yazar.
func (r *Recorder) Run(ctx context.Context, target func() Target, log *slog.Logger) {
	wait := time.Minute + time.Duration(rand.Int64N(int64(9*time.Minute)))
	for {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			r.Flush()
			return
		case <-t.C:
		}
		if err := r.Send(ctx, target()); err != nil && log != nil {
			log.Debug("telemetri gonderilemedi", "hata", err)
		}
		wait = sendEvery
	}
}

func (r *Recorder) endpoint(t Target) string {
	if r.version == "dev" || testing.Testing() {
		if u := os.Getenv(testURLEnv); u != "" {
			return u
		}
	}
	if r.version == "dev" || r.version == "" || t.Insecure || t.Server == "" {
		return ""
	}
	return "https://" + t.Server + telemetry.Path
}

// hardware, kaba donanim kovalari (testlerde sabitlenebilir).
var hardware = func() (threads, memory string) {
	return telemetry.ThreadsBucket(runtime.NumCPU()), telemetry.MemoryBucket(metrics.MemoryTotalMB())
}

// build, s durumundan today gunu gonderilecek raporu uretir; gonderilecek bir sey yoksa ya da rapor
// gecersizse false.
func (r *Recorder) build(s state, level telemetry.Level, today string) (telemetry.Report, bool) {
	rep := telemetry.Report{V: telemetry.FormatVersion, App: r.app, Version: r.version, OS: runtime.GOOS, Arch: runtime.GOARCH}
	if !collects(level) {
		return rep, false
	}
	if level == telemetry.All && s.DailyTry != today {
		rep.Daily = true
		rep.Month = s.Month != today[:7]
		rep.New = !s.Sent
		rep.Threads, rep.Memory = hardware()
		for k, n := range s.Counters {
			if n > 0 && slices.Contains(telemetry.Counters, k) {
				if rep.Counters == nil {
					rep.Counters = map[string]int{}
				}
				rep.Counters[k] = min(n, telemetry.MaxCount)
			}
		}
	}
	sent := s.CrashSent
	if s.CrashDay != today {
		sent = 0
	}
	if n := min(len(s.Crashes), telemetry.MaxCrashes-sent); n > 0 && s.CrashFail != today {
		for _, c := range s.Crashes[:n] {
			c.Frames = slices.Clone(c.Frames)
			rep.Crashes = append(rep.Crashes, c)
		}
	}
	shrink(&rep)
	return rep, rep.Validate() == nil
}

// shrink, govde sinirini asan raporun en uzun izlerinden cerceve duser.
func shrink(rep *telemetry.Report) {
	for {
		b, err := json.Marshal(rep)
		if err != nil || len(b) <= telemetry.MaxBody {
			return
		}
		longest := -1
		for i, c := range rep.Crashes {
			if len(c.Frames) > 1 && (longest < 0 || len(c.Frames) > len(rep.Crashes[longest].Frames)) {
				longest = i
			}
		}
		if longest < 0 {
			return
		}
		f := rep.Crashes[longest].Frames
		rep.Crashes[longest].Frames = f[:len(f)-1]
	}
}

// Send, gunu gelmis bir rapor varsa bir kez gonderir. Hata sessizce gecilir: ertesi gun denenir.
func (r *Recorder) Send(ctx context.Context, t Target) error {
	r.Flush()
	level := r.Level()
	if !collects(level) {
		r.Purge()
		return nil
	}
	url := r.endpoint(t)
	if url == "" {
		return nil
	}
	now := r.now()
	today := day(now)
	var rep telemetry.Report
	var ok bool
	if err := r.update(func(s *state) {
		if s.Claim > now.Unix() {
			return // baska bir surec gonderiyor
		}
		if level != telemetry.All {
			s.Counters = nil
		}
		if rep, ok = r.build(*s, level, today); ok {
			s.Claim = now.Add(claimFor).Unix()
		}
	}); err != nil {
		return err
	}
	if !ok {
		return nil
	}
	err := post(ctx, url, t.CACertPath, rep)
	// Gonderim sirasinda izin geri alindiysa dosyayi yeniden olusturma.
	if !collects(r.Level()) {
		r.Purge()
		return err
	}
	uerr := r.update(func(s *state) {
		s.Claim = 0
		if rep.Daily {
			s.DailyTry = today
		}
		if err != nil {
			if len(rep.Crashes) > 0 {
				s.CrashFail = today
			}
			return
		}
		if rep.Daily {
			s.Sent, s.Month = true, today[:7]
			for k, n := range rep.Counters {
				if s.Counters[k] -= n; s.Counters[k] <= 0 {
					delete(s.Counters, k)
				}
			}
		}
		if n := min(len(rep.Crashes), len(s.Crashes)); n > 0 {
			if s.CrashDay != today {
				s.CrashDay, s.CrashSent = today, 0
			}
			s.CrashSent += n
			s.Crashes = s.Crashes[n:]
		}
	})
	return errors.Join(err, uerr)
}

// post: kimlik basligi, cerez ve kimlik YOK; User-Agent sabit; yonlendirme izlenmez.
func post(ctx context.Context, url, caPath string, rep telemetry.Report) error {
	body, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: sendTimeout}).DialContext,
		TLSHandshakeTimeout: sendTimeout,
		DisableCompression:  true, // Accept-Encoding basligi eklenmesin
		DisableKeepAlives:   true,
	}
	if caPath != "" {
		pem, err := os.ReadFile(caPath)
		if err != nil {
			return err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return errors.New("CA sertifikasi gecersiz")
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	hc := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("telemetri http %d", resp.StatusCode)
	}
	return nil
}

// Preview, bir sonraki raporun birebir JSON'u (gondermez). Duzey off/bos ise "hepsine izin verilseydi"
// gidecek rapor doner ve wouldSend false olur. Gonderilecek bir sey yoksa JSON bostur.
func (r *Recorder) Preview() (out string, wouldSend bool) {
	level := r.Level()
	wouldSend = collects(level)
	var s state
	if wouldSend {
		r.Flush()
		s = r.read()
	} else {
		level = telemetry.All
	}
	now := r.now()
	today := day(now)
	if s.DailyTry == today {
		today = day(now.Add(sendEvery)) // bugunku gitti: yarinki
	}
	rep, ok := r.build(s, level, today)
	if !ok && !rep.Daily && len(rep.Crashes) == 0 {
		return "", wouldSend
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return "", wouldSend
	}
	return string(b), wouldSend
}
