# Spillway 1.0 scope

An original, AI-assisted local Go gateway for a bounded OpenAI-style streaming chat protocol. Separate loopback-only operator and client API ports; generated, hashed per-project client keys; atomic per-project quota reservations, concurrent-request limits and a rolling request-rate window; safe pre-content fallback; exact-input project/policy-scoped cache; idempotent completed-response replay; explicit interruption/cancellation; crash recovery with conservative accounting; inspectable receipts and actual OpenTelemetry export.

The local native demonstration uses real Qwen3-1.7B inference through an MLX adapter. Explicit protocol fixtures/fault proxies test failures separately. CI protocol fixtures are not represented as AI inference. The public static walkthrough shows actual recorded evidence and does not generate model responses or accept secrets.

## Accounting contract

Quota units are admission/accounting controls, not currency or an upstream invoice. Each upstream attempt reserves a conservative bound: UTF-8 message bytes + 64 framing units per message + 64 fixed units + maximum output tokens. A successful, well-formed usage report may settle within that bound. Failed, interrupted, cancelled, missing-usage and crash-recovered attempts conservatively account their full reservation. A usage report exceeding the bound suspends the project pending explicit operator review. No claim of a mathematically guaranteed external-provider token bill is made.

An attempt cannot start without its own durable reservation. A fallback consumes another reservation; it never assumes that a failed attempt was free. The current UTC day's settled + held units cannot exceed its configured admission cap. Existing reservations settle against their original UTC day even when completion crosses midnight. Recovery marks interrupted requests; it never automatically repeats an uncertain upstream operation.

## Explicit boundaries

- One local operator, not internet-hosted administration or authenticated multi-user RBAC. Project keys authorize client APIs only; the operator port is a separate OS-local trust boundary.
- One real local model adapter and explicit local fault scenarios, not verified live OpenAI/Anthropic/Bedrock integrations, Kubernetes production, independent-provider HA, model fine-tuning or comprehensive AI-safety protection.
- `stream:true`, text-only system/user/assistant messages, fixed deterministic sampling, bounded input/output and one fallback attempt. No tools, vision, embeddings or complete vendor SDK compatibility.
- Responses are stored in the private SQLite workspace for review, replay and bounded TTL cache. Prompt bodies and authorization headers are excluded from persisted request metadata and OpenTelemetry; response text can still contain user data. This is not a zero-retention service.
- Synthetic public projects/prompts only. No real customer systems, paid API calls, cloud hosting, external messages, private model weights, live credentials or changes to excluded original projects.

Release requires numerical/ledger concurrency and HTTP/SSE integration checks, complete browser workflows, real native local-model/OTLP and restart evidence, readable responsive screens, original notices and exact dependency review, source/history secret scans, filtered archives and byte-verified publication.
