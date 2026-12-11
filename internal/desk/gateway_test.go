package desk

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type harness struct {
	store                   *Store
	gateway                 *Gateway
	app                     *Server
	admin, client, provider *httptest.Server
	project                 Project
	key                     string
}

func setup(t *testing.T, policy Policy) *harness {
	t.Helper()
	s := testStore(t)
	p, key := project(t, s, policy)
	provider := httptest.NewServer(ProtocolFixture())
	t.Cleanup(provider.Close)
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	t.Cleanup(func() { tp.Shutdown(context.Background()) })
	g := NewGateway(s, Config{Primary: provider.URL + "/primary/v1/chat/completions", Fallback: provider.URL + "/v1/chat/completions", ProviderKind: "protocol_fixture", FirstContentTimeout: 3 * time.Second}, tp.Tracer("spillway-test"))
	app := NewServer(g, "")
	admin := httptest.NewServer(app.Admin())
	client := httptest.NewServer(app.ClientAPI())
	t.Cleanup(admin.Close)
	t.Cleanup(client.Close)
	return &harness{s, g, app, admin, client, provider, p, key}
}
func (h *harness) stream(t *testing.T, c Chat, idem, scenario string, bypass bool) (Receipt, string, *http.Response) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/playground", nil)
	h.gateway.Stream(w, r, h.project, c, idem, scenario, bypass)
	resp := w.Result()
	id := resp.Header.Get("X-Spillway-Request-ID")
	var receipt Receipt
	if id != "" {
		var e error
		receipt, e = h.store.Receipt(id)
		if e != nil {
			t.Fatal(e)
		}
	}
	return receipt, w.Body.String(), resp
}
func TestActualHTTPStreamUsageAndTraceReceipt(t *testing.T) {
	h := setup(t, DefaultPolicy())
	r, body, response := h.stream(t, chat(), "", "healthy", false)
	if response.StatusCode != 200 || r.State != "completed" || r.Accounted != 18 || r.Held != 0 || !strings.Contains(body, "[DONE]") || !strings.Contains(body, "fixture") || len(r.Attempts) != 1 || !r.Attempts[0].UsageKnown {
		t.Fatalf("receipt=%#v body=%s", r, body)
	}
	if len(r.TraceID) != 32 || len(r.Spans) < 3 || r.Spans[0].SpanID == "" {
		t.Fatal("actual trace identifiers missing")
	}
}
func TestFallbackOnlyBeforeContentAndAccountsFailedAttempt(t *testing.T) {
	h := setup(t, DefaultPolicy())
	r, body, _ := h.stream(t, chat(), "", "unavailable", true)
	if r.State != "completed" || len(r.Attempts) != 2 || r.Attempts[0].HTTPStatus != 503 || r.Attempts[0].Accounted != chat().Units() || r.Accounted != chat().Units()+18 || !strings.Contains(body, "fixture") {
		t.Fatalf("receipt %#v", r)
	}
}
func TestPostContentDisconnectNeverFallsBackOrCaches(t *testing.T) {
	h := setup(t, DefaultPolicy())
	r, body, _ := h.stream(t, chat(), "", "interrupt", true)
	if r.State != "interrupted" || len(r.Attempts) != 1 || r.Accounted != chat().Units() || !strings.Contains(body, "interrupted") {
		t.Fatalf("receipt %#v", r)
	}
	var cacheable int
	h.store.DB.QueryRow("SELECT cacheable FROM requests WHERE id=?", r.ID).Scan(&cacheable)
	if cacheable != 0 {
		t.Fatal("partial response cached")
	}
}
func TestMissingUsageConsumesWholeReservation(t *testing.T) {
	h := setup(t, DefaultPolicy())
	r, _, _ := h.stream(t, chat(), "", "missing_usage", true)
	if r.State != "completed" || r.Accounted != chat().Units() || r.Attempts[0].UsageKnown {
		t.Fatalf("receipt %#v", r)
	}
}
func TestFallbackCannotStartWithoutASecondReservation(t *testing.T) {
	policy := DefaultPolicy()
	policy.DailyUnits = chat().Units()
	h := setup(t, policy)
	r, body, _ := h.stream(t, chat(), "", "unavailable", true)
	if len(r.Attempts) != 1 || r.State != "failed" || r.Accounted != chat().Units() || !strings.Contains(body, "No quota remains") {
		t.Fatalf("receipt %#v body=%s", r, body)
	}
}
func TestProjectCacheIsolatedAndPolicyChangeInvalidatesIt(t *testing.T) {
	h := setup(t, DefaultPolicy())
	first, _, _ := h.stream(t, chat(), "", "healthy", false)
	second, _, resp := h.stream(t, chat(), "", "healthy", false)
	if resp.Header.Get("X-Spillway-Cache") != "hit" || second.CacheFrom != first.ID || second.Accounted != 0 {
		t.Fatal("expected project-scoped cache hit")
	}
	other, _ := project(t, h.store, DefaultPolicy())
	h.project = other
	third, _, _ := h.stream(t, chat(), "", "healthy", false)
	if third.CacheFrom != "" || third.Accounted != 18 {
		t.Fatal("cross-project cache hit")
	}
	updated, e := h.store.UpdatePolicy(other.ID, other.Version, other.Policy, "Review the local test policy.", false)
	if e != nil {
		t.Fatal(e)
	}
	h.project = updated
	fourth, _, _ := h.stream(t, chat(), "", "healthy", false)
	if fourth.CacheFrom != "" {
		t.Fatal("cache crossed policy versions")
	}
}
func TestIdempotentReplayDoesNotCreateAttemptsOrMergeTimings(t *testing.T) {
	h := setup(t, DefaultPolicy())
	first, _, _ := h.stream(t, chat(), "native_key_123", "healthy", true)
	second, body, resp := h.stream(t, chat(), "native_key_123", "healthy", true)
	if first.ID != second.ID || second.Replays != 1 || len(second.Attempts) != 1 || len(first.Spans) != len(second.Spans) || resp.Header.Get("X-Spillway-Replay") != "true" || !strings.Contains(body, "Protocol") {
		t.Fatal("idempotent replay changed the original request")
	}
	c := chat()
	c.Messages[0].Content = "Different input"
	_, _, conflict := h.stream(t, c, "native_key_123", "healthy", true)
	if conflict.StatusCode != 409 {
		t.Fatal("conflicting idempotency input accepted")
	}
}
func TestFailedIdempotentOperationWillNotBeRepeated(t *testing.T) {
	h := setup(t, DefaultPolicy())
	first, _, _ := h.stream(t, chat(), "failed_key_123", "interrupt", true)
	_, _, resp := h.stream(t, chat(), "failed_key_123", "interrupt", true)
	if resp.StatusCode != 409 {
		t.Fatal("uncertain operation automatically repeated")
	}
	r, _ := h.store.Receipt(first.ID)
	if len(r.Attempts) != 1 {
		t.Fatal("new uncertain attempt created")
	}
}
func TestWholeRequestDeadlineConservativelyFinalizes(t *testing.T) {
	policy := DefaultPolicy()
	policy.TimeoutMS = 500
	h := setup(t, policy)
	r, _, _ := h.stream(t, chat(), "", "slow", true)
	if r.State != "timed_out" || r.Held != 0 || r.Accounted != chat().Units() || len(r.Attempts) != 1 {
		t.Fatalf("receipt %#v", r)
	}
}
func TestClientDisconnectCancelsAndReleasesTheActiveSlot(t *testing.T) {
	h := setup(t, DefaultPolicy())
	b, _ := json.Marshal(chat())
	req, _ := http.NewRequest("POST", h.client.URL+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+h.key)
	req.Header.Set("X-Spillway-Cache", "bypass")
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	id := resp.Header.Get("X-Spillway-Request-ID")
	buf := make([]byte, 100)
	resp.Body.Read(buf)
	resp.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	var r Receipt
	for time.Now().Before(deadline) {
		r, e = h.store.Receipt(id)
		if e == nil && r.State != "running" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r.State != "cancelled" || r.Held != 0 || r.Accounted != chat().Units() {
		t.Fatalf("receipt %#v", r)
	}
}
func TestClientKeyScopeRevocationAndSeparateAdminPort(t *testing.T) {
	h := setup(t, DefaultPolicy())
	first, _, _ := h.stream(t, chat(), "", "healthy", true)
	other, key := project(t, h.store, DefaultPolicy())
	_ = other
	get := func(url, key string) int {
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if get(h.client.URL+"/v1/requests/"+first.ID, key) != 404 {
		t.Fatal("cross-project receipt exposed")
	}
	if get(h.client.URL+"/api/workspace", h.key) != 404 {
		t.Fatal("operator API exposed on client port")
	}
	_, newKey, e := h.store.Rotate(h.project.ID, h.project.Version, "Rotate the synthetic API key.")
	if e != nil {
		t.Fatal(e)
	}
	if get(h.client.URL+"/v1/models", h.key) != 401 || get(h.client.URL+"/v1/models", newKey) != 200 {
		t.Fatal("key rotation failed")
	}
}
func TestAdminOriginAndSessionAreRequired(t *testing.T) {
	h := setup(t, DefaultPolicy())
	req, _ := http.NewRequest("POST", h.admin.URL+"/api/projects", strings.NewReader(`{}`))
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal("mutation accepted without session")
	}
	req, _ = http.NewRequest("GET", h.admin.URL+"/api/workspace", nil)
	req.Host = "untrusted.example"
	resp, e = http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatal("untrusted host accepted")
	}
}
func TestActualOTLPProtobufExportContainsTraceButNoPromptOrKey(t *testing.T) {
	var mu sync.Mutex
	var exports []*collectortrace.ExportTraceServiceRequest
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		v := &collectortrace.ExportTraceServiceRequest{}
		if e := proto.Unmarshal(b, v); e != nil {
			t.Error(e)
		}
		mu.Lock()
		exports = append(exports, v)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(200)
	}))
	defer receiver.Close()
	tp, e := Telemetry(context.Background(), receiver.URL)
	if e != nil {
		t.Fatal(e)
	}
	defer tp.Shutdown(context.Background())
	h := setup(t, DefaultPolicy())
	h.gateway.Tracer = tp.Tracer("otlp-wire-test")
	c := chat()
	c.Messages[0].Content = "Synthetic email sam@example.invalid must not appear in telemetry."
	receipt, _, _ := h.stream(t, c, "", "healthy", true)
	if e = tp.ForceFlush(context.Background()); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, x := range exports {
		j := encoded(x)
		if strings.Contains(j, "sam@example.invalid") || strings.Contains(j, h.key) {
			t.Fatal("sensitive request data exported")
		}
		for _, rs := range x.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				for _, span := range ss.Spans {
					if hex.EncodeToString(span.TraceId) == receipt.TraceID {
						found = true
					}
				}
			}
		}
	}
	if !found {
		t.Fatal("receipt trace ID missing from actual OTLP export")
	}
}
