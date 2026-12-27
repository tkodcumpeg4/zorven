//go:build windows

package main

import "os"

func reexecSignalForTest() os.Signal { return os.Interrupt }
