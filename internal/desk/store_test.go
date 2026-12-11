package desk

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, e := OpenStore(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.DB.Close() })
	return s
}
func project(t *testing.T, s *Store, policy Policy) (Project, string) {
	t.Helper()
	p, key, e := s.CreateProject("Synthetic project", policy)
	if e != nil {
		t.Fatal(e)
	}
	return p, key
}
func chat() Chat {
	return Chat{Model: "local-qwen", Messages: []Message{{Role: "user", Content: "Explain a safe retry briefly."}}, MaxTokens: 32, Stream: true}
}
func admit(t *testing.T, s *Store, p Project, c Chat, when time.Time) Admission {
	t.Helper()
	a, e := s.Admit(p.ID, c, "", "healthy", "0123456789abcdef0123456789abcdef", "protocol_fixture", true, when)
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func TestTextContractRejectsUnsupportedInputs(t *testing.T) {
	base := chat()
	cases := map[string]Chat{"nonstream": {Model: "local-qwen", Messages: base.Messages, MaxTokens: 32}, "wrong_model": {Model: "other", Messages: base.Messages, MaxTokens: 32, Stream: true}, "tool_role": {Model: "local-qwen", Messages: []Message{{"tool", "text"}}, MaxTokens: 32, Stream: true}, "empty": {Model: "local-qwen", Messages: []Message{{"user", " "}}, MaxTokens: 32, Stream: true}, "overlong": {Model: "local-qwen", Messages: []Message{{"user", strings.Repeat("x", 8193)}}, MaxTokens: 32, Stream: true}, "invalid_utf8": {Model: "local-qwen", Messages: []Message{{"user", string([]byte{0xff})}}, MaxTokens: 32, Stream: true}, "bad_output": {Model: "local-qwen", Messages: base.Messages, MaxTokens: 257, Stream: true}}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if c.Validate() == nil {
				t.Fatal("invalid chat accepted")
			}
		})
	}
}
func TestUnicodeReservationCountsBytesAndBoundedFraming(t *testing.T) {
	c := Chat{Model: "local-qwen", Messages: []Message{{"system", "a"}, {"user", "你好"}}, MaxTokens: 20, Stream: true}
	if c.InputBytes() != 7 || c.Units() != 219 {
		t.Fatalf("bytes=%d units=%d", c.InputBytes(), c.Units())
	}
}
func TestTwentyConcurrentAdmissionsCannotOversubscribeTwoReservations(t *testing.T) {
	s := testStore(t)
	c := chat()
	policy := DefaultPolicy()
	policy.DailyUnits = 2 * c.Units()
	policy.Concurrent = 8
	policy.RequestsPerMinute = 120
	p, _ := project(t, s, policy)
	now := time.Now()
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted, blocked := 0, 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, e := s.Admit(p.ID, c, "", "healthy", "trace", "protocol_fixture", true, now)
			mu.Lock()
			defer mu.Unlock()
			if e != nil {
				t.Error(e)
			} else if a.Fault != nil {
				blocked++
			} else {
				accepted++
			}
		}()
	}
	wg.Wait()
	used, held, e := quota(s.DB, p.ID, now.UTC().Format("2006-01-02"))
	if e != nil || accepted != 2 || blocked != 18 || used != 0 || held != policy.DailyUnits {
		t.Fatalf("accepted=%d blocked=%d used=%d held=%d error=%v", accepted, blocked, used, held, e)
	}
}
func TestUnknownOutcomeAccountsFullReservationExactlyOnce(t *testing.T) {
	s := testStore(t)
	p, _ := project(t, s, DefaultPolicy())
	now := time.Now()
	a := admit(t, s, p, chat(), now)
	for i := 0; i < 2; i++ {
		if e := s.Settle(a.Receipt.ID, a.Attempt, 0, 0, false, "failed", "unknown", 503, now); e != nil {
			t.Fatal(e)
		}
	}
	used, held, _ := quota(s.DB, p.ID, now.UTC().Format("2006-01-02"))
	if used != chat().Units() || held != 0 {
		t.Fatalf("used=%d held=%d", used, held)
	}
}
func TestKnownSuccessfulUsageReleasesUnusedHold(t *testing.T) {
	s := testStore(t)
	p, _ := project(t, s, DefaultPolicy())
	now := time.Now()
	a := admit(t, s, p, chat(), now)
	if e := s.Settle(a.Receipt.ID, a.Attempt, 12, 6, true, "completed", "known", 200, now); e != nil {
		t.Fatal(e)
	}
	used, held, _ := quota(s.DB, p.ID, now.UTC().Format("2006-01-02"))
	if used != 18 || held != 0 {
		t.Fatalf("used=%d held=%d", used, held)
	}
}
func TestFailedStreamCannotSettleAProvisionalUsageReport(t *testing.T) {
	s := testStore(t)
	p, _ := project(t, s, DefaultPolicy())
	now := time.Now()
	a := admit(t, s, p, chat(), now)
	if e := s.Settle(a.Receipt.ID, a.Attempt, 12, 6, true, "failed", "no terminator", 200, now); e != nil {
		t.Fatal(e)
	}
	used, _, _ := quota(s.DB, p.ID, now.UTC().Format("2006-01-02"))
	if used != chat().Units() {
		t.Fatal("interrupted attempt refunded uncertain usage")
	}
}
func TestReservationSettlesAgainstOriginalUTCDayAcrossMidnight(t *testing.T) {
	s := testStore(t)
	p, _ := project(t, s, DefaultPolicy())
	before := time.Date(2026, 12, 11, 23, 59, 59, 0, time.UTC)
	a := admit(t, s, p, chat(), before)
	if e := s.Settle(a.Receipt.ID, a.Attempt, 11, 5, true, "completed", "known", 200, before.Add(2*time.Second)); e != nil {
		t.Fatal(e)
	}
	used, _, _ := quota(s.DB, p.ID, "2026-12-11")
	next, held, _ := quota(s.DB, p.ID, "2026-12-12")
	if used != 16 || next != 0 || held != 0 {
		t.Fatalf("old=%d new=%d held=%d", used, next, held)
	}
}
func TestConcurrencyRateWindowAndOutputLimitAreSeparateDecisions(t *testing.T) {
	for _, kind := range []string{"concurrent", "rate", "output"} {
		t.Run(kind, func(t *testing.T) {
			s := testStore(t)
			policy := DefaultPolicy()
			policy.Concurrent = 1
			policy.RequestsPerMinute = 1
			p, _ := project(t, s, policy)
			now := time.Now()
			first := admit(t, s, p, chat(), now)
			if kind == "rate" {
				s.Settle(first.Receipt.ID, first.Attempt, 12, 6, true, "completed", "known", 200, now)
				s.Finish(first.Receipt.ID, "completed", "ok", "answer", nil, 10, false, now)
			}
			c := chat()
			if kind == "output" {
				c.MaxTokens = 129
			}
			a := admit(t, s, p, c, now.Add(time.Millisecond))
			want := map[string]string{"concurrent": "concurrency_limit", "rate": "rate_limit", "output": "output_limit"}[kind]
			if a.Fault == nil || a.Fault.Code != want {
				t.Fatalf("decision %#v", a.Fault)
			}
			if kind == "rate" {
				next := admit(t, s, p, chat(), now.Add(61*time.Second))
				if next.Fault != nil {
					t.Fatal("expired request still counted in rolling window")
				}
			}
		})
	}
}
func TestPolicyCASAndBelowCommittedQuotaCannotBeBypassed(t *testing.T) {
	s := testStore(t)
	p, _ := project(t, s, DefaultPolicy())
	a := admit(t, s, p, chat(), time.Now())
	policy := p.Policy
	policy.DailyUnits = 1
	if _, e := s.UpdatePolicy(p.ID, p.Version, policy, "Review the cap change.", false); e == nil {
		t.Fatal("cap went below held units")
	}
	policy = p.Policy
	policy.RequestsPerMinute = 30
	updated, e := s.UpdatePolicy(p.ID, p.Version, policy, "Review the rate change.", false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.UpdatePolicy(p.ID, p.Version, policy, "Stale second edit.", false); e == nil {
		t.Fatal("stale edit committed")
	}
	if updated.Version != 2 || a.Fault != nil {
		t.Fatal("unexpected version or admission")
	}
}
func TestCrashRecoveryPreservesPartialTextAndChargesUnknownHold(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "workspace.sqlite")
	s, e := OpenStore(filename)
	if e != nil {
		t.Fatal(e)
	}
	p, _ := project(t, s, DefaultPolicy())
	a := admit(t, s, p, chat(), time.Now())
	s.AppendAnswer(a.Receipt.ID, "An actual partial response")
	s.DB.Close()
	restarted, e := OpenStore(filename)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.DB.Close()
	if e = restarted.Recover(time.Now()); e != nil {
		t.Fatal(e)
	}
	r, e := restarted.Receipt(a.Receipt.ID)
	if e != nil || r.State != "interrupted" || r.Answer != "An actual partial response" || r.Accounted != chat().Units() || r.Held != 0 || len(r.Attempts) != 1 {
		t.Fatalf("receipt %#v err=%v", r, e)
	}
	if e = restarted.Recover(time.Now()); e != nil {
		t.Fatal(e)
	}
	r, _ = restarted.Receipt(a.Receipt.ID)
	if r.Accounted != chat().Units() {
		t.Fatal("recovery charged twice")
	}
}
func TestGeneratedClientKeyIsNeverInStoredProjectJSON(t *testing.T) {
	s := testStore(t)
	p, key := project(t, s, DefaultPolicy())
	var body, stored string
	if e := s.DB.QueryRow("SELECT body,key_hash FROM projects WHERE id=?", p.ID).Scan(&body, &stored); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(body, key) || stored == key || len(stored) != 64 {
		t.Fatal("raw key persisted")
	}
	if _, e := s.Authenticate(key); e != nil {
		t.Fatal(e)
	}
	_, next, e := s.Rotate(p.ID, p.Version, "Rotate the local test key.")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Authenticate(key); e == nil {
		t.Fatal("old key still authenticates")
	}
	if _, e = s.Authenticate(next); e != nil {
		t.Fatal(e)
	}
	encodedProject, _ := json.Marshal(p)
	if strings.Contains(string(encodedProject), key) {
		t.Fatal("key leaked in project")
	}
}

