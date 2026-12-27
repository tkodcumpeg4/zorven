//go:build !windows

package localctl

import (
	"errors"
	"fmt"
	"net"
	"os"
	"time"
)

func dial(ep Endpoint, timeout time.Duration) (net.Conn, error) {
	c, err := net.DialTimeout("unix", ep.Path, timeout)
	if err != nil && errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("%w: %v", ErrAccessDenied, err)
	}
	return c, err
}

// present: uc nokta (soket dosyasi) var mi. Dizine erisim yoksa (servis root olarak calisiyor, /run/zorven 0700)
// "yok" DENMEZ: eskiden bu durum yok sayiliyor, siradan kullanici `zorven` yazinca calisan servisi goremeyip
// ikinci bir ajan baslatiyordu. Erisim hatasi "var" sayilir; ardindan dial ErrAccessDenied doner.
func present(ep Endpoint) bool {
	_, err := os.Stat(ep.Path)
	return err == nil || errors.Is(err, os.ErrPermission)
}

func absent(err error) bool { return errors.Is(err, os.ErrNotExist) }
