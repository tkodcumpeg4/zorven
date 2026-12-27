package main

import (
	"bytes"
	"strings"
	"testing"
)

// --help ciktisi ortamdaki gizli degerleri (bayrak varsayilani olarak) asla gostermemeli.
func TestHelpOrtamGizlileriniGostermez(t *testing.T) {
	sahte := map[string]string{
		"ZORVEN_DB_DSN":                  "postgres://u:SAHTE-DSN-PAROLA@h/db",
		"ZORVEN_ADMIN_KEY":               "SAHTE-ADMIN-ANAHTAR",
		"ZORVEN_SESSION_SECRET":          "SAHTE-OTURUM-GIZLI",
		"BETTER_AUTH_SECRET":             "SAHTE-BA-GIZLI",
		"ZORVEN_SECRET_KEY":              "SAHTE-SECRET-KEY",
		"ZORVEN_GITHUB_CLIENT_SECRET":    "SAHTE-GH-GIZLI",
		"ZORVEN_CAPTCHA_PLATFORM_SECRET": "SAHTE-CAPTCHA",
		"ZORVEN_SMTP_PASSWORD":           "SAHTE-SMTP-PAROLA",
	}
	for k, v := range sahte {
		t.Setenv(k, v)
	}
	for _, args := range [][]string{{"--help"}, {"serve", "--help"}} {
		root := newRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		for k, v := range sahte {
			if strings.Contains(out.String(), v) {
				t.Errorf("%v: --help ciktisinda %s degeri var", args, k)
			}
		}
	}
}
