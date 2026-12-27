package agent

// Cihaz ozellikleri (protocol.DeviceSpecs): yalniz kullanici acikca karar verdiyse gonderilir.
// ShareSpecs nil = sorulmadi = HICBIR mesaj gitmez; true = ozet; false = {off:true} (sunucu siler).

import (
	"context"

	"github.com/tkodcumpeg4/zorven/client/specs"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// collectSpecs testlerde degistirilebilir.
var collectSpecs = specs.Collect

func (a *Agent) shareSpecs() *bool {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	return a.ShareSpecs
}

// sendDeviceSpecs, el sikisma sonrasi (ve secim degisince) ozeti gonderir. Ayri goroutine'de cagrilir.
func (a *Agent) sendDeviceSpecs(ctx context.Context, cs *clientSession) {
	share := a.shareSpecs()
	if share == nil {
		return
	}
	msg := specs.Off()
	if *share {
		msg = collectSpecs(ctx)
	}
	// Toplama sirasinda secim degistiyse eski karari uygulama.
	if now := a.shareSpecs(); now == nil || *now != *share {
		return
	}
	if err := cs.sendControl(ctx, msg, protocol.TypeDeviceSpecs); err != nil {
		a.Log.Debug("device_specs gonderilemedi", "hata", err)
	}
}

// SetShareSpecs, secimi canli degistirir (nil = sorulmadi); bagliysa sunucuya hemen bildirir.
// Degisiklik olduysa true.
func (a *Agent) SetShareSpecs(v *bool) bool {
	a.cfgMu.Lock()
	old := a.ShareSpecs
	changed := (old == nil) != (v == nil) || (old != nil && v != nil && *old != *v)
	if v != nil {
		c := *v
		v = &c
	}
	a.ShareSpecs = v
	a.cfgMu.Unlock()
	if !changed {
		return false
	}
	a.mu.Lock()
	cs, ok := a.curCS, a.deviceSpecs
	a.mu.Unlock()
	if cs != nil && ok {
		ctx := context.Background()
		if p := a.runCtx.Load(); p != nil {
			ctx = *p
		}
		go a.sendDeviceSpecs(ctx, cs)
	}
	return true
}
