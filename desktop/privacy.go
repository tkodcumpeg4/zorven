package main

// Izinler (cihaz ozellikleri + kimliksiz tanilama) ve "ne gonderilir" goruntusu. Secimler CLI ile ortak
// kullanici ayar dosyasinda (share_device_specs, telemetry) durur; Windows kurulu kipte ayrica servisin
// sistem ayarina yukseltilmis yardimciyla yazilir. Sorulmadan hicbiri gonderilmez.

import (
	"context"

	"github.com/tkodcumpeg4/zorven/client/i18n"
	"github.com/tkodcumpeg4/zorven/client/localctl"
	"github.com/tkodcumpeg4/zorven/client/usage"
	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

// Servis ayarina yazilan secim anahtarlari (bkz. svcperms.go).
const (
	permSpecs          = "share_device_specs"
	permTelemetryOff   = "telemetry_off"
	permTelemetryCrash = "telemetry_crash"
	permTelemetryAll   = "telemetry_all"
)

// PrivacyInfo, arayuze bildirilen secimler. "" = sorulmadi.
type PrivacyInfo struct {
	Specs      string `json:"specs"` // "" | "true" | "false"
	Level      string `json:"level"` // "" | "off" | "crash" | "all"
	EnvOff     bool   `json:"env_off"`
	PrivacyURL string `json:"privacy_url"`
}

// PrivacyResult, kayit sonucu; Note, basariyla kaydedildiyse ek bilgi.
type PrivacyResult struct {
	Error string `json:"error,omitempty"`
	Note  string `json:"note,omitempty"`
}

// TelemetryPreviewInfo, bir sonraki raporun birebir JSON'u.
type TelemetryPreviewInfo struct {
	JSON    string `json:"json"`
	Sending bool   `json:"sending"` // false: su an bir sey gonderilmiyor, JSON "izin verilseydi"
}

func readPrivacy() (share *bool, level telemetry.Level) {
	p, err := configPath()
	if err != nil {
		return nil, telemetry.Unset
	}
	return usage.ReadChoice(p)
}

func writePrivacy(share *bool, level *telemetry.Level) error {
	cfgFileMu.Lock()
	defer cfgFileMu.Unlock()
	p, err := configPath()
	if err != nil {
		return err
	}
	return usage.WriteChoice(p, share, level)
}

// parsePrivacy, arayuz degerlerini cozer; "" = o secime dokunma.
func parsePrivacy(specs, level string) (share *bool, lvl *telemetry.Level, ok bool) {
	switch specs {
	case "true", "false":
		v := specs == "true"
		share = &v
	case "":
	default:
		return nil, nil, false
	}
	if level != "" {
		l, err := telemetry.ParseLevel(level)
		if err != nil {
			return nil, nil, false
		}
		lvl = &l
	}
	return share, lvl, share != nil || lvl != nil
}

// GetPrivacy, kayitli secimler.
func (a *App) GetPrivacy() PrivacyInfo {
	share, level := readPrivacy()
	info := PrivacyInfo{Level: string(level), EnvOff: usage.EnvDisabled(), PrivacyURL: usage.PrivacyURL(i18n.Lang())}
	if share != nil {
		info.Specs = "false"
		if *share {
			info.Specs = "true"
		}
	}
	return info
}

// PrivacyPrompt, acilista ne gosterilecegi: "" (bir sey yok), "first" (yeni kurulum: izin ekrani),
// "banner" (var olan kurulum: bir kez tek satir hatirlatma).
func (a *App) PrivacyPrompt() string {
	share, level := readPrivacy()
	if share != nil && level != telemetry.Unset {
		return ""
	}
	if !a.hadToken {
		return "first"
	}
	p, err := configPath()
	if err != nil || !usage.NewAt(usage.AppDesktop, version, p).NoticeOnce("card") {
		return ""
	}
	return "banner"
}

// SetPrivacy, secimleri kaydeder ve calisan ajana yansitir.
func (a *App) SetPrivacy(specs, level string) PrivacyResult {
	share, lvl, ok := parsePrivacy(specs, level)
	if !ok {
		return PrivacyResult{Error: tm("priv.invalid")}
	}
	// Kurulu kip: ozeti gonderen servistir; once onun ayari (UAC reddedilirse hicbir sey degismez).
	if installedMode() {
		patch := map[string]bool{}
		if share != nil {
			patch[permSpecs] = *share
		}
		if lvl != nil {
			switch *lvl {
			case telemetry.All:
				patch[permTelemetryAll] = true
			case telemetry.Crash:
				patch[permTelemetryCrash] = true
			default:
				patch[permTelemetryOff] = true
			}
		}
		if err := applySvcPerms(patch); err != nil {
			return PrivacyResult{Error: tm("perm.applyFail", err.Error())}
		}
	}
	if err := writePrivacy(share, lvl); err != nil {
		return PrivacyResult{Error: tm("app.saveFail", err.Error())}
	}
	if share != nil {
		a.mu.Lock()
		ag := a.ag
		a.mu.Unlock()
		if ag != nil {
			ag.SetShareSpecs(share)
		}
	}
	if installedMode() {
		return PrivacyResult{}
	}
	if s := a.svcSnapshot(); s.Found {
		if s.Service {
			// Sistem servisinin ayari bu kullanicinin yazamayacagi dosyadadir.
			return PrivacyResult{Note: tm("priv.serviceNote")}
		}
		if ep, err := localctl.UserEndpoint(); err == nil {
			_, _ = localctl.Call(ep, localctl.Request{Op: "reload"})
		}
	}
	return PrivacyResult{}
}

// GetTelemetryPreview, "ne gonderilir": bir sonraki raporun birebir JSON'u (gondermez).
func (a *App) GetTelemetryPreview() TelemetryPreviewInfo {
	p, err := configPath()
	if err != nil {
		return TelemetryPreviewInfo{}
	}
	out, sending := usage.NewAt(usage.AppDesktop, version, p).Preview()
	return TelemetryPreviewInfo{JSON: out, Sending: sending}
}

// TrackSettingsOpen, ayarlar sayfasi acilis sayaci (yalniz izin varsa tutulur).
func (a *App) TrackSettingsOpen() { usage.Inc("settings_open") }

// startUsage, cokme yakalama, acilis sayaci ve gonderim dongusu (yalniz main'de Init edildiyse).
func (a *App) startUsage(ctx context.Context) {
	rec := usage.Default()
	if rec == nil {
		return
	}
	rec.CaptureCrash(rec.Dir(), "crash-desktop.log", "")
	usage.Inc("start")
	go rec.Run(ctx, func() usage.Target {
		c := a.cfgCopy()
		return usage.Target{Server: c.ServerAddr, Insecure: c.Insecure, CACertPath: c.CACertPath}
	}, a.log)
}
