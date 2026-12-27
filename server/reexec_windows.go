//go:build windows

package main

import (
	"errors"
	"os"
)

// Windows'ta surec yerinde degistirilemez (exec yok) ve SIGUSR2 yoktur: yerinde guncelleme kapali.
func platformExec(string, []string, []string) error {
	return errors.New("bu isletim sisteminde desteklenmiyor")
}

func notifyReexecSignal(chan<- os.Signal) bool { return false }
