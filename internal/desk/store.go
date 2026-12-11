package desk

import (
	"database/sql"
	"encoding/json"
	"errors"
	_ "github.com/mattn/go-sqlite3"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Store struct{ DB *sql.DB }
type queryer interface{ QueryRow(string, ...any) *sql.Row }

func OpenStore(filename string) (*Store, error) {
	if e := os.MkdirAll(filepath.Dir(filename), 0700); e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite3", filename+"?_journal_mode=WAL&_busy_timeout=10000&_txlock=immediate&_foreign_keys=on")
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	s := &Store{db}
	_, e = db.Exec(`CREATE TABLE IF NOT EXISTS projects(id TEXT PRIMARY KEY,body TEXT NOT NULL,key_hash TEXT NOT NULL UNIQUE);
 CREATE TABLE IF NOT EXISTS requests(id TEXT PRIMARY KEY,project_id TEXT NOT NULL,idem TEXT,body_hash TEXT NOT NULL,policy_version INTEGER NOT NULL,state TEXT NOT NULL,started_ms INTEGER NOT NULL,ended_ms INTEGER NOT NULL DEFAULT 0,cacheable INTEGER NOT NULL DEFAULT 0,body TEXT NOT NULL,UNIQUE(project_id,idem));
 CREATE TABLE IF NOT EXISTS attempts(id TEXT PRIMARY KEY,request_id TEXT NOT NULL,project_id TEXT NOT NULL,day TEXT NOT NULL,reserved INTEGER NOT NULL,accounted INTEGER NOT NULL,state TEXT NOT NULL,body TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS attempt_quota ON attempts(project_id,day);
 CREATE INDEX IF NOT EXISTS request_project ON requests(project_id,started_ms);
 CREATE TABLE IF NOT EXISTS audit(sequence INTEGER PRIMARY KEY AUTOINCREMENT,project_id TEXT NOT NULL,body TEXT NOT NULL);`)
	if e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}
func loadProject(q queryer, id string) (Project, error) {
	var b string
	e := q.QueryRow("SELECT body FROM projects WHERE id=?", id).Scan(&b)
	var p Project
	if e != nil {
		return p, e
	}
	e = json.Unmarshal([]byte(b), &p)
	return p, e
}
func loadReceipt(q queryer, id string) (Receipt, error) {
	var b string
	e := q.QueryRow("SELECT body FROM requests WHERE id=?", id).Scan(&b)
	var r Receipt
	if e != nil {
		return r, e
	}
	e = json.Unmarshal([]byte(b), &r)
	return r, e
}
func saveReceipt(tx *sql.Tx, r Receipt) error {
	_, e := tx.Exec("UPDATE requests SET body=?,state=? WHERE id=?", encoded(r), r.State, r.ID)
	return e
}
func quota(q queryer, id, day string) (int64, int64, error) {
	var used, held int64
	e := q.QueryRow("SELECT COALESCE(SUM(accounted),0),COALESCE(SUM(CASE WHEN state='running' THEN reserved ELSE 0 END),0) FROM attempts WHERE project_id=? AND day=?", id, day).Scan(&used, &held)
	return used, held, e
}
func (s *Store) Project(id string) (Project, error) {
	p, e := loadProject(s.DB, id)
	if e != nil {
		return p, e
	}
	p.Used, p.Held, e = quota(s.DB, id, time.Now().UTC().Format("2006-01-02"))
	if e == nil {
		e = s.DB.QueryRow("SELECT COUNT(*) FROM requests WHERE project_id=? AND state='running'", id).Scan(&p.Active)
	}
	return p, e
}
func (s *Store) Projects() ([]Project, error) {
	rows, e := s.DB.Query("SELECT id FROM projects ORDER BY id")
	if e != nil {
		return nil, e
	}
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return nil, e
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := []Project{}
	for _, id := range ids {
		p, e := s.Project(id)
		if e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, nil
}
func (s *Store) CreateProject(name string, policy Policy) (Project, string, error) {
	if strings.TrimSpace(name) == "" || len(name) > 80 {
		return Project{}, "", errors.New("Use a project name of 1–80 characters.")
	}
	if e := policy.Validate(); e != nil {
		return Project{}, "", e
	}
	p := Project{ID: randomID("prj_"), Name: strings.TrimSpace(name), Version: 1, KeyRevision: 1, Policy: policy, CreatedAt: stamp(time.Now())}
	key := randomID("spwy_")
	tx, e := s.DB.Begin()
	if e != nil {
		return p, "", e
	}
	defer tx.Rollback()
	_, e = tx.Exec("INSERT INTO projects VALUES(?,?,?)", p.ID, encoded(p), hash(key))
	if e == nil {
		e = s.audit(tx, p, "created", "Local project and initial key created.")
	}
	if e != nil {
		return p, "", e
	}
	return p, key, tx.Commit()
}
func (s *Store) audit(tx *sql.Tx, p Project, action, note string) error {
	_, e := tx.Exec("INSERT INTO audit(project_id,body) VALUES(?,?)", p.ID, encoded(Audit{p.ID, action, note, stamp(time.Now()), p.Version}))
	return e
}
func (s *Store) Authenticate(key string) (Project, error) {
	if len(key) < 20 || len(key) > 100 {
		return Project{}, errors.New("Invalid project key.")
	}
	var id string
	e := s.DB.QueryRow("SELECT id FROM projects WHERE key_hash=?", hash(key)).Scan(&id)
	if e != nil {
		return Project{}, errors.New("Invalid project key.")
	}
	return s.Project(id)
}
func (s *Store) Rotate(id string, version int, note string) (Project, string, error) {
	if e := reviewNote(note); e != nil {
		return Project{}, "", e
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return Project{}, "", e
	}
	defer tx.Rollback()
	p, e := loadProject(tx, id)
	if e != nil {
		return p, "", e
	}
	if p.Version != version {
		return p, "", failure(409, "stale_policy", "Project policy changed. Reload before changing its key.")
	}
	p.KeyRevision++
	p.Version++
	key := randomID("spwy_")
	_, e = tx.Exec("UPDATE projects SET body=?,key_hash=? WHERE id=?", encoded(p), hash(key), id)
	if e == nil {
		e = s.audit(tx, p, "key_rotated", note)
	}
	if e != nil {
		return p, "", e
	}
	return p, key, tx.Commit()
}
func (s *Store) UpdatePolicy(id string, version int, policy Policy, note string, resume bool) (Project, error) {
	if e := reviewNote(note); e != nil {
		return Project{}, e
	}
	if e := policy.Validate(); e != nil {
		return Project{}, e
	}
	tx, e := s.DB.Begin()
	if e != nil {
		return Project{}, e
	}
	defer tx.Rollback()
	p, e := loadProject(tx, id)
	if e != nil {
		return p, e
	}
	if p.Version != version {
		return p, failure(409, "stale_policy", "Project policy changed. Reload before saving.")
	}
	used, held, e := quota(tx, id, time.Now().UTC().Format("2006-01-02"))
	if e != nil {
		return p, e
	}
	if policy.DailyUnits < used+held {
		return p, errors.New("The daily cap cannot be below already accounted and held units.")
	}
	p.Policy = policy
	p.Version++
	if resume {
		p.Suspended = ""
	}
	_, e = tx.Exec("UPDATE projects SET body=? WHERE id=?", encoded(p), id)
	if e == nil {
		e = s.audit(tx, p, "policy_reviewed", note)
	}
	if e != nil {
		return p, e
	}
	return p, tx.Commit()
}

type Admission struct {
	Receipt Receipt
	Attempt Attempt
	Replay  bool
	Cached  bool
	Fault   *Fault
}

func (s *Store) Admit(projectID string, c Chat, idem, scenario, traceID, kind string, bypass bool, now time.Time) (Admission, error) {
	tx, e := s.DB.Begin()
	if e != nil {
		return Admission{}, e
	}
	defer tx.Rollback()
	p, e := loadProject(tx, projectID)
	if e != nil {
		return Admission{}, e
	}
	if p.Suspended != "" {
		return Admission{}, failure(423, "project_suspended", p.Suspended)
	}
	bodyHash := hash(encoded(struct {
		Chat     Chat
		Scenario string
	}{c, scenario}))
	if idem != "" {
		var id string
		e = tx.QueryRow("SELECT id FROM requests WHERE project_id=? AND idem=?", p.ID, idem).Scan(&id)
		if e == nil {
			r, e := loadReceipt(tx, id)
			if e != nil {
				return Admission{}, e
			}
			var oldHash string
			tx.QueryRow("SELECT body_hash FROM requests WHERE id=?", id).Scan(&oldHash)
			if oldHash != bodyHash {
				return Admission{}, failure(409, "idempotency_conflict", "This idempotency key belongs to different input.")
			}
			if r.State != "completed" {
				f := failure(409, "idempotency_unfinished", "This earlier operation did not complete. Inspect its receipt; it will not be repeated automatically.")
				f.RequestID = id
				return Admission{}, f
			}
			r.Replays++
			if e = saveReceipt(tx, r); e != nil {
				return Admission{}, e
			}
			return Admission{Receipt: r, Replay: true}, tx.Commit()
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return Admission{}, e
		}
	}
	r := Receipt{ID: randomID("req_"), ProjectID: p.ID, ProjectName: p.Name, PolicyVersion: p.Version, Policy: p.Policy, State: "running", Scenario: scenario, ProviderKind: kind, InputHash: bodyHash, InputBytes: c.InputBytes(), MaxTokens: c.MaxTokens, StartedAt: stamp(now), StartedMS: now.UnixMilli(), TraceID: traceID, Attempts: []Attempt{}, Spans: []SpanRecord{}}
	block := func(code, message string) *Fault {
		r.State = "blocked"
		r.Reason = message
		r.EndedAt = stamp(now)
		f := failure(429, code, message)
		f.RequestID = r.ID
		return f
	}
	var fault *Fault
	if c.MaxTokens > p.Policy.MaxOutput {
		fault = block("output_limit", "Requested output exceeds this project's per-request limit.")
	}
	var active, recent int
	if e = tx.QueryRow("SELECT COUNT(*) FROM requests WHERE project_id=? AND state='running'", p.ID).Scan(&active); e != nil {
		return Admission{}, e
	}
	if e = tx.QueryRow("SELECT COUNT(*) FROM requests WHERE project_id=? AND started_ms>? AND state!='blocked'", p.ID, now.Add(-time.Minute).UnixMilli()).Scan(&recent); e != nil {
		return Admission{}, e
	}
	if fault == nil && active >= p.Policy.Concurrent {
		fault = block("concurrency_limit", "This project's concurrent request limit is full.")
	}
	if fault == nil && recent >= p.Policy.RequestsPerMinute {
		fault = block("rate_limit", "This project's rolling 60-second request limit is full.")
	}
	cached := false
	if fault == nil && !bypass && scenario == "healthy" && p.Policy.CacheSeconds > 0 {
		var id string
		e = tx.QueryRow("SELECT id FROM requests WHERE project_id=? AND policy_version=? AND body_hash=? AND cacheable=1 AND state='completed' AND ended_ms>=? ORDER BY ended_ms DESC LIMIT 1", p.ID, p.Version, bodyHash, now.Add(-time.Duration(p.Policy.CacheSeconds)*time.Second).UnixMilli()).Scan(&id)
		if e == nil {
			old, e := loadReceipt(tx, id)
			if e != nil {
				return Admission{}, e
			}
			r.CacheFrom = id
			r.Answer = old.Answer
			r.State = "completed"
			r.EndedAt = stamp(now)
			cached = true
		} else if !errors.Is(e, sql.ErrNoRows) {
			return Admission{}, e
		}
	}
	used, held, e := quota(tx, p.ID, now.UTC().Format("2006-01-02"))
	if e != nil {
		return Admission{}, e
	}
	if fault == nil && !cached && used+held+c.Units() > p.Policy.DailyUnits {
		fault = block("quota_limit", "This request's conservative reservation would exceed the current UTC day's available quota.")
	}
	var idemValue any
	if idem != "" {
		idemValue = idem
	}
	_, e = tx.Exec("INSERT INTO requests(id,project_id,idem,body_hash,policy_version,state,started_ms,ended_ms,cacheable,body) VALUES(?,?,?,?,?,?,?,?,?,?)", r.ID, p.ID, idemValue, bodyHash, p.Version, r.State, now.UnixMilli(), 0, 0, encoded(r))
	if e != nil {
		return Admission{}, e
	}
	var a Attempt
	if fault == nil && !cached {
		a = Attempt{ID: randomID("att_"), Number: 1, Route: "primary", Day: now.UTC().Format("2006-01-02"), State: "running", Reserved: c.Units(), StartedAt: stamp(now)}
		if e = insertAttempt(tx, r, a); e != nil {
			return Admission{}, e
		}
		r.Held = a.Reserved
		if e = saveReceipt(tx, r); e != nil {
			return Admission{}, e
		}
	}
	return Admission{Receipt: r, Attempt: a, Cached: cached, Fault: fault}, tx.Commit()
}
func insertAttempt(tx *sql.Tx, r Receipt, a Attempt) error {
	_, e := tx.Exec("INSERT INTO attempts VALUES(?,?,?,?,?,?,?,?)", a.ID, r.ID, r.ProjectID, a.Day, a.Reserved, 0, a.State, encoded(a))
	return e
}
func (s *Store) ReserveFallback(id string, units int64, now time.Time) (Attempt, error) {
	tx, e := s.DB.Begin()
	if e != nil {
		return Attempt{}, e
	}
	defer tx.Rollback()
	r, e := loadReceipt(tx, id)
	if e != nil {
		return Attempt{}, e
	}
	p, e := loadProject(tx, r.ProjectID)
	if e != nil {
		return Attempt{}, e
	}
	if p.Suspended != "" {
		return Attempt{}, failure(423, "project_suspended", p.Suspended)
	}
	used, held, e := quota(tx, p.ID, now.UTC().Format("2006-01-02"))
	if e != nil {
		return Attempt{}, e
	}
	if used+held+units > p.Policy.DailyUnits {
		return Attempt{}, failure(429, "fallback_quota_limit", "The failed attempt was conservatively accounted. No quota remains for a fallback attempt.")
	}
	if r.State != "running" {
		return Attempt{}, errors.New("Request is not running.")
	}
	a := Attempt{ID: randomID("att_"), Number: 2, Route: "fallback", Day: now.UTC().Format("2006-01-02"), State: "running", Reserved: units, StartedAt: stamp(now)}
	if e = insertAttempt(tx, r, a); e != nil {
		return a, e
	}
	r.Held = units
	if e = saveReceipt(tx, r); e != nil {
		return a, e
	}
	return a, tx.Commit()
}
func (s *Store) Settle(id string, a Attempt, in, out int64, usage bool, state, note string, status int, now time.Time) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r, e := loadReceipt(tx, id)
	if e != nil {
		return e
	}
	var oldState string
	if e = tx.QueryRow("SELECT state FROM attempts WHERE id=?", a.ID).Scan(&oldState); e != nil {
		return e
	}
	if oldState != "running" {
		return nil
	}
	a.Accounted = a.Reserved
	a.State = state
	a.Note = note
	a.EndedAt = stamp(now)
	a.HTTPStatus = status
	validUsage := acceptedUsage(in, out, a.Reserved, r.MaxTokens)
	if usage && state == "completed" && validUsage {
		a.UsageKnown = true
		a.InputTokens = in
		a.OutputTokens = out
		a.Accounted = in + out
	}
	if usage && !validUsage {
		p, e := loadProject(tx, r.ProjectID)
		if e != nil {
			return e
		}
		p.Suspended = "Upstream usage exceeded the accepted reservation or output limit. Review the provider before resuming."
		p.Version++
		_, e = tx.Exec("UPDATE projects SET body=? WHERE id=?", encoded(p), p.ID)
		if e != nil {
			return e
		}
		a.Note = p.Suspended
		if e = s.audit(tx, p, "usage_violation", p.Suspended); e != nil {
			return e
		}
	}
	_, e = tx.Exec("UPDATE attempts SET accounted=?,state=?,body=? WHERE id=?", a.Accounted, a.State, encoded(a), a.ID)
	if e != nil {
		return e
	}
	r.Accounted += a.Accounted
	r.Held = 0
	if e = saveReceipt(tx, r); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Finish(id, state, reason, answer string, first *float64, duration float64, cacheable bool, now time.Time) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r, e := loadReceipt(tx, id)
	if e != nil {
		return e
	}
	r.State = state
	r.Reason = reason
	r.Answer = answer
	r.FirstTokenMS = first
	r.DurationMS = duration
	r.EndedAt = stamp(now)
	_, e = tx.Exec("UPDATE requests SET body=?,state=?,ended_ms=?,cacheable=? WHERE id=?", encoded(r), state, now.UnixMilli(), cacheable, id)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) RecordSpan(id string, span SpanRecord) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r, e := loadReceipt(tx, id)
	if e != nil {
		return e
	}
	r.Spans = append(r.Spans, span)
	if e = saveReceipt(tx, r); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) AppendAnswer(id, delta string) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r, e := loadReceipt(tx, id)
	if e != nil {
		return e
	}
	r.Answer += delta
	if len(r.Answer) > 262144 {
		return errors.New("Provider response exceeds 256 KB.")
	}
	if e = saveReceipt(tx, r); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Receipt(id string) (Receipt, error) {
	r, e := loadReceipt(s.DB, id)
	if e != nil {
		return r, e
	}
	rows, e := s.DB.Query("SELECT body FROM attempts WHERE request_id=? ORDER BY rowid", id)
	if e != nil {
		return r, e
	}
	defer rows.Close()
	r.Attempts = []Attempt{}
	for rows.Next() {
		var b string
		if e = rows.Scan(&b); e != nil {
			return r, e
		}
		var a Attempt
		if e = json.Unmarshal([]byte(b), &a); e != nil {
			return r, e
		}
		r.Attempts = append(r.Attempts, a)
	}
	return r, rows.Err()
}
func (s *Store) Receipts(project string) ([]Receipt, error) {
	rows, e := s.DB.Query("SELECT body FROM requests WHERE (?='' OR project_id=?) ORDER BY started_ms DESC,rowid DESC LIMIT 200", project, project)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Receipt{}
	for rows.Next() {
		var b string
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		var r Receipt
		if e = json.Unmarshal([]byte(b), &r); e != nil {
			return nil, e
		}
		r.Answer = ""
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) Audits() ([]Audit, error) {
	rows, e := s.DB.Query("SELECT body FROM audit ORDER BY sequence DESC LIMIT 100")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Audit{}
	for rows.Next() {
		var b string
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		var a Audit
		if e = json.Unmarshal([]byte(b), &a); e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *Store) Recover(now time.Time) error {
	tx, e := s.DB.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := tx.Query("SELECT id,body FROM requests WHERE state='running'")
	if e != nil {
		return e
	}
	var records []Receipt
	for rows.Next() {
		var id, b string
		if e = rows.Scan(&id, &b); e != nil {
			rows.Close()
			return e
		}
		var r Receipt
		if e = json.Unmarshal([]byte(b), &r); e != nil {
			rows.Close()
			return e
		}
		records = append(records, r)
	}
	rows.Close()
	for _, r := range records {
		ar, e := tx.Query("SELECT body FROM attempts WHERE request_id=? AND state='running'", r.ID)
		if e != nil {
			return e
		}
		var attempts []Attempt
		for ar.Next() {
			var b string
			if e = ar.Scan(&b); e != nil {
				ar.Close()
				return e
			}
			var a Attempt
			if e = json.Unmarshal([]byte(b), &a); e != nil {
				ar.Close()
				return e
			}
			attempts = append(attempts, a)
		}
		ar.Close()
		for _, a := range attempts {
			a.State = "interrupted"
			a.Accounted = a.Reserved
			a.EndedAt = stamp(now)
			a.Note = "Process restart: upstream outcome unknown; full reservation conservatively accounted."
			r.Accounted += a.Accounted
			_, e = tx.Exec("UPDATE attempts SET state=?,accounted=?,body=? WHERE id=?", a.State, a.Accounted, encoded(a), a.ID)
			if e != nil {
				return e
			}
		}
		r.State = "interrupted"
		r.Reason = "Recovered after process restart. No upstream retry was started."
		r.Held = 0
		r.EndedAt = stamp(now)
		if e = saveReceipt(tx, r); e != nil {
			return e
		}
	}
	return tx.Commit()
}
