package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tkodcumpeg4/zorven/server/entitlements"
	"github.com/tkodcumpeg4/zorven/server/store"
	"github.com/tkodcumpeg4/zorven/server/tenanthost"
	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// quotaStore, el sikismanin kullandigi en kucuk bellek ici depo.
type quotaStore struct {
	store.Store
	mu      sync.Mutex
	tunnels []store.Tunnel
}

func (f *quotaStore) UpdateDeviceInfo(context.Context, string, store.DeviceInfo) error { return nil }
func (f *quotaStore) ListTunnelsByClient(_ context.Context, clientID string) ([]store.Tunnel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.Tunnel
	for _, t := range f.tunnels {
		if t.ClientID == clientID {
			out = append(out, t)
		}
	}
	return out, nil
}
func (f *quotaStore) ListHostnamesByClient(context.Context, string) ([]store.Hostname, error) {
	return nil, nil
}
func (f *quotaStore) GetDeviceConfigByClient(context.Context, string) (*protocol.AgentSettings, error) {
	return nil, nil
}
func (f *quotaStore) GetSubscription(_ context.Context, tenantID string) (store.Subscription, error) {
	return store.Subscription{TenantID: tenantID, Plan: "free", MaxTunnels: 2}, nil
}
func (f *quotaStore) GetPlan(context.Context, string) (store.Plan, error) {
	return store.Plan{}, store.ErrNotFound
}
func (f *quotaStore) CountTunnels(_ context.Context, tenantID string) (int, error) {
	f.mu.Lock()
	n := len(f.tunnels)
	f.mu.Unlock()
	return n, nil
}
func (f *quotaStore) CreateTunnel(_ context.Context, tenantID, clientID, target string) (store.Tunnel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := store.Tunnel{ID: fmt.Sprintf("tun_%d", len(f.tunnels)), TenantID: tenantID, ClientID: clientID, Target: target, Enabled: true}
	f.tunnels = append(f.tunnels, t)
	return t, nil
}
func (f *quotaStore) GetTenant(_ context.Context, id string) (store.Tenant, error) {
	return store.Tenant{ID: id, Slug: "acme"}, nil
}
func (f *quotaStore) AddHostname(_ context.Context, tenantID, tunnelID, fqdn, typ string) (store.Hostname, error) {
	return store.Hostname{TenantID: tenantID, TunnelID: tunnelID, FQDN: fqdn, Type: typ}, nil
}

// recStore, otomatik acilan tunelin adini kaydeder (depoya platform adi yazilir) ve sonraki hello'larda geri verir.
type recStore struct {
	quotaStore
	rmu   sync.Mutex
	names []store.Hostname
}

func (f *recStore) AddHostname(ctx context.Context, tenantID, tunnelID, fqdn, typ string) (store.Hostname, error) {
	h, _ := f.quotaStore.AddHostname(ctx, tenantID, tunnelID, fqdn, typ)
	f.rmu.Lock()
	f.names = append(f.names, h)
	f.rmu.Unlock()
	return h, nil
}

func (f *recStore) ListHostnamesByClient(context.Context, string) ([]store.Hostname, error) {
	f.rmu.Lock()
	defer f.rmu.Unlock()
	return append([]store.Hostname(nil), f.names...), nil
}

func helloAck(t *testing.T, h *Handler, target string) protocol.HelloAck {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		s := NewSession("ses_x", "cli_x", "laptop", r.RemoteAddr, conn, log)
		s.TenantID = "ten_q"
		if err := h.handshake(r.Context(), s); err != nil {
			t.Errorf("handshake: %v", err)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	b, _ := protocol.Marshal(protocol.Hello{Type: protocol.TypeHello, ClientVersion: "0.4.7", RequestedTarget: target}, protocol.TypeHello)
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ack protocol.HelloAck
	if err := json.Unmarshal(data, &ack); err != nil {
		t.Fatalf("hello_ack: %v %s", err, data)
	}
	return ack
}

// Tek komutla (gecici/otomatik) tunel adi: depoda platform alani, ajana giden adres ozellik aciksa icerik alani.
// Eski istemci hello_ack'te ne gelirse onu basar (istemci degismez).
func TestAgentHelloAutoTunnelNaming(t *testing.T) {
	for _, on := range []bool{false, true} {
		fs := &recStore{}
		h := &Handler{Store: fs, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Entitlements: entitlements.NewService(fs), PlatformDomain: "zorven.app"}
		if on {
			m, err := tenanthost.New("zorven.app", "zorven.dev")
			if err != nil {
				t.Fatal(err)
			}
			h.TenantHosts = m
		}
		ack := helloAck(t, h, "http://127.0.0.1:8080")
		if len(ack.Tunnels) != 1 || len(ack.Tunnels[0].Hostnames) != 1 {
			t.Fatalf("on=%v: tunel adi bekleniyordu: %+v", on, ack.Tunnels)
		}
		shown := ack.Tunnels[0].Hostnames[0]
		fs.rmu.Lock()
		stored := fs.names[0].FQDN
		fs.rmu.Unlock()
		if stored != "laptop-8080--acme.zorven.app" {
			t.Errorf("on=%v: depoda platform adi saklanmali: %s", on, stored)
		}
		wantShown := "laptop-8080--acme.zorven.app"
		if on {
			wantShown = "laptop-8080--acme.zorven.dev"
		}
		if shown != wantShown {
			t.Errorf("on=%v: ajana %s gitmeli, gelen %s", on, wantShown, shown)
		}
	}
}