func TestInvalidUsageSuspendsUntilAnExplicitVersionedReview(t *testing.T) {
	for _, usage := range [][2]int64{{1, 33}, {10000, 6}, {9223372036854775807, 6}, {-1, 6}} {
		t.Run(strings.ReplaceAll(encoded(usage), ",", "_"), func(t *testing.T) {
			s := testStore(t)
			p, _ := project(t, s, DefaultPolicy())
			now := time.Now()
			a := admit(t, s, p, chat(), now)
			if e := s.Settle(a.Receipt.ID, a.Attempt, usage[0], usage[1], true, "completed", "test violation", 200, now); e != nil {
				t.Fatal(e)
			}
			used, held, _ := quota(s.DB, p.ID, now.UTC().Format("2006-01-02"))
			suspended, e := s.Project(p.ID)
			if e != nil || used != chat().Units() || held != 0 || suspended.Suspended == "" {
				t.Fatal("invalid usage escaped conservative accounting")
			}
			if _, e = s.Admit(p.ID, chat(), "", "healthy", "trace", "protocol_fixture", true, now); e == nil {
				t.Fatal("suspended project admitted a request")
			}
			if _, e = s.UpdatePolicy(p.ID, suspended.Version, p.Policy, "short", true); e == nil {
				t.Fatal("resume without a review note")
			}
			reviewed, e := s.UpdatePolicy(p.ID, suspended.Version, p.Policy, "Reviewed the bounded provider usage report.", true)
			if e != nil || reviewed.Suspended != "" || reviewed.Version != suspended.Version+1 {
				t.Fatalf("resume: %v", e)
			}
			if next := admit(t, s, reviewed, chat(), now); next.Fault != nil {
				t.Fatal(next.Fault)
			}
		})
	}
}

func TestExpiredCacheStartsAnotherReservedAttempt(t *testing.T) {
	s := testStore(t)
	policy := DefaultPolicy()
	policy.CacheSeconds = 1
	p, _ := project(t, s, policy)
	now := time.Now()
	a := admit(t, s, p, chat(), now)
	if e := s.Settle(a.Receipt.ID, a.Attempt, 12, 6, true, "completed", "known", 200, now); e != nil {
		t.Fatal(e)
	}
	if e := s.Finish(a.Receipt.ID, "completed", "ok", "answer", nil, 10, true, now); e != nil {
		t.Fatal(e)
	}
	next, e := s.Admit(p.ID, chat(), "", "healthy", "trace", "protocol_fixture", false, now.Add(2*time.Second))
	if e != nil || next.Cached || next.Attempt.Reserved != chat().Units() {
		t.Fatalf("expired cache admitted %#v %v", next, e)
	}
}
