package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/server/store"
)

// rawCreateStore, tunCreateStore'a tur degisikligi ve rezerve port yuzeyini ekler.
type rawCreateStore struct {
	*tunCreateStore
	portErr error
}

func (f *rawCreateStore) UpdateTunnel(_ context.Context, _, id string, p store.TunnelPatch) (store.Tunnel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tunnels[id]
	if !ok {
		return store.Tunnel{}, store.ErrNotFound
	}
	t.Proto, t.Exposure = *p.Proto, *p.Exposure
	f.tunnels[id] = t
	return t, nil
}
func (f *rawCreateStore) ListReservedPortTunnels(context.Context) ([]store.Tunnel, error) {
	return nil, f.portErr
}
func (f *rawCreateStore) ListReleasedPorts(context.Context, time.Time) ([]store.PortAddr, error) {
	return nil, nil
}
func (f *rawCreateStore) SetTunnelAddr(context.Context, string, string, string, int) error {
	return nil
}

func newRawEnv(t *testing.T) (*tunCreateEnv, *rawCreateStore) {
	e := newTunCreateEnv(t)
	st := &rawCreateStore{tunCreateStore: e.st}
	e.s.Store = st
	return e, st
}

func TestCreateRawTunnel(t *testing.T) {
	for _, tc := range []struct {
		name, body, proto, exposure string
		port                        bool
	}{
		{"tcp varsayilan port", `{"name":"mc","client_id":"cli_1","target":"localhost:25565","proto":"tcp"}`, "tcp", "port", true},
		{"udp", `{"name":"mc","client_id":"cli_1","target":"localhost:19132","proto":"udp","exposure":"port"}`, "udp", "port", true},
		{"tcp sni", `{"name":"db","client_id":"cli_1","target":"localhost:5432","proto":"tcp","exposure":"sni"}`, "tcp", "sni", false},
		{"http degismedi", tunBody, "http", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := newRawEnv(t)
			w := e.post(tc.body)
			if w.Code != http.StatusCreated {
				t.Fatalf("201 bekleniyordu: %d %s", w.Code, w.Body.String())
			}
			var got store.Tunnel
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Proto != tc.proto || (tc.exposure != "" && got.Exposure != tc.exposure) || (got.PublicPort > 0) != tc.port {
				t.Fatalf("beklenmeyen tunel: %+v", got)
			}
			if len(got.Hostnames) != 1 {
				t.Fatalf("tunel adini tasimali: %+v", got.Hostnames)
			}
		})
	}
}

func TestCreateRawTunnelRejectsBadInput(t *testing.T) {
	for name, body := range map[string]string{
		"udp sni":         `{"name":"a","client_id":"cli_1","target":"localhost:1","proto":"udp","exposure":"sni"}`,
		"sni alan adsiz":  `{"name":"a","client_id":"cli_1","target":"localhost:1","proto":"tcp","exposure":"sni","no_domain":true}`,
		"tcp http hedefi": `{"name":"a","client_id":"cli_1","target":"http://localhost","proto":"tcp"}`,
		"http ham hedef":  `{"name":"a","client_id":"cli_1","target":"localhost:80"}`,
		"tur bilinmiyor":  `{"name":"a","client_id":"cli_1","target":"localhost:80","proto":"sctp"}`,
	} {
		e, _ := newRawEnv(t)
		if w := e.post(body); w.Code != http.StatusUnprocessableEntity || e.st.tunnelCount() != 0 {
			t.Errorf("%s: 422 ve tunelsiz bekleniyordu: %d %s", name, w.Code, w.Body.String())
		}
	}
}

// Port alinamazsa portsuz tunel birakilmaz.
func TestCreateRawTunnelRollsBackWithoutPort(t *testing.T) {
	e, st := newRawEnv(t)
	st.portErr = errors.New("havuz okunamadi")
	w := e.post(`{"name":"mc","client_id":"cli_1","target":"localhost:25565","proto":"tcp"}`)
	if w.Code != http.StatusServiceUnavailable || errCode(t, w) != "port_unavailable" {
		t.Fatalf("503 port_unavailable bekleniyordu: %d %s", w.Code, w.Body.String())
	}
	if e.st.tunnelCount() != 0 || *e.changed != 0 || !e.noEvent() {
		t.Fatal("tunel geri alinmali, olay yayilmamali")
	}
}
