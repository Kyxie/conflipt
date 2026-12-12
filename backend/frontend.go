package main

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:web
var webFiles embed.FS

func mountFrontend(mux *http.ServeMux) {
	files, err := fs.Sub(webFiles, "web")
	if err != nil {
		return
	}
	if _, err := fs.Stat(files, "index.html"); err != nil {
		return
	}
	server := http.FileServerFS(files)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path == "/" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		server.ServeHTTP(w, r)
	})
}
