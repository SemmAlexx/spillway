# Protocol and accounting

Operator UI/API: `127.0.0.1:8860`. Client API: `127.0.0.1:8861`. Both listeners bind loopback. Operator mutations require the local session cookie plus CSRF header and reject a different browser Origin; Host validation limits DNS rebinding. This is an OS-local operator boundary, not internet authentication. Do not expose these ports publicly.

## Client subset

`POST /v1/chat/completions` requires `Authorization: Bearer <your one-time project key>` and a JSON object with only:

```json
{"model":"local-qwen","messages":[{"role":"user","content":"Explain a safe retry briefly."}],"max_tokens":96,"stream":true}
```

Only text roles system/user/assistant, 1–16 messages, each at most 8 KB UTF-8, combined at most 16 KB. Output 1–256 tokens, further limited by the project policy. No tools, attachments, sampling controls, non-streaming mode, embeddings, vendor passthrough or full SDK compatibility. Unknown JSON fields are rejected. SSE forwards content deltas, final reason/valid usage and `[DONE]`; an interrupted stream emits a bounded error and does not claim successful completion.

Optional headers: `Idempotency-Key` (8–64 letters/numbers/underscore/hyphen), `X-Spillway-Cache: bypass`. Response headers identify the request/trace; cache hits and idempotent replay are explicit. A changed input reusing an idempotency key conflicts. An unfinished/failed operation also conflicts, preserving the old receipt. Keys are scoped to a project; rotation revokes earlier keys for new authorization checks. Already admitted operations retain their recorded policy.

`GET /v1/requests/{id}` returns only that project's receipt. Another project's receipt is 404. `GET /v1/models` identifies the supported model alias. The client port has no operator routes. Fault drills are operator-only.

## Ledger rules

Each attempt reserves `sum(UTF8 message bytes + 64 per message) + 64 fixed + max_tokens`. This conservative local control is not a proof of external provider billing. Usage reports are trusted only after a complete successful stream, with nonnegative consistent totals within the reservation and requested output ceiling. Invalid usage suspends the project; unknown outcomes account the full reservation exactly once. Each fallback needs another durable reservation after the primary has settled.

SQLite immediate transactions serialize admission/holds. The daily cap checks current UTC day's accounted + held units; attempts settle against their original day. Per-project concurrency and a rolling 60-second request window are independent decisions. A policy review uses compare-and-swap version and a reason of 8–200 characters; the cap cannot drop below that day's existing accounted + held units.

Healthy completed responses with valid usage may cache by exact input, project and policy version until TTL expiry. Cache hits create a zero-attempt, zero-new-charge receipt. They still honor suspension, output/concurrency/rate admission checks. Replay returns the original completed receipt without merging new attempt timings. Changed policy invalidates cache; recorded operations remain inspectable.

The whole deadline bounds both routes; primary pre-content timeout defaults to three seconds. Fallback happens at most once for eligible pre-content network/429/5xx failures, never after a content delta. At restart, pending attempts account their full held ceilings; requests become interrupted, saved partial text survives, and no unknown operation restarts automatically.

## Data and traces

Private SQLite stores prompt hashes/byte counts, responses, keys' SHA-256 digests, receipts, policies and review notes. It does not store raw prompt bodies or raw client keys. Responses can contain sensitive user data: this is not zero retention. The operator metadata download omits response text; receipts still expose response text to the local operator or the authorized project client.

OpenTelemetry records IDs, byte counts, limits, drill scenario and outcomes, not authorization headers or prompt/response bodies. OTLP is optional; use an explicit trusted local endpoint. A crash can lose unexported telemetry batches while the durable ledger remains. Per-event input is bounded to 128 KB and accumulated output to 256 KB; malformed streams finish conservatively.
