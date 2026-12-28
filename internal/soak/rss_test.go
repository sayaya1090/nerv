//go:build linux || (darwin && cgo)

package soak

import "testing"

func TestSelfRSS(t *testing.T) {
	rss := RSS()
	if rss <= 0 {
		t.Fatal("current process RSS missing")
	}
	t.Logf("self_rss_bytes=%d", rss)
}
