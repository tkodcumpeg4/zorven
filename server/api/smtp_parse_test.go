package api

// fakeSMTP'ye ulasan son iletiyi cozen test yardimcilari.

import (
	"io"
	"mime"
	"mime/multipart"
	netmail "net/mail"
	"strings"
	"testing"
)

// parsedMail, fakeSMTP'nin yakaladigi bir mesajin ayristirilmis hali.
type parsedMail struct {
	subject, text, html string
}

func parseSMTPData(t *testing.T, raw string) parsedMail {
	t.Helper()
	msg, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("mesaj ayristirilamadi: %v\n%s", err, raw)
	}
	subj, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("konu cozulemedi: %v", err)
	}
	out := parsedMail{subject: subj}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("content-type: %v", err)
	}
	if strings.HasPrefix(mt, "multipart/") {
		mr := multipart.NewReader(msg.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("parca okunamadi: %v", err)
			}
			b, _ := io.ReadAll(p)
			switch ct, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type")); ct {
			case "text/plain":
				out.text = string(b)
			case "text/html":
				out.html = string(b)
			}
		}
	} else {
		b, _ := io.ReadAll(msg.Body)
		out.text = string(b)
	}
	return out
}

func (f *fakeSMTP) lastMessage(t *testing.T) parsedMail {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.data) == 0 {
		t.Fatal("SMTP'ye hic mesaj ulasmadi")
	}
	return parseSMTPData(t, f.data[len(f.data)-1])
}
