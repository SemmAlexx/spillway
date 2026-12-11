# Spillway: make failed AI streams explainable

## Problem and deliverable

An application can receive half an AI answer before a network failure. Retrying blindly risks mixing two answers and charging twice; treating a failed response as free also breaks quotas. Spillway demonstrates a bounded local solution: reserve durably before each attempt, distinguish pre-content failures from partial responses, settle conservatively and preserve inspectable evidence.

The delivered workflow is an original Go/SQLite gateway, an optional real MLX model adapter and a React/TypeScript request operations interface. It includes separate client credentials, reasoned policy/key changes, cache/replay boundaries, cancellation, actual crash recovery, metadata downloads and real OTLP export. The design uses a request bench and timing waterfall rather than another generic business dashboard.

## Evidence

The release's native script runs controlled synthetic requests against pinned Qwen3-1.7B inference. It verifies a successful response, zero-new-attempt cache, HTTP 503 followed by successful fallback, actual partial model text without fallback, missing usage, idempotent replay, client key revocation, quota blocking, versioned policy review, cancellation and SIGKILL/restart. An official Collector receives matching trace IDs through actual OTLP protobuf. See NATIVE_VERIFICATION.json and the public recorded receipts.

Go tests independently check admission under 20 competing requests against a two-reservation budget, midnight settlement, stale policy edits, usage violations and int64 overflow. Browser workflows exercise the built UI, file downloads and responsive views against an explicit synthetic protocol fixture. The distinction between native inference and protocol testing is intentional and visible.

## What this supports in a client conversation

Relevant implementation work: Go HTTP/SSE services, SQLite transaction design, bounded concurrency/quotas, AI routing failure semantics, request replay/caching, project-scoped API credentials, React/TypeScript operator UI and OpenTelemetry integration. These are demonstrable code and workflows, not claims of customer use or project revenue.

This case does not establish complete LiteLLM/vendor compatibility, an internet tenancy/authentication system, Kubernetes production readiness, fine-tuning/evaluation expertise or independent-provider uptime. The same local model handles both routes. Quota units are local controls rather than billing guarantees. Model text is not verified advice, and controlled timings are observations rather than performance promises.

## Authorship and delivery

Original AI-assisted portfolio work by SemmAlexx. Synthetic inputs; no client engagement or confidential code. No paid infrastructure. Full local source, setup, tests, native evidence and release archives are available. The public website is a read-only evidence viewer, with mutations/inference disabled.
