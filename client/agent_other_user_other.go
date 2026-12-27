//go:build !linux

package main

// otherUserAgentRunning: Linux disinda surec taramasi yapilmaz; kontrol kanalina erisimin reddedilmesi
// calisan bir servisin isareti sayilir.
func otherUserAgentRunning() bool { return true }
