package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
)

// static/ holds the hand-written CSS and the web fonts (static/fonts, with
// their OFL license). tokens.css is a copy of docs/design/tokens.css (a test
// keeps them equal).
//
//go:embed static
var staticFS embed.FS

// assets knows a short content hash of every static file, so pages can link
// /static/app.css?v=<hash>: browsers cache it for good and still get each
// new version.
type assets struct {
	version map[string]string // file name -> hash
}

func newAssets() (*assets, error) {
	a := &assets{version: map[string]string{}}
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		a.version[strings.TrimPrefix(p, "static/")] = hex.EncodeToString(sum[:4])
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("hash static files: %w", err)
	}
	return a, nil
}

// url returns the versioned URL of a file in static/. An unknown file is a
// bug in a template, so it is an error.
func (a *assets) url(name string) (string, error) {
	v, ok := a.version[name]
	if !ok {
		return "", fmt.Errorf("unknown static file %q", name)
	}
	return "/static/" + name + "?v=" + v, nil
}

// staticHandler serves static/. A request with ?v= (see assets.url) can be
// cached for a year; one without it, for 5 minutes.
func staticHandler() http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err) // unreachable: the directory is embedded
	}
	files := http.StripPrefix("/static/", http.FileServerFS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r) // no directory listings
			return
		}
		// The mime package has no built-in type for .woff2 and the distroless
		// image has no /etc/mime.types, so it would fall back to sniffing.
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			w.Header().Set("Content-Type", "font/woff2")
		}
		if r.URL.Query().Get("v") != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
		files.ServeHTTP(w, r)
	})
}
