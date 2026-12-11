package desk

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Server struct {
	Gateway  *Gateway
	Frontend string
	sessions map[string]string
	mu       sync.Mutex
}

func NewServer(g *Gateway, frontend string) *Server {
	return &Server{Gateway: g, Frontend: frontend, sessions: map[string]string{}}
}
func jsonReply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return failure(422, "invalid_json", "Request JSON is invalid, too large, or has unsupported fields.")
	}
	var tail any
	if e := d.Decode(&tail); e != io.EOF {
		return failure(422, "invalid_json", "Supply one JSON object only.")
	}
	return nil
}
func knownError(e error) error {
	if errors.Is(e, sql.ErrNoRows) {
		return failure(404, "not_found", "Record not found.")
	}
	var f *Fault
	if errors.As(e, &f) {
		return f
	}
	return failure(422, "invalid_operation", e.Error())
}
func (s *Server) safe(next http.Handler, admin bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, e := net.SplitHostPort(host); e == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			writeFault(w, failure(400, "untrusted_host", "Use the loopback workspace address."))
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		if admin && r.Method != "GET" && r.Method != "HEAD" {
			origin := r.Header.Get("Origin")
			if origin != "" && origin != "http://"+r.Host {
				writeFault(w, failure(403, "wrong_origin", "Use this workspace from its own browser origin."))
				return
			}
			cookie, e := r.Cookie("spillway_session")
			s.mu.Lock()
			expected := ""
			if e == nil {
				expected = s.sessions[cookie.Value]
			}
			s.mu.Unlock()
			if expected == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(r.Header.Get("X-Spillway-CSRF"))) != 1 {
				writeFault(w, failure(403, "session_expired", "Reload the workspace session before making changes."))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) providerStatus() any {
	client := http.Client{Timeout: 700 * time.Millisecond}
	base := s.Gateway.Config.Primary
	if i := strings.Index(base, "/primary"); i >= 0 {
		base = base[:i]
	} else {
		base = strings.TrimSuffix(base, "/v1/chat/completions")
	}
	r, e := client.Get(base + "/health")
	if e != nil {
		return map[string]any{"ready": false, "kind": "unavailable", "model": "No local adapter connected"}
	}
	defer r.Body.Close()
	var v map[string]any
	if e = json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&v); e != nil {
		return map[string]any{"ready": false, "kind": "unavailable"}
	}
	return v
}
func (s *Server) Admin() http.Handler {
	mux := http.NewServeMux()
	store := s.Gateway.Store
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, map[string]any{"name": "Spillway", "version": Version, "scope": "local_operator", "provider": s.providerStatus()})
	})
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		sid := ""
		if c, e := r.Cookie("spillway_session"); e == nil {
			sid = c.Value
		}
		token := s.sessions[sid]
		if token == "" {
			sid = randomID("ses_")
			token = randomID("csrf_")
			if len(s.sessions) > 256 {
				for k := range s.sessions {
					delete(s.sessions, k)
					break
				}
			}
			s.sessions[sid] = token
		}
		http.SetCookie(w, &http.Cookie{Name: "spillway_session", Value: sid, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		jsonReply(w, 200, map[string]string{"csrf": token})
	})
	mux.HandleFunc("GET /api/workspace", func(w http.ResponseWriter, r *http.Request) {
		projects, e := store.Projects()
		if e != nil {
			writeFault(w, e)
			return
		}
		receipts, e := store.Receipts(r.URL.Query().Get("project"))
		if e != nil {
			writeFault(w, e)
			return
		}
		audit, e := store.Audits()
		if e != nil {
			writeFault(w, e)
			return
		}
		jsonReply(w, 200, map[string]any{"projects": projects, "requests": receipts, "audit": audit, "provider": s.providerStatus(), "version": Version})
	})
	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name   string `json:"name"`
			Policy Policy `json:"policy"`
		}
		if e := decodeBody(w, r, &b); e != nil {
			writeFault(w, e)
			return
		}
		p, key, e := store.CreateProject(b.Name, b.Policy)
		if e != nil {
			writeFault(w, knownError(e))
			return
		}
		jsonReply(w, 201, map[string]any{"project": p, "key": key, "notice": "Shown once. This key only authorizes the separate client API."})
	})
	mux.HandleFunc("PUT /api/projects/{id}/policy", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Version int    `json:"version"`
			Policy  Policy `json:"policy"`
			Note    string `json:"note"`
			Resume  bool   `json:"resume"`
		}
		if e := decodeBody(w, r, &b); e != nil {
			writeFault(w, e)
			return
		}
		p, e := store.UpdatePolicy(r.PathValue("id"), b.Version, b.Policy, b.Note, b.Resume)
		if e != nil {
			writeFault(w, knownError(e))
			return
		}
		jsonReply(w, 200, p)
	})
	mux.HandleFunc("POST /api/projects/{id}/rotate-key", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Version int    `json:"version"`
			Note    string `json:"note"`
		}
		if e := decodeBody(w, r, &b); e != nil {
			writeFault(w, e)
			return
		}
		p, key, e := store.Rotate(r.PathValue("id"), b.Version, b.Note)
		if e != nil {
			writeFault(w, knownError(e))
			return
		}
		jsonReply(w, 200, map[string]any{"project": p, "key": key, "notice": "Shown once. Earlier keys cannot authorize new client requests."})
	})
	mux.HandleFunc("POST /api/playground", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			ProjectID      string `json:"project_id"`
			Chat           Chat   `json:"chat"`
			Scenario       string `json:"scenario"`
			IdempotencyKey string `json:"idempotency_key"`
			Bypass         bool   `json:"bypass_cache"`
		}
		if e := decodeBody(w, r, &b); e != nil {
			writeFault(w, e)
			return
		}
		p, e := store.Project(b.ProjectID)
		if e != nil {
			writeFault(w, knownError(e))
			return
		}
		s.Gateway.Stream(w, r, p, b.Chat, b.IdempotencyKey, b.Scenario, b.Bypass)
	})
	mux.HandleFunc("GET /api/requests/{id}", func(w http.ResponseWriter, r *http.Request) {
		receipt, e := store.Receipt(r.PathValue("id"))
		if e != nil {
			writeFault(w, knownError(e))
			return
		}
		jsonReply(w, 200, receipt)
	})
	mux.HandleFunc("GET /api/requests/{id}/evidence", func(w http.ResponseWriter, r *http.Request) {
		receipt, e := store.Receipt(r.PathValue("id"))
		if e != nil {
			writeFault(w, knownError(e))
			return
		}
		receipt.Answer = ""
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"spillway-%s-evidence.json\"", receipt.ID))
		jsonReply(w, 200, map[string]any{"receipt": receipt, "privacy": "Prompt bodies, response text and authorization keys are excluded from this export.", "accounting": "Quota units are local controls, not an upstream currency invoice."})
	})
	if _, e := os.Stat(filepath.Join(s.Frontend, "index.html")); e == nil {
		mux.Handle("/", http.FileServer(http.Dir(s.Frontend)))
	}
	return s.safe(mux, true)
}
func (s *Server) ClientAPI() http.Handler {
	mux := http.NewServeMux()
	auth := func(w http.ResponseWriter, r *http.Request) (Project, bool) {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			writeFault(w, failure(401, "invalid_key", "A project Bearer key is required."))
			return Project{}, false
		}
		p, e := s.Gateway.Store.Authenticate(strings.TrimPrefix(h, "Bearer "))
		if e != nil {
			writeFault(w, failure(401, "invalid_key", "Project key is invalid or revoked."))
			return Project{}, false
		}
		return p, true
	}
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth(w, r)
		if !ok {
			return
		}
		var c Chat
		if e := decodeBody(w, r, &c); e != nil {
			writeFault(w, e)
			return
		}
		s.Gateway.Stream(w, r, p, c, r.Header.Get("Idempotency-Key"), "healthy", r.Header.Get("X-Spillway-Cache") == "bypass")
	})
	mux.HandleFunc("GET /v1/requests/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth(w, r)
		if !ok {
			return
		}
		receipt, e := s.Gateway.Store.Receipt(r.PathValue("id"))
		if e != nil || receipt.ProjectID != p.ID {
			writeFault(w, failure(404, "not_found", "Request not found."))
			return
		}
		jsonReply(w, 200, receipt)
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth(w, r); !ok {
			return
		}
		jsonReply(w, 200, map[string]any{"object": "list", "data": []any{map[string]string{"id": "local-qwen", "object": "model", "owned_by": "local-adapter"}}})
	})
	return s.safe(mux, false)
}
