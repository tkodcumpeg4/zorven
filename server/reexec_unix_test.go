//go:build !windows

package main

import (
	"os"
	"syscall"
)

func reexecSignalForTest() os.Signal { return syscall.SIGUSR2 }
