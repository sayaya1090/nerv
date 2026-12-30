// Command nerv-plugin-check checks the shape of an external plugin manifest on stdin.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func check(input io.Reader, output io.Writer) error {
	raw, err := io.ReadAll(io.LimitReader(input, pluginmanifest.MaxManifest+1))
	if err != nil {
		return errors.New("manifest_read_failed")
	}
	m, err := pluginmanifest.Parse(raw)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "PASS manifest %s@%s sdk=%s signature=unchecked artifact=unchecked\n", m.ID, m.Version, m.SDK)
	return err
}

func main() {
	if err := check(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
