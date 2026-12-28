//go:build !linux && (!darwin || !cgo)

package soak

func RSS() int64 { return 0 }
