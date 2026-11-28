//go:build !unix

package app

func withExclusiveFileLock(_ string, fn func() error) error {
	return fn()
}
