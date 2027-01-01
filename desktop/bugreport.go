package main

// Arayuzden hata bildirimi. Gonderim, dogrulama ve maskeleme CLI ile ortaktir
// (client/bugreport); hata metinleri client/i18n'den etkin dilde gelir.

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/tkodcumpeg4/zorven/client/bugreport"
)

// BugResult, gonderim sonucu: basarida ID, aksi halde Error (ve varsa alan).
type BugResult struct {
	ID    string `json:"id"`
	Error string `json:"error"`
	Field string `json:"field"` // "title" | "description" | "email" | ""
}

// BugDiagnostics, kullaniciya gosterilip onayla eklenecek tani metnini doner.
func (a *App) BugDiagnostics() string {
	a.mu.Lock()
	server := a.cfg.ServerAddr
	st := a.status
	svc := a.svc
	a.mu.Unlock()
	state := "embedded agent: " + string(st.State)
	if svc.Found {
		kind := "CLI agent running in the foreground"
		if svc.Service {
			kind = "running as a service"
		}
		state = kind + " (version " + svc.Version + ")"
	}
	return bugreport.Diagnostics(bugreport.Info{
		App: "desktop", Version: version, Agent: state, Server: server,
		LogPath: filepath.Join(logDir(), logFileName),
	})
}

// SendBugReport, formu gonderir. diagnostics, kullanicinin onizlemede gordugu
// metindir (bos = ekleme).
func (a *App) SendBugReport(title, description, email, diagnostics string) BugResult {
	cfg := a.cfgCopy()
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	id, err := bugreport.Send(ctx, bugreport.Target{Server: cfg.ServerAddr, CACertPath: cfg.CACertPath}, bugreport.Report{
		Title: title, Description: description, Email: email,
		Source: "desktop", Version: version, Page: "desktop", Diagnostics: diagnostics,
	})
	if err != nil {
		res := BugResult{Error: err.Error()}
		var fe *bugreport.FieldError
		if errors.As(err, &fe) {
			res.Field = fe.Field
		}
		return res
	}
	return BugResult{ID: id}
}
