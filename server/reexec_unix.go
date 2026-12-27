//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

func platformExec(path string, args, env []string) error { return syscall.Exec(path, args, env) }

// notifyReexecSignal, yerinde guncelleme sinyalini (SIGUSR2) kanala baglar. SIGHUP sertifika yenilemesinde kullanilir.
func notifyReexecSignal(ch chan<- os.Signal) bool {
	signal.Notify(ch, syscall.SIGUSR2)
	return true
}
