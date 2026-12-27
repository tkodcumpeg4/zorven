package main

import (
	"os"
	"strings"

	"golang.org/x/term"
)

// Acik surum: Zorven Apps komutlari (deploy/apps) ticari katmandir. Ozel depodaki
// apps_cmds.go'dan yalniz kucuk yardimcilar acikta kalir: "tablo hucresi bossa tire"
// (statuscmd.go) ve etkilesimli terminal denetimi (main.go, calisan istemci menusu).
func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func isTTY() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}
