package main

import (
	"embed"
	"io/fs"
)

//go:embed console
var embeddedConsoleRaw embed.FS

func embeddedConsoleFS() fs.FS {
	sub, err := fs.Sub(embeddedConsoleRaw, "console")
	if err != nil {
		return nil
	}
	info, err := fs.Stat(sub, "index.html")
	if err != nil || info.IsDir() {
		return nil
	}
	return sub
}
