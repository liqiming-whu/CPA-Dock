//go:build shipped

package main

import (
	"embed"
	"io/fs"
)

//go:embed build/payload/manifest.json build/payload/core.bin build/payload/panel.bin
var shipped embed.FS

func init() {
	var err error
	bundle, err = fs.Sub(shipped, "build/payload")
	if err != nil {
		panic(err)
	}
}
