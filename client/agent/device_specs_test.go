package agent

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// specsSeen, ajani sahte sunucuya baglar ve ilk device_specs mesajini doner (gelmezse nil).
func specsSeen(t *testing.T, share *bool, ackFeature bool) *protocol.DeviceSpecs {
	t.Helper()
	got := make(chan *protocol.DeviceSpecs, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		if _, _, err := c.Read(ctx); err != nil {
			return
		}
		ack := protocol.HelloAck{Type: protocol.TypeHelloAck, ClientID: "c", SessionID: "s", HeartbeatIntervalS: 30}
		if ackFeature {
			ack.Features = []string{protocol.FeatureDeviceSpecs}
		}
		b, _ := json.Marshal(ack)
		_ = c.Write(ctx, websocket.MessageText, b)
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var m protocol.DeviceSpecs
			if json.Unmarshal(data, &m) == nil && m.Type == protocol.TypeDeviceSpecs {
				got <- &m
				return
			}
		}
	}))
	defer srv.Close()
	a := &Agent{ServerAddr: strings.TrimPrefix(srv.URL, "http://"), Insecure: true, Token: "zrv_live_x", Version: "dev",
		NoNet: true, NoPosture: true, NoAutoUpdate: true, ShareSpecs: share, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = a.Run(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case m := <-got:
		return m
	case <-time.After(1500 * time.Millisecond):
		return nil
	}
}

func TestDeviceSpecsOnlyByChoice(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	yes, no := true, false
	if m := specsSeen(t, nil, true); m != nil {
		t.Fatalf("sorulmadan gonderildi: %+v", m)
	}
	if m := specsSeen(t, &yes, true); m == nil || m.Off || m.CPUThreads < 1 {
		t.Fatalf("acik: %+v", m)
	}
	if m := specsSeen(t, &no, true); m == nil || !m.Off || m.OSName != "" || m.CPUThreads != 0 {
		t.Fatalf("kapali: %+v", m)
	}
	if m := specsSeen(t, &yes, false); m != nil {
		t.Fatalf("eski sunucuya gonderildi: %+v", m)
	}
}
