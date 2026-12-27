package tunnel

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// minDeviceSpecsInterval, ayni oturumdan iki donanim ozeti arasindaki asgari sure.
const minDeviceSpecsInterval = 30 * time.Second

// Makul ust sinirlar: asan sayi "bilinmiyor" (0) sayilir, kirpilmaz.
const (
	maxSpecText     = 120
	maxSpecThreads  = 1024
	maxSpecMemoryMB = 64 << 20 // 64 TB
	maxSpecDiskGB   = 10 << 20 // 10 PB
	maxSpecGPUs     = 4
)

// handleDeviceSpecs, oturum okuma dongusunden cagrilir. Off (silme istegi) sinira takilmaz, ama yalniz
// onceki islenen mesaj Off degilse: kullanicinin kapatmasi dusmez, pencere basina en cok iki yazim olur.
func (s *Session) handleDeviceSpecs(ctx context.Context, m protocol.DeviceSpecs) {
	now := time.Now()
	if !s.lastDeviceSpecsAt.IsZero() && now.Sub(s.lastDeviceSpecsAt) < minDeviceSpecsInterval &&
		!(m.Off && !s.lastDeviceSpecsOff) {
		return
	}
	s.lastDeviceSpecsAt, s.lastDeviceSpecsOff = now, m.Off
	if s.onDeviceSpecs != nil {
		s.onDeviceSpecs(ctx, m)
	}
}

// cleanSpecText, metni tek satira indirir, kontrol/bicim karakterlerini atar, en cok 120 karakter birakir.
func cleanSpecText(v string) string {
	v = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t' || r == '\u2028' || r == '\u2029':
			return ' '
		case r == unicode.ReplacementChar || unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(v, ""))
	v = strings.Join(strings.Fields(v), " ")
	if rs := []rune(v); len(rs) > maxSpecText {
		v = strings.TrimSpace(string(rs[:maxSpecText]))
	}
	return v
}

// SanitizeDeviceSpecs, istemci beyanini sinirlar. Off ya da tamamen bos ozet icin nil (kayit silinir).
func SanitizeDeviceSpecs(m protocol.DeviceSpecs) *store.ClientSpecs {
	if m.Off {
		return nil
	}
	count := func(n int) int {
		if n < 0 || n > maxSpecThreads {
			return 0
		}
		return n
	}
	size := func(n, limit uint64) uint64 {
		if n > limit {
			return 0
		}
		return n
	}
	sp := store.ClientSpecs{
		OSName:        cleanSpecText(m.OSName),
		OSVersion:     cleanSpecText(m.OSVersion),
		Arch:          cleanSpecText(m.Arch),
		CPUModel:      cleanSpecText(m.CPUModel),
		CPUThreads:    count(m.CPUThreads),
		CPUCores:      count(m.CPUCores),
		MemoryTotalMB: size(m.MemoryTotalMB, maxSpecMemoryMB),
		DiskTotalGB:   size(m.DiskTotalGB, maxSpecDiskGB),
	}
	for _, g := range m.GPUs {
		if len(sp.GPUs) == maxSpecGPUs {
			break
		}
		if g = cleanSpecText(g); g != "" {
			sp.GPUs = append(sp.GPUs, g)
		}
	}
	if m.Virtual == "vm" || m.Virtual == "container" {
		sp.Virtual = m.Virtual
	}
	if sp.OSName == "" && sp.OSVersion == "" && sp.Arch == "" && sp.CPUModel == "" && sp.CPUThreads == 0 &&
		sp.CPUCores == 0 && sp.MemoryTotalMB == 0 && sp.DiskTotalGB == 0 && len(sp.GPUs) == 0 && sp.Virtual == "" {
		return nil
	}
	return &sp
}

func (h *Handler) deviceSpecsStore() store.DeviceSpecsStore {
	ds, _ := h.Store.(store.DeviceSpecsStore)
	return ds
}

// recordDeviceSpecs, ozeti kalicilastirir. Kiraci ve istemci kimligi OTURUMDAN gelir, mesajdan degil.
func (h *Handler) recordDeviceSpecs(ctx context.Context, s *Session, m protocol.DeviceSpecs) {
	ds := h.deviceSpecsStore()
	if ds == nil || s.TenantID == "" {
		return
	}
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := ds.SetClientSpecs(wctx, s.TenantID, s.ClientID, SanitizeDeviceSpecs(m)); err != nil {
		h.Log.Warn("donanim ozeti kaydedilemedi", "client", s.ClientID, "hata", err)
	}
}
