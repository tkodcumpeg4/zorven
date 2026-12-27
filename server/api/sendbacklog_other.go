//go:build !linux

package api

import "net"

func setNotsentLowat(*net.TCPConn, int) bool { return false }
