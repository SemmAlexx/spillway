package desk

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"io"
	"net/http"
	"strings"
	"time"
)

type Config struct {
	Primary, Fallback, ProviderKind string
	FirstContentTimeout             time.Duration
}
type Gateway struct {
	Store  *Store
	Config Config
	Client *http.Client
	Tracer trace.Tracer
}

func NewGateway(store *Store, c Config, tracer trace.Tracer) *Gateway {
	if c.FirstContentTimeout == 0 {
		c.FirstContentTimeout = 3 * time.Second
	}
	return &Gateway{store, c, &http.Client{Transport: &http.Transport{MaxIdleConns: 16, IdleConnTimeout: 30 * time.Second}, CheckRedirect: func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}, tracer}
}

type upstreamEvent struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		Prompt     *int64 `json:"prompt_tokens"`
		Completion *int64 `json:"completion_tokens"`
		Total      *int64 `json:"total_tokens"`
	} `json:"usage"`
	Error json.RawMessage `json:"error"`
}
type attemptResult struct {
	Answer               string
	Input, Output        int64
	Usage, Done, Content bool
	Status               int
	FinishReason         string
	Err                  error
	Retryable            bool
}
type eventWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
	id      string
	failed  bool
}

func (w *eventWriter) data(v any) error {
	if w.failed {
		return errors.New("Client stream disconnected.")
	}
	_, e := fmt.Fprintf(w.w, "data: %s\n\n", encoded(v))
	if e != nil {
		w.failed = true
		return e
	}
	w.flusher.Flush()
	return nil
}
func (w *eventWriter) chunk(text, reason string) error {
	delta := map[string]any{}
	var finish any
	if text != "" {
		delta["content"] = text
	}
	if reason != "" {
		finish = reason
	}
	return w.data(map[string]any{"id": w.id, "object": "chat.completion.chunk", "model": "local-qwen", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
}
func (w *eventWriter) done() { _, _ = fmt.Fprint(w.w, "data: [DONE]\n\n"); w.flusher.Flush() }
func writeFault(w http.ResponseWriter, e error) {
	var f *Fault
	if !errors.As(e, &f) {
		f = failure(500, "internal_error", "The operation could not be saved. Inspect the local service before retrying.")
	}
	if f.RequestID != "" {
		w.Header().Set("X-Spillway-Request-ID", f.RequestID)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.Status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": f.Code, "message": f.Message}})
}
func (g *Gateway) Stream(w http.ResponseWriter, r *http.Request, p Project, c Chat, idem, scenario string, bypass bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeFault(w, failure(500, "stream_unavailable", "This server cannot stream responses."))
		return
	}
	if e := c.Validate(); e != nil {
		writeFault(w, failure(422, "invalid_input", e.Error()))
		return
	}
	if e := validateIdem(idem); e != nil {
		writeFault(w, failure(422, "invalid_idempotency_key", e.Error()))
		return
	}
	if !validScenario(scenario) {
		writeFault(w, failure(422, "invalid_drill", "Select one of the named local failure drills."))
		return
	}
	started := time.Now()
	ctx, root := g.Tracer.Start(r.Context(), "gateway.request")
	root.SetAttributes(attribute.String("project.id", p.ID), attribute.Int("input.bytes", c.InputBytes()), attribute.Int("output.limit", c.MaxTokens), attribute.String("drill.scenario", scenario))
	defer root.End()
	_, admissionSpan := g.Tracer.Start(ctx, "quota.admission")
	admission, e := g.Store.Admit(p.ID, c, idem, scenario, root.SpanContext().TraceID().String(), g.Config.ProviderKind, bypass, started)
	admissionSpan.End()
	if e != nil {
		root.SetStatus(codes.Error, "admission_failed")
		writeFault(w, e)
		return
	}
	receipt := admission.Receipt
	rec := recorder{g.Store, g.Tracer, receipt.ID, started}
	root.SetAttributes(attribute.String("request.id", receipt.ID))
	if !admission.Replay {
		_ = g.Store.RecordSpan(receipt.ID, SpanRecord{Name: "quota.admission", SpanID: admissionSpan.SpanContext().SpanID().String(), StartMS: 0, DurationMS: float64(time.Since(started).Microseconds()) / 1000, Outcome: func() string {
			if admission.Fault != nil {
				return admission.Fault.Code
			}
			return "ok"
		}()})
	}
	if admission.Fault != nil {
		root.SetStatus(codes.Error, admission.Fault.Code)
		writeFault(w, admission.Fault)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Spillway-Request-ID", receipt.ID)
	w.Header().Set("X-Spillway-Trace-ID", receipt.TraceID)
	if admission.Replay {
		w.Header().Set("X-Spillway-Replay", "true")
	}
	if admission.Cached {
		w.Header().Set("X-Spillway-Cache", "hit")
	}
	writer := &eventWriter{w: w, flusher: flusher, id: receipt.ID}
	_ = writer.data(map[string]any{"id": receipt.ID, "object": "chat.completion.chunk", "model": "local-qwen", "choices": []any{map[string]any{"index": 0, "delta": map[string]string{"role": "assistant"}, "finish_reason": nil}}})
	if admission.Replay || admission.Cached {
		replayStart := time.Now()
		_, replaySpan := g.Tracer.Start(ctx, "response.replay")
		_ = writer.chunk(receipt.Answer, "")
		_ = writer.chunk("", "stop")
		replaySpan.End()
		if admission.Cached {
			duration := float64(time.Since(started).Microseconds()) / 1000
			_ = g.Store.RecordSpan(receipt.ID, SpanRecord{Name: "response.cache", SpanID: replaySpan.SpanContext().SpanID().String(), StartMS: float64(replayStart.Sub(started).Microseconds()) / 1000, DurationMS: float64(time.Since(replayStart).Microseconds()) / 1000, Outcome: "ok"})
			_ = g.Store.Finish(receipt.ID, "completed", "Served the earlier completed response from project cache; no upstream attempt.", receipt.Answer, nil, duration, false, time.Now())
		}
		writer.done()
		return
	}
	whole, cancel := context.WithTimeout(ctx, time.Duration(receipt.Policy.TimeoutMS)*time.Millisecond)
	defer cancel()
	current := admission.Attempt
	var first *float64
	answer := ""
	state := "failed"
	reason := ""
	cacheable := false
	var last attemptResult
	for i := 0; i < 2; i++ {
		route := g.Config.Primary
		if i == 1 {
			route = g.Config.Fallback
		}
		attemptCtx, end := rec.phase(whole, "provider."+current.Route)
		result := g.attempt(attemptCtx, route, c, scenario, i == 0, func(delta string) error {
			if first == nil {
				v := float64(time.Since(started).Microseconds()) / 1000
				first = &v
			}
			answer += delta
			if len(answer) > 262144 {
				return errors.New("Provider output exceeds 256 KB.")
			}
			if e := g.Store.AppendAnswer(receipt.ID, delta); e != nil {
				return e
			}
			return writer.chunk(delta, "")
		})
		last = result
		attemptState := "failed"
		note := "Unknown upstream usage: full reservation accounted."
		if result.Done && result.Err == nil {
			attemptState = "completed"
			if result.Usage {
				note = "Settled against provider-reported token usage."
			} else {
				note = "Completed without a usable token report; full reservation accounted."
			}
		}
		if e = g.Store.Settle(receipt.ID, current, result.Input, result.Output, result.Usage, attemptState, note, result.Status, time.Now()); e != nil {
			end("storage_error")
			reason = "Accounting could not be finalized. Inspect the workspace before retrying."
			break
		}
		if result.Usage && !acceptedUsage(result.Input, result.Output, current.Reserved, c.MaxTokens) {
			end("usage_violation")
			reason = "Upstream usage violated the accepted limits. The project is suspended for review."
			break
		}
		if result.Err == nil && result.Done && result.Content {
			end("ok")
			state = "completed"
			reason = "Provider completed (" + result.FinishReason + ")."
			cacheable = result.Usage && scenario == "healthy"
			break
		}
		outcome := "upstream_error"
		if result.Content {
			outcome = "partial_stream"
		}
		end(outcome)
		if r.Context().Err() != nil {
			state = "cancelled"
			reason = "Client stopped the stream. Unknown usage was conservatively accounted."
			break
		}
		if whole.Err() != nil {
			state = "timed_out"
			reason = "The whole-request deadline expired. Unknown usage was conservatively accounted."
			break
		}
		if result.Content {
			state = "interrupted"
			reason = "The provider stream ended after content. No fallback was started and this response is not cached."
			break
		}
		if i == 0 && receipt.Policy.Fallback && g.Config.Fallback != "" && result.Retryable {
			_, finish := rec.phase(ctx, "quota.fallback_reservation")
			current, e = g.Store.ReserveFallback(receipt.ID, c.Units(), time.Now())
			if e != nil {
				finish("denied")
				reason = e.Error()
				break
			}
			finish("ok")
			continue
		}
		reason = "Provider failed before completing a response. Unknown usage was conservatively accounted."
		break
	}
	if reason == "" {
		reason = "Request did not complete."
	}
	duration := float64(time.Since(started).Microseconds()) / 1000
	if e = g.Store.Finish(receipt.ID, state, reason, answer, first, duration, cacheable, time.Now()); e != nil {
		root.SetStatus(codes.Error, "finish_failed")
		_ = writer.data(map[string]any{"error": map[string]string{"code": "storage_error", "message": "The final receipt could not be saved. Stop and inspect the workspace."}})
		writer.done()
		return
	}
	if state == "completed" {
		_ = writer.chunk("", last.FinishReason)
		if last.Usage {
			_ = writer.data(map[string]any{"id": receipt.ID, "object": "chat.completion.chunk", "choices": []any{}, "usage": map[string]int64{"prompt_tokens": last.Input, "completion_tokens": last.Output, "total_tokens": last.Input + last.Output}})
		}
	} else {
		root.SetStatus(codes.Error, state)
		_ = writer.data(map[string]any{"error": map[string]string{"code": state, "message": reason}})
	}
	_ = g.Store.RecordSpan(receipt.ID, SpanRecord{Name: "gateway.total", SpanID: root.SpanContext().SpanID().String(), StartMS: 0, DurationMS: duration, Outcome: state})
	writer.done()
}
func (g *Gateway) attempt(ctx context.Context, url string, c Chat, scenario string, primary bool, onContent func(string) error) (result attemptResult) {
	result.Retryable = true
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(g.Config.FirstContentTimeout, cancel)
	defer timer.Stop()
	req, e := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBufferString(encoded(c)))
	if e != nil {
		result.Err = e
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if primary && scenario != "healthy" {
		req.Header.Set("X-Spillway-Drill", scenario)
	}
	response, e := g.Client.Do(req)
	if e != nil {
		result.Err = e
		return
	}
	defer response.Body.Close()
	result.Status = response.StatusCode
	if response.StatusCode != 200 {
		result.Err = fmt.Errorf("Upstream HTTP %d.", response.StatusCode)
		result.Retryable = response.StatusCode == 429 || response.StatusCode >= 500
		return
	}
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		result.Err = errors.New("Upstream did not return an event stream.")
		return
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), 131072)
	var event []string
	eventBytes := 0
	consume := func(data string) error {
		if strings.TrimSpace(data) == "[DONE]" {
			result.Done = true
			return nil
		}
		var chunk upstreamEvent
		if e := json.Unmarshal([]byte(data), &chunk); e != nil {
			return errors.New("Upstream returned invalid stream JSON.")
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			return errors.New("Upstream returned a streaming error.")
		}
		if chunk.Usage != nil && chunk.Usage.Prompt != nil && chunk.Usage.Completion != nil && chunk.Usage.Total != nil {
			in, out, total := *chunk.Usage.Prompt, *chunk.Usage.Completion, *chunk.Usage.Total
			if in+out != total {
				return errors.New("Upstream usage totals are inconsistent.")
			}
			result.Input = in
			result.Output = out
			result.Usage = true
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != nil {
				result.FinishReason = *choice.FinishReason
			}
			if choice.Delta.Content != "" {
				timer.Stop()
				result.Content = true
				result.Answer += choice.Delta.Content
				if e := onContent(choice.Delta.Content); e != nil {
					return e
				}
			}
		}
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(event) > 0 {
				if e = consume(strings.Join(event, "\n")); e != nil {
					result.Err = e
					return
				}
				event = nil
				eventBytes = 0
			}
			if result.Done {
				break
			}
		} else if strings.HasPrefix(line, "data:") {
			eventBytes += len(line)
			if eventBytes > 131072 {
				result.Err = errors.New("Upstream event exceeds 128 KB.")
				return
			}
			event = append(event, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if e = scanner.Err(); e != nil {
		result.Err = e
		return
	}
	if len(event) > 0 && !result.Done {
		if e = consume(strings.Join(event, "\n")); e != nil {
			result.Err = e
			return
		}
	}
	if !result.Done {
		result.Err = io.ErrUnexpectedEOF
	}
	if !result.Content && result.Err == nil {
		result.Err = errors.New("Upstream completed without text.")
	}
	return
}
