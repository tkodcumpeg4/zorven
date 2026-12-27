package main

// Baslatma adimi: gunlukcu ve depo (bkz. docs/mimari-baslatma.md).

import (
	"os"

	"github.com/tkodcumpeg4/zorven/server/obs"
)

// wireStore, gunlukcuyu, gizli anahtar ortamini ve deposunu (Postgres) acar. Baslatmanin ilk adimidir; depo kapanista EN SON kapanir (ilk onExit).
func (app *serverDeps) wireStore() error {
	app.log = newLogger()
	// Y8: dolu ama gecersiz ZORVEN_SECRET_KEY baslangicta durdurur (once sessizce
	// "tanimsiz" sayilip sirlar duz metin saklaniyordu).
	if err := normalizeSecretKeyEnv(os.Getenv, os.Setenv); err != nil {
		return err
	}
	logMemoryLimit(app.log)
	obs.SetBuildInfo(buildVersion)
	var err error
	app.st, err = openStore(app.cmd.Context())
	if err != nil {
		return err
	}
	app.onExit(func() { app.st.Close() })
	return nil
}
