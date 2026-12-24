// Package api serves the JSON API and the embedded frontend.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/irt21/dougie-kube/internal/apps"
	"github.com/irt21/dougie-kube/internal/auth"
	"github.com/irt21/dougie-kube/internal/catalog"
)

const (
	maxBody      = 2 << 20
	writeTimeout = 2 * time.Minute // longer than apps.Service.SetupTimeout
)

type Server struct {
	Apps    *apps.Service
	Catalog *catalog.Store
	Auth    *auth.Auth
	Hub     *Hub
	Static  fs.FS
}

func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	handle := func(pattern string, h func(w http.ResponseWriter, r *http.Request) (any, error)) {
		api.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				// Finish what was started even if the browser goes away, so that
				// closing the tab cannot leave an install half done.
				ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), writeTimeout)
				defer cancel()
				r = r.WithContext(ctx)
			}
			body, err := h(w, r)
			if err != nil {
				writeError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, body)
		})
	}
	ok := map[string]bool{"ok": true}

	handle("GET /api/apps", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		list, err := s.Apps.List(r.Context())
		return list, err
	})
	handle("GET /api/catalog", func(http.ResponseWriter, *http.Request) (any, error) {
		_, revision, problem := s.Catalog.List()
		return map[string]string{"revision": revision, "problem": problem}, nil
	})
	handle("GET /api/apps/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return s.Apps.Get(r.Context(), r.PathValue("id"))
	})
	handle("POST /api/apps/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var req struct {
			Values *apps.Values `json:"values"`
		}
		if err := readJSON(w, r, &req); err != nil {
			return nil, err
		}
		return ok, s.Apps.Install(r.Context(), r.PathValue("id"), req.Values)
	})
	handle("DELETE /api/apps/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return ok, s.Apps.Uninstall(r.Context(), r.PathValue("id"))
	})
	handle("DELETE /api/apps/{id}/data", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return ok, s.Apps.DeleteData(r.Context(), r.PathValue("id"))
	})
	handle("POST /api/apps/{id}/reconcile", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return ok, s.Apps.Reconcile(r.Context(), r.PathValue("id"))
	})
	handle("GET /api/apps/{id}/values", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return s.values(r)
	})
	handle("PUT /api/apps/{id}/values", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var v apps.Values
		if err := readJSON(w, r, &v); err != nil {
			return nil, err
		}
		if err := s.Apps.SetValues(r.Context(), r.PathValue("id"), v); err != nil {
			return nil, err
		}
		return s.values(r)
	})
	api.HandleFunc("GET /api/events", s.Hub.serve)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") })
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Password string `json:"password"`
		}
		err := readJSON(w, r, &req)
		if err == nil {
			err = s.Auth.Login(w, r, req.Password)
		}
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, ok)
	})
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		s.Auth.Logout(w, r)
		writeJSON(w, http.StatusOK, ok)
	})
	mux.Handle("/api/", s.requireLogin(api))
	mux.HandleFunc("/", s.static)
	return headers(http.NewCrossOriginProtection().Handler(mux))
}

func (s *Server) values(r *http.Request) (any, error) {
	id := r.PathValue("id")
	v, err := s.Apps.GetValues(r.Context(), id)
	if err != nil {
		return nil, err
	}
	entry, _ := s.Catalog.Get(id)
	return struct {
		apps.Values
		Defaults string `json:"defaults"`
	}{v, entry.Defaults}, nil
}

func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		valid, err := s.Auth.Valid(r)
		if err != nil {
			writeError(w, r, err)
			return
		}
		if !valid {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Log in first"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// static serves the frontend; unknown paths get index.html for client routing.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if info, err := fs.Stat(s.Static, name); name == "" || err != nil || info.IsDir() {
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, s.Static, "index.html")
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, s.Static, name)
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// CodeMirror injects its styles at runtime; app icons come from the web.
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

var errBadRequest = errors.New("bad request")

func readJSON(w http.ResponseWriter, r *http.Request, into any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(into); err != nil {
		return fmt.Errorf("%w: %v", errBadRequest, err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	code := http.StatusInternalServerError
	msg := err.Error()
	switch {
	case errors.Is(err, apps.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, apps.ErrConflict):
		code, msg = http.StatusConflict, strings.TrimPrefix(msg, apps.ErrConflict.Error()+": ")
	case errors.Is(err, apps.ErrInvalid):
		code, msg = http.StatusUnprocessableEntity, strings.TrimPrefix(msg, apps.ErrInvalid.Error()+": ")
	case errors.Is(err, errBadRequest):
		code = http.StatusBadRequest
	case errors.Is(err, auth.ErrBadPassword):
		code = http.StatusUnauthorized
	case errors.Is(err, auth.ErrTooMany):
		code = http.StatusTooManyRequests
	default:
		slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	writeJSON(w, code, map[string]string{"error": strings.ToUpper(msg[:1]) + msg[1:]})
}

// eventsMaxAge ends event streams regularly; browsers reconnect on their own,
// which rechecks the session.
const eventsMaxAge = 30 * time.Minute
