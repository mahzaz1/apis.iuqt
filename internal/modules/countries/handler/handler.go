// Package handler serves the static countries catalog.
package handler

import (
	"net/http"

	"apis.iuqt/data"
)

// Handler serves country dialing metadata for clients (login/register pickers).
type Handler struct{}

// New creates a countries HTTP handler.
func New() *Handler {
	return &Handler{}
}

// RegisterRoutes mounts public country routes.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/countries", h.List)
}

// List returns the embedded countries.json array as-is.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data.CountriesJSON)
}
