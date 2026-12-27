package tunnel

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

func TestSanitizeDeviceSpecs(t *testing.T) {
	sp := SanitizeDeviceSpecs(protocol.DeviceSpecs{
		OSName: "  Ubuntu\r\n24.04\x00\x1b\u202e ", CPUModel: strings.Repeat("ç", 500), Arch: "amd64",
		CPUThreads: 1024, CPUCores: 1025, MemoryTotalMB: 64<<20 + 1, DiskTotalGB: 10 << 20,
		GPUs: []string{"", "a", "b\nc", "d", "e", "f"}, Virtual: "baska",
	})
	if sp == nil || sp.OSName != "Ubuntu 24.04" || utf8.RuneCountInString(sp.CPUModel) != 120 {
		t.Fatalf("metin: %+v", sp)
	}
	if sp.CPUThreads != 1024 || sp.CPUCores != 0 || sp.MemoryTotalMB != 0 || sp.DiskTotalGB != 10<<20 || sp.Virtual != "" {
		t.Fatalf("sayi/enum: %+v", sp)
	}
	if !reflect.DeepEqual(sp.GPUs, []string{"a", "b c", "d", "e"}) {
		t.Fatalf("gpu: %q", sp.GPUs)
	}
	if SanitizeDeviceSpecs(protocol.DeviceSpecs{Off: true, OSName: "x"}) != nil {
		t.Error("off: nil olmali")
	}
	if SanitizeDeviceSpecs(protocol.DeviceSpecs{CPUThreads: -1, OSName: "\x00"}) != nil {
		t.Error("bos ozet: nil olmali")
	}
}

func TestHandleDeviceSpecsRateLimit(t *testing.T) {
	var got []bool
	s := &Session{}
	s.onDeviceSpecs = func(_ context.Context, m protocol.DeviceSpecs) { got = append(got, m.Off) }
	send := func(off bool) { s.handleDeviceSpecs(context.Background(), protocol.DeviceSpecs{Off: off}) }
	send(false)
	send(false) // atlanir
	send(true)  // silme istegi dusmez
	send(true)  // atlanir
	send(false) // atlanir
	if !reflect.DeepEqual(got, []bool{false, true}) {
		t.Fatalf("islenen: %v", got)
	}
	s.lastDeviceSpecsAt = time.Now().Add(-31 * time.Second)
	send(false)
	if len(got) != 3 {
		t.Fatalf("aralik sonrasi islenmeli: %v", got)
	}
}

type specsStore struct {
	versionStore
	tenant, client string
}

func (f *specsStore) SetClientSpecs(_ context.Context, tenantID, clientID string, _ *store.ClientSpecs) error {
	f.tenant, f.client = tenantID, clientID
	return nil
}

// Kiraci ve istemci oturumdan gelir; kiracisiz oturum ya da desteklemeyen depo yazmaz.
func TestRecordDeviceSpecsUsesSessionScope(t *testing.T) {
	f := &specsStore{}
	h := &Handler{Store: f}
	h.recordDeviceSpecs(context.Background(), &Session{ClientID: "cli_1"}, protocol.DeviceSpecs{OSName: "x"})
	if f.client != "" {
		t.Fatal("kiracisiz oturum yazmamali")
	}
	h.recordDeviceSpecs(context.Background(), &Session{ClientID: "cli_1", TenantID: "ten_a"}, protocol.DeviceSpecs{OSName: "x"})
	if f.tenant != "ten_a" || f.client != "cli_1" {
		t.Fatalf("kapsam: %q %q", f.tenant, f.client)
	}
	if (&Handler{Store: &versionStore{}}).deviceSpecsStore() != nil {
		t.Fatal("desteklemeyen depoda ozellik ilan edilmemeli")
	}
}

// Pazarlanmadiysa mesaj yok sayilir; pazarlandiysa okuma dongusunden kancaya ulasir.
func TestHandleControlDeviceSpecs(t *testing.T) {
	var got string
	s := &Session{}
	s.onDeviceSpecs = func(_ context.Context, m protocol.DeviceSpecs) { got = m.OSName }
	data := []byte(`{"type":"device_specs","os_name":"Ubuntu"}`)
	if err := s.handleControl(context.Background(), data); err != nil || got != "" {
		t.Fatalf("pazarlanmamis: %v %q", err, got)
	}
	s.deviceSpecs = true
	if err := s.handleControl(context.Background(), data); err != nil || got != "Ubuntu" {
		t.Fatalf("pazarlanmis: %v %q", err, got)
	}
}
