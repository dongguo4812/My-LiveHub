package lolhex

import (
	"embed"
	"io/fs"
)

//go:embed templates/*.html static/*
var hexWebAssets embed.FS

var (
	hexTemplateAssets = mustHexSubFS("templates")
	hexStaticAssets   = mustHexSubFS("static")
)

func mustHexSubFS(name string) fs.FS {
	assets, err := fs.Sub(hexWebAssets, name)
	if err != nil {
		panic(err)
	}
	return assets
}
