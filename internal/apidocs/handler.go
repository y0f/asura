package apidocs

import (
	"io/fs"
	"net/http"
	"strings"
	"sync"

	"github.com/y0f/asura/v4/docs"
)

const pagePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; "

var rendered = sync.OnceValues(renderServerFiles)

// Page serves the API reference. frameAncestors is the server's framing policy.
func Page(frameAncestors string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", pagePolicy+frameAncestors)
		serve(w, "text/html; charset=utf-8", func(f serverFiles) []byte { return f.page })
	}
}

// Document serves the OpenAPI document.
func Document(w http.ResponseWriter, _ *http.Request) {
	serve(w, "application/json", func(f serverFiles) []byte { return f.document })
}

func serve(w http.ResponseWriter, contentType string, pick func(serverFiles) []byte) {
	files, err := rendered()
	if err != nil {
		http.Error(w, "the API reference could not be rendered", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(pick(files))
}

// Assets serves the stylesheets, script and fonts of the page. Directories
// are not listed.
func Assets() http.Handler {
	assets, err := fs.Sub(docs.Assets, "assets")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		files.ServeHTTP(w, r)
	})
}
