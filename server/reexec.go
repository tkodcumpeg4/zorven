package main

// Yerinde guncelleme (konteyneri yeniden yaratmadan ikili degistirme) ve kapanis bekcisi.
//
// Neden: canli konteyner 400'den fazla port yayinliyor (ham TCP/UDP tunel havuzu, iki IP). Docker her port icin
// ayri kural ve vekil sureci kurar; konteyneri yeniden yaratmak ya da yeniden baslatmak bu eslemelerin sokulup
// yeniden kurulmasi demektir. Olcum (2026-12-23 dagitimi): eski konteynerin kaldirilmasi 43 sn, yenisinin port
// eslemeleri 47 sn; sunucunun kendi acilisi 1,5 sn. Konteynere dokunmadan sureci degistirince bu 90 sn ortadan kalkar.
//
// Nasil:
//   - Baslangicta: ZORVEN_BIN_OVERRIDE (varsayilan /app/bin/zorven-server) varsa ve calisan ikili o degilse,
//     surec kendini o dosyayla degistirir (exec). Dosya yoksa hicbir sey degismez. /app/bin konteynere SALT OKUNUR
//     baglanir; sunucu sureci oraya yazamaz (ele gecirilen surec kendini kalici kilamaz), dosyayi yalniz dagitimi
//     yapan yonetici degistirir.
//   - SIGUSR2: yeni ikili "--version" ile sinanir; calisiyorsa sunucu SIGTERM ile ayni duzgun kapanisi yapar ve
//     cikmak yerine yeni ikiliyi exec eder. Surec kimligi (PID 1) ve konteyner ayni kalir, portlara dokunulmaz.
//     Yeni ikili calismiyorsa istek reddedilir, sunucu calismaya devam eder.
//   - Kapanis bekcisi: kapanis sinyalinden sonra ZORVEN_SHUTDOWN_HARD_LIMIT (varsayilan 25 sn) icinde surec
//     bitmediyse tum goroutine yiginlari gunluge yazilir ve surec zorla sonlanir (yerinde guncellemede: yeni ikili
//     exec edilir). Docker 30 sn sonra zaten SIGKILL gonderiyordu; fark, artik nerede takildiginin gorunmesidir.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

const (
	binOverrideEnv     = "ZORVEN_BIN_OVERRIDE"
	binOverrideDefault = "/app/bin/zorven-server"
	// binImageEnv: baslangicta gecersiz kilma ikilisine gecilirken imajdaki ikilinin yolu buraya yazilir; gecersiz
	// kilma dosyasi sonradan kaldirilirsa SIGUSR2 imajdaki ikiliye doner (geri alma).
	binImageEnv        = "ZORVEN_BIN_IMAGE"
	shutdownLimitEnv   = "ZORVEN_SHUTDOWN_HARD_LIMIT"
	shutdownLimitDef   = 25 * time.Second
	reexecProbeTimeout = 10 * time.Second
)

// reexecTarget: doluysa surec cikarken bu ikiliyi exec eder (SIGUSR2 ile istenen yerinde guncelleme).
var reexecTarget atomic.Pointer[string]

// execFn, sureci baska bir ikiliyle degistirir (bkz. reexec_unix.go / reexec_windows.go); testte degistirilir.
var execFn = platformExec

// binOverridePath, yerinde guncelleme ikilisinin yolu. "off" (ya da "0") ozelligi kapatir.
func binOverridePath(getenv func(string) string) string {
	v := strings.TrimSpace(getenv(binOverrideEnv))
	switch strings.ToLower(v) {
	case "":
		return binOverrideDefault
	case "off", "0", "false":
		return ""
	}
	return v
}

// overrideUsable, yol calistirilabilir duz bir dosya mi.
func overrideUsable(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 && fi.Size() > 0
}

// samePath, iki yol ayni dosyayi mi gosteriyor (sembolik baglar cozulur; cozulemezse duz karsilastirma).
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// shouldExecOverride, baslangicta gecersiz kilma ikilisine gecilmeli mi: dosya kullanilabilir ve calisan ikili o degil.
func shouldExecOverride(self, override string) bool {
	return overrideUsable(override) && self != "" && !samePath(self, override)
}

// startupOverride, surecin EN BASINDA cagrilir. Gecersiz kilma ikilisi varsa sureci onunla degistirir; exec
// basarisizsa (bozuk dosya, yanlis mimari) uyarir ve imajdaki ikiliyle devam eder: bozuk bir dosya sunucuyu
// acilmaz hale getirmemeli.
func startupOverride() {
	override := binOverridePath(os.Getenv)
	self, err := os.Executable()
	if err != nil || !shouldExecOverride(self, override) {
		return
	}
	args := append([]string{override}, os.Args[1:]...)
	if err := execFn(override, args, append(os.Environ(), binImageEnv+"="+self)); err != nil {
		_, _ = os.Stderr.WriteString("UYARI: yerinde guncelleme ikilisi calistirilamadi (" + override + "): " + err.Error() + "; imajdaki ikiliyle devam ediliyor\n")
	}
}

