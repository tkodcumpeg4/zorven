//go:build !windows

package localctl

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Soketin dizinine erisim yoksa uc nokta "var" sayilmali ve cagri ErrAccessDenied donmeli
// (root servisi + siradan kullanici durumu).
func TestPresentTreatsPermissionDeniedAsPresent(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root icin izin hatasi olusmaz")
	}
	dir := filepath.Join(t.TempDir(), "kapali")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ep := Endpoint{Path: filepath.Join(dir, "ctl.sock"), Service: true}
	if present(ep) {
		t.Fatal("soket yokken var sayildi")
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if !present(ep) {
		t.Fatal("erisim reddedilen dizin yok sayildi")
	}
	if _, err := Call(ep, Request{Op: "status"}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("ErrAccessDenied bekleniyordu: %v", err)
	}
}
