package desk

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ProtocolFixture is an explicitly synthetic HTTP/SSE exerciser, never model inference.
func ProtocolFixture() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, map[string]any{"ready": true, "kind": "protocol_fixture", "model": "Protocol exerciser · not AI inference"})
	})
	handler := func(w http.ResponseWriter, r *http.Request) {
		var c Chat
		if json.NewDecoder(r.Body).Decode(&c) != nil {
			http.Error(w, "Invalid fixture input", 400)
			return
		}
		scenario := "healthy"
		if strings.HasPrefix(r.URL.Path, "/primary/") {
			scenario = r.Header.Get("X-Spillway-Drill")
		}
		if scenario == "unavailable" {
			http.Error(w, "Explicit local HTTP 503 drill", 503)
			return
		}
		if scenario == "slow" {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
		if r.Header.Get("X-Fixture-Usage-Violation") == "1" {
			c.MaxTokens = 100000
		}
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		parts := []string{"Protocol ", "fixture ", "response. ", "This is ", "not model ", "inference."}
		if c.MaxTokens < len(parts) {
			parts = parts[:c.MaxTokens]
		}
		for i, part := range parts {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(35 * time.Millisecond):
			}
			fmt.Fprintf(w, "data: %s\n\n", encoded(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": part}, "finish_reason": nil}}}))
			f.Flush()
			if scenario == "interrupt" && i == 1 {
				return
			}
		}
		fmt.Fprintf(w, "data: %s\n\n", encoded(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{}, "finish_reason": "stop"}}}))
		if scenario != "missing_usage" {
			fmt.Fprintf(w, "data: %s\n\n", encoded(map[string]any{"choices": []any{}, "usage": map[string]int{"prompt_tokens": 12, "completion_tokens": len(parts), "total_tokens": 12 + len(parts)}}))
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		f.Flush()
	}
	mux.HandleFunc("POST /v1/chat/completions", handler)
	mux.HandleFunc("POST /primary/v1/chat/completions", handler)
	return mux
}
