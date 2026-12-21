package server

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ghostnet-labs/orchy/internal/model"
)

// What a message can carry. The page makes pictures smaller than the models'
// limit before it sends them.
const (
	fileMost    = 20 << 20
	pictureMost = 3_700_000
	filesMost   = 10
)

// addFile takes a file the person attached, before its message is sent.
func (s *Server) addFile(w http.ResponseWriter, r *http.Request) {
	rm, err := s.Room(r.URL.Query().Get("room"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, fileMost))
	name := filepath.Base(strings.TrimSpace(r.URL.Query().Get("name")))
	kind, _, _ := strings.Cut(http.DetectContentType(data), ";")
	switch {
	case err != nil:
		err = errors.New("a file can be up to 20 MB")
	case len(data) == 0:
		err = errors.New("that file is empty")
	case len(name) > 200 || name == "." || name == "/":
		err = errors.New("that file's name can't be used")
	case strings.HasPrefix(kind, "image/") && model.Shows(kind) && len(data) > pictureMost:
		err = errors.New("that picture is too big")
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f, err := rm.AddFile(r.Context(), name, kind, data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"id": f.Id, "name": f.Name, "type": f.Type, "size": f.Size})
}

// serveFile gives one back. Whatever is in it, a browser may only show it: it
// can't run as a page of orchy's.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	rm, err := s.Room(r.URL.Query().Get("room"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	f, data, err := rm.File(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	kind := "application/octet-stream"
	if model.Shows(f.Type) {
		kind = f.Type
	} else if strings.HasPrefix(f.Type, "text/") {
		kind = "text/plain; charset=utf-8"
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Write(data)
}

// distinct drops repeats, keeping the order.
func distinct(ids []string) (out []string) {
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
