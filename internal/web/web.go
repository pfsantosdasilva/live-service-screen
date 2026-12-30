// Package web serves the pages that show the current slide. Everything they
// load is embedded in the binary; they make no request to another site.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"time"
)

// pagePolicy allows a page to load only what this server serves.
const pagePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; " +
	"img-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

//go:embed static
var static embed.FS

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".png":  "image/png",

	".webmanifest": "application/manifest+json",
}

type file struct {
	body        []byte
	contentType string
	etag        string
}

var pages, assets = withLogin(load("static")), load("static/assets")

// withLogin puts the one login form into the pages that ask for it.
func withLogin(files map[string]file) map[string]file {
	form, err := static.ReadFile("static/partials/login.html")
	if err != nil {
		panic(err)
	}
	for name, f := range files {
		files[name] = newFile(name, bytes.Replace(f.body, []byte("<!--login-->\n"), form, 1))
	}
	return files
}

// load reads the files of one embedded directory. A failure is a broken build,
// which any test or start of the program shows at once.
func load(dir string) map[string]file {
	entries, err := fs.ReadDir(static, dir)
	if err != nil {
		panic(err)
	}
	files := make(map[string]file, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		body, err := static.ReadFile(path.Join(dir, e.Name()))
		if err != nil {
			panic(err)
		}
		files[e.Name()] = newFile(e.Name(), body)
	}
	return files
}

func newFile(name string, body []byte) file {
	sum := sha256.Sum256(body)
	return file{
		body: body, contentType: contentTypes[path.Ext(name)],
		etag: `"` + hex.EncodeToString(sum[:16]) + `"`,
	}
}

// Page serves one of the pages. It panics if there is no page of that name.
func Page(name string) http.HandlerFunc {
	f, ok := pages[name]
	if !ok {
		panic("web: no page " + name)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", pagePolicy)
		serve(w, r, f)
	}
}

// Redirect sends the browser to where a page lives now. It is temporary and
// not cached, so that the address can change again.
func Redirect(to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.Redirect(w, r, to, http.StatusFound)
	}
}

// Asset serves the file named by the {file} part of the route.
func Asset(notFound http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Only a lookup by exact name: no path ever reaches a file system.
		f, ok := assets[r.PathValue("file")]
		if !ok {
			notFound(w, r)
			return
		}
		serve(w, r, f)
	}
}

// serve makes the browser ask each time, so that a new deploy is picked up at
// once, and answers 304 while the content is the same.
func serve(w http.ResponseWriter, r *http.Request, f file) {
	h := w.Header()
	h.Set("Content-Type", f.contentType)
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", f.etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
}
