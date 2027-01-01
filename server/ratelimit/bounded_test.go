package ratelimit

import (
	"testing"
	"time"
)

func TestBoundedLimiterCapsKeys(t *testing.T) {
	l := NewBounded(1.0/60, 2, time.Hour, 2)
	defer l.Close()
	if !l.Allow("a") || !l.Allow("a") || l.Allow("a") {
		t.Fatal("kova kapasitesi 2 olmali")
	}
	if !l.Allow("b") || l.Allow("c") || l.Len() != 2 {
		t.Fatalf("tavan doluyken yeni anahtar reddedilmeli: %d", l.Len())
	}
	l.mu.Lock()
	l.buckets["a"].lastSeen = time.Now().Add(-2 * time.Hour)
	l.nextSweep = time.Time{}
	l.mu.Unlock()
	if !l.Allow("c") || l.Len() != 2 {
		t.Fatalf("suresi dolan kova yer acmali: %d", l.Len())
	}
}
