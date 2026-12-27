package usage

// Izin secimleri (cihaz ozellikleri + tanilama duzeyi) ayar dosyasinda durur; CLI ve masaustu ayni
// yoldan okur/yazar. nil / Unset = SORULMADI.

import (
	"github.com/tkodcumpeg4/zorven/client/config"
	"github.com/tkodcumpeg4/zorven/shared/telemetry"
)

// PrivacyURL, gizlilik sayfasi (tr disindaki dillerde Ingilizce).
func PrivacyURL(lang string) string {
	if lang == "tr" {
		return "https://zorven.app/legal/privacy"
	}
	return "https://zorven.app/en/legal/privacy"
}

// ReadChoice, dosyadaki secimler (okunamazsa sorulmadi).
func ReadChoice(path string) (share *bool, level telemetry.Level) {
	c, err := config.LoadFile(path)
	if err != nil {
		return nil, telemetry.Unset
	}
	l, err := telemetry.ParseLevel(c.Telemetry)
	if err != nil {
		l = telemetry.Unset
	}
	return c.ShareDeviceSpecs, l
}

// WriteChoice, verilen secimleri dosyaya yazar (nil = o secime dokunma). Diger alanlar korunur.
// Toplama izni kalktiysa dosyanin yanindaki sayac durumu silinir.
func WriteChoice(path string, share *bool, level *telemetry.Level) error {
	c, err := config.LoadFile(path)
	if err != nil {
		return err
	}
	if share != nil {
		v := *share
		c.ShareDeviceSpecs = &v
	}
	if level != nil {
		c.Telemetry = string(*level)
	}
	if err := config.SaveFile(path, c); err != nil {
		return err
	}
	if level != nil && !collects(*level) {
		NewAt(AppCLI, "", path).Purge()
	}
	return nil
}
