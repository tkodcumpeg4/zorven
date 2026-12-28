package tunnel

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tkodcumpeg4/zorven/shared/protocol"
)

// startUpload, govdeli bir istek acar ve size baytlik govdeyi akitir.
func startUpload(t *testing.T, a *reqAgent, size int64) (*Exchange, *atomic.Int64, chan error) {
	t.Helper()
	ex, err := a.h.s.SendRequest(context.Background(), protocol.HTTPRequest{TunnelID: "t", Method: "POST", Path: "/", HasBody: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.h.s.FinishExchange(ex.ReqID()) })
	var read atomic.Int64
	done := make(chan error, 1)
	go func() {
		done <- a.h.s.StreamRequestBody(context.Background(), ex.ReqID(), io.NopCloser(&countingReader{n: &read, left: int(size)}))
	}()
	return ex, &read, done
}

// Guncel ajan: 32 MB tavani yok, govdenin tamami ulasir.
func TestLargeRequestBodyNoCap(t *testing.T) {
	a := newReqAgent(t, true)
	size := int64(protocol.MaxBodyBytes) + 24<<20
	_, _, done := startUpload(t, a, size)
	id := a.nextReq(t).ReqID
	a.grant(id, 0)
	var got int64
	for eof := false; !eof; {
		select {
		case f := <-a.frames:
			got += int64(len(f.Payload))
			eof = f.EOF
			if !eof {
				a.grant(id, len(f.Payload)+protocol.StreamFrameCost)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("govde tamamlanmadi: %d/%d", got, size)
		}
	}
	if err := <-done; err != nil || got != size {
		t.Fatalf("hata=%v alinan=%d beklenen=%d", err, got, size)
	}
	if !a.h.s.LargeRequestBodies() {
		t.Fatal("oturum buyuk govdeyi desteklemeli")
	}
}

// Eski ajan (kabul yok): tavan surer.
func TestLargeRequestBodyLegacyCap(t *testing.T) {
	old := reqCreditAckWait
	reqCreditAckWait = 50 * time.Millisecond
	t.Cleanup(func() { reqCreditAckWait = old })
	a := newReqAgent(t, true)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-a.frames:
			case <-stop:
				return
			}
		}
	}()
	_, _, done := startUpload(t, a, int64(protocol.MaxBodyBytes)+8<<20)
	select {
	case err := <-done:
		if !errors.Is(err, ErrBodyTooLarge) {
			t.Fatalf("ErrBodyTooLarge bekleniyordu: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("eski ajanda tavan uygulanmadi")
	}
	if a.h.s.LargeRequestBodies() {
		t.Fatal("eski ajan buyuk govde desteklemiyor sayilmali")
	}
}

// Yerel servis yaniti erken bitirirse (or. 413) kalan buyuk govde okunmaz.
func TestLargeRequestBodyStopsOnEarlyResponse(t *testing.T) {
	a := newReqAgent(t, true)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-a.frames:
			case <-stop:
				return
			}
		}
	}()
	const size = 1 << 30
	_, read, done := startUpload(t, a, size)
	id := a.nextReq(t).ReqID
	a.grant(id, 1<<29)
	a.h.sendCtl(protocol.HTTPResponse{Type: protocol.TypeHTTPResponse, ReqID: id, Status: 413}, protocol.TypeHTTPResponse)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("yukleme durmadi")
	}
	if n := read.Load(); n >= size {
		t.Fatalf("govdenin tamami okundu: %d", n)
	}
}
