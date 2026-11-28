//go:build !unix

package jsonl

func withExclusiveFileLock(_ string, fn func() error) error {
	return fn()
}
