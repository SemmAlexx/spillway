package desk

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const Version = "1.0.0"

type Fault struct {
	Status                   int
	Code, Message, RequestID string
}

func (e *Fault) Error() string { return e.Message }
func failure(status int, code, message string) *Fault {
	return &Fault{Status: status, Code: code, Message: message}
}
func randomID(prefix string) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}
func hash(text string) string { v := sha256.Sum256([]byte(text)); return hex.EncodeToString(v[:]) }
func encoded(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
}
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

type Policy struct {
	DailyUnits        int64 `json:"daily_units"`
	MaxOutput         int   `json:"max_output"`
	Concurrent        int   `json:"concurrent"`
	RequestsPerMinute int   `json:"requests_per_minute"`
	TimeoutMS         int   `json:"timeout_ms"`
	CacheSeconds      int   `json:"cache_seconds"`
	Fallback          bool  `json:"fallback"`
}

func DefaultPolicy() Policy { return Policy{4096, 128, 2, 12, 20000, 300, true} }
func (p Policy) Validate() error {
	if p.DailyUnits < 0 || p.DailyUnits > 1000000 || p.MaxOutput < 1 || p.MaxOutput > 256 || p.Concurrent < 1 || p.Concurrent > 8 || p.RequestsPerMinute < 1 || p.RequestsPerMinute > 120 || p.TimeoutMS < 500 || p.TimeoutMS > 45000 || p.CacheSeconds < 0 || p.CacheSeconds > 3600 {
		return errors.New("Use a quota of 0–1,000,000, output 1–256, concurrency 1–8, rate 1–120/min, deadline 500–45,000 ms and cache 0–3,600 seconds.")
	}
	return nil
}

type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	KeyRevision int    `json:"key_revision"`
	Policy      Policy `json:"policy"`
	Suspended   string `json:"suspended"`
	CreatedAt   string `json:"created_at"`
	Used        int64  `json:"used"`
	Held        int64  `json:"held"`
	Active      int    `json:"active"`
}
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type Chat struct {
	Model     string    `json:"model"`
	Messages  []Message `json:"messages"`
	MaxTokens int       `json:"max_tokens"`
	Stream    bool      `json:"stream"`
}

func (c Chat) Validate() error {
	if c.Model != "local-qwen" || !c.Stream || len(c.Messages) == 0 || len(c.Messages) > 16 || c.MaxTokens < 1 || c.MaxTokens > 256 {
		return errors.New("Use model local-qwen, stream:true, 1–16 text messages and max_tokens 1–256.")
	}
	n := 0
	for _, m := range c.Messages {
		if m.Role != "user" && m.Role != "assistant" && m.Role != "system" {
			return errors.New("Only system, user and assistant text messages are supported.")
		}
		if !utf8.ValidString(m.Content) || strings.TrimSpace(m.Content) == "" || len(m.Content) > 8192 {
			return errors.New("Each message needs non-empty UTF-8 text, up to 8 KB.")
		}
		n += len(m.Content)
	}
	if n > 16384 {
		return errors.New("Total message text exceeds 16 KB.")
	}
	return nil
}
func (c Chat) Units() int64 {
	n := 64 + c.MaxTokens
	for _, m := range c.Messages {
		n += len(m.Content) + 64
	}
	return int64(n)
}
func (c Chat) InputBytes() int {
	n := 0
	for _, m := range c.Messages {
		n += len(m.Content)
	}
	return n
}

func acceptedUsage(in, out, reserved int64, outputLimit int) bool {
	// Bound each operand before subtracting; hostile int64 usage must not wrap a sum.
	return in >= 0 && out >= 0 && out <= int64(outputLimit) && out <= reserved && in <= reserved-out
}

var idemPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

func validateIdem(key string) error {
	if key != "" && !idemPattern.MatchString(key) {
		return errors.New("Idempotency-Key must use 8–64 letters, numbers, underscores or hyphens.")
	}
	return nil
}
func validScenario(s string) bool {
	switch s {
	case "healthy", "unavailable", "interrupt", "slow", "missing_usage":
		return true
	}
	return false
}

type SpanRecord struct {
	Name       string  `json:"name"`
	SpanID     string  `json:"span_id"`
	StartMS    float64 `json:"start_ms"`
	DurationMS float64 `json:"duration_ms"`
	Outcome    string  `json:"outcome"`
}
type Attempt struct {
	ID           string `json:"id"`
	Number       int    `json:"number"`
	Route        string `json:"route"`
	Day          string `json:"day"`
	State        string `json:"state"`
	Reserved     int64  `json:"reserved"`
	Accounted    int64  `json:"accounted"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	UsageKnown   bool   `json:"usage_known"`
	HTTPStatus   int    `json:"http_status"`
	StartedAt    string `json:"started_at"`
	EndedAt      string `json:"ended_at"`
	Note         string `json:"note"`
}
type Receipt struct {
	ID            string       `json:"id"`
	ProjectID     string       `json:"project_id"`
	ProjectName   string       `json:"project_name"`
	PolicyVersion int          `json:"policy_version"`
	Policy        Policy       `json:"policy"`
	State         string       `json:"state"`
	Reason        string       `json:"reason"`
	Scenario      string       `json:"scenario"`
	ProviderKind  string       `json:"provider_kind"`
	InputHash     string       `json:"input_hash"`
	InputBytes    int          `json:"input_bytes"`
	MaxTokens     int          `json:"max_tokens"`
	StartedAt     string       `json:"started_at"`
	EndedAt       string       `json:"ended_at"`
	StartedMS     int64        `json:"-"`
	TraceID       string       `json:"trace_id"`
	Answer        string       `json:"answer"`
	CacheFrom     string       `json:"cache_from"`
	Replays       int          `json:"replays"`
	Accounted     int64        `json:"accounted"`
	Held          int64        `json:"held"`
	DurationMS    float64      `json:"duration_ms"`
	FirstTokenMS  *float64     `json:"first_token_ms"`
	Attempts      []Attempt    `json:"attempts"`
	Spans         []SpanRecord `json:"spans"`
}
type Audit struct {
	ProjectID string `json:"project_id"`
	Action    string `json:"action"`
	Note      string `json:"note"`
	At        string `json:"at"`
	Version   int    `json:"version"`
}

func reviewNote(s string) error {
	if len(strings.TrimSpace(s)) < 8 || len(s) > 200 {
		return fmt.Errorf("Add a review note of 8–200 characters.")
	}
	return nil
}
