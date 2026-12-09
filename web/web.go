// Package web embeds the dashboard so Nodex ships as a single binary.
//
// The built dashboard (web/dist) isn't committed: run `npm run build` in
// web/ui before `go build` to include it. Release binaries always include
// it. Without it, Nodex serves a short page explaining how to build it.
package web

import (
	"embed"
	"io/fs"
)

// all: so the directory's .gitkeep counts and an unbuilt checkout still compiles.
//
//go:embed all:dist
var dist embed.FS

//go:embed fallback
var fallback embed.FS

// FS returns the built dashboard, or the fallback page if the dashboard
// hasn't been built.
func FS() fs.FS {
	if Built() {
		return sub(dist, "dist")
	}
	return sub(fallback, "fallback")
}

// Built reports whether the real dashboard was embedded.
func Built() bool {
	_, err := fs.Stat(dist, "dist/index.html")
	return err == nil
}

func sub(f fs.FS, dir string) fs.FS {
	s, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return s
}