// reexecCandidate, SIGUSR2 geldiginde gecilecek ikili: gecersiz kilma dosyasi varsa o; yoksa (dosya kaldirildi:
// geri alma) imajdaki ikili; o da bilinmiyorsa calisan ikilinin kendisi (ayni ikiliyle yeniden baslatma).
func reexecCandidate(getenv func(string) string) string {
	if t := binOverridePath(getenv); overrideUsable(t) {
		return t
	}
	if img := strings.TrimSpace(getenv(binImageEnv)); overrideUsable(img) {
		return img
	}
	return activeBinary()
}

// activeBinary, calisan ikilinin yolu (gunluk icin).
func activeBinary() string {
	self, err := os.Executable()
	if err != nil {
		return "?"
	}
	return strings.TrimSuffix(self, " (deleted)")
}

// probeBinary, ikiliyi "--version" ile calistirip sinar (bozuk ya da yanlis mimarili dosyaya gecilmesin).
func probeBinary(ctx context.Context, path string) (string, error) {
	if !overrideUsable(path) {
		return "", errors.New("dosya yok ya da calistirilabilir degil")
	}
	pctx, cancel := context.WithTimeout(ctx, reexecProbeTimeout)
	defer cancel()
	out, err := exec.CommandContext(pctx, path, "--version").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// watchReexec, SIGUSR2'yi dinler: yeni ikili calisiyorsa duzgun kapanisi baslatir ve cikista exec edilmesini ister.
// stop: kapanisi baslatan islev (sigCtx iptali). Yalniz bir kez tetiklenir.
func watchReexec(ctx context.Context, stop func(), log *slog.Logger) {
	ch := make(chan os.Signal, 1)
	if !notifyReexecSignal(ch) {
		return // bu isletim sisteminde yerinde guncelleme yok
	}
	go func() {
		defer signal.Stop(ch)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ch:
			}
			target := reexecCandidate(os.Getenv)
			ver, err := probeBinary(ctx, target)
			if err != nil {
				log.Error("yerinde guncelleme REDDEDILDI: yeni ikili calismiyor; sunucu calismaya devam ediyor", "ikili", target, "hata", err)
				continue
			}
			log.Info("yerinde guncelleme istendi (SIGUSR2): duzgun kapanis, sonra yeni ikili", "ikili", target, "yeni_surum", ver, "calisan_surum", buildVersion)
			reexecTarget.Store(&target)
			stop()
			return
		}
	}()
}

// reexecIfRequested, surec cikarken cagrilir: yerinde guncelleme istendiyse yeni ikiliyi exec eder (donmez).
// Exec basarisizsa hata yazar ve doner; cagiran sifirdan farkli kodla cikar, konteyner yeniden baslar.
func reexecIfRequested() {
	t := reexecTarget.Load()
	if t == nil {
		return
	}
	args := append([]string{*t}, os.Args[1:]...)
	if err := execFn(*t, args, os.Environ()); err != nil {
		_, _ = os.Stderr.WriteString("HATA: yerinde guncelleme exec basarisiz (" + *t + "): " + err.Error() + "\n")
		os.Exit(1)
	}
}

// shutdownHardLimit, kapanis bekcisinin suresi. 0 ya da gecersiz = varsayilan; "off" = bekci kapali.
func shutdownHardLimit(getenv func(string) string) time.Duration {
	v := strings.TrimSpace(getenv(shutdownLimitEnv))
	if strings.EqualFold(v, "off") {
		return 0
	}
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return d
	}
	return shutdownLimitDef
}

// exitFn, testte degistirilir.
var exitFn = os.Exit

// watchShutdownDeadline, kapanis sinyalinden sonra limit icinde surec bitmediyse nerede takildigini gosterir:
// tum goroutine yiginlarini stderr'e yazar ve sureci sonlandirir (yerinde guncellemede yeni ikiliyi exec eder).
func watchShutdownDeadline(sigCtx context.Context, limit time.Duration, log *slog.Logger) {
	if limit <= 0 {
		return
	}
	go func() {
		<-sigCtx.Done()
		time.Sleep(limit)
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		log.Error("kapanis suresinde bitmedi; goroutine yiginlari yaziliyor ve surec zorla sonlandiriliyor", "sinir_sn", limit.Seconds(), "goroutine", runtime.NumGoroutine())
		_, _ = os.Stderr.Write(buf[:n])
		_, _ = os.Stderr.WriteString("\n")
		reexecIfRequested()
		exitFn(1)
	}()
}
