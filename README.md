# Spillway

**Inspect an AI stream as a system: admission, upstream attempts, partial answers and durable quota accounting.**

An original, AI-assisted Go gateway and React operator workspace for a deliberately bounded, local streaming chat protocol. The native demonstration runs actual Qwen3 inference through MLX; failure scenarios expose what happens when a provider fails before content, disconnects after content, omits usage or outlives its deadline.

[Recorded native walkthrough](https://semmalexx.github.io/spillway/) · [Scope](docs/SCOPE.md) · [Native verification](docs/NATIVE_VERIFICATION.json) · [Protocol](docs/PROTOCOL.md) · [Release](https://github.com/SemmAlexx/spillway/releases/tag/v1.0.0)

![Actual request bench with two upstream attempts](docs/preview.jpg)

## What works

- Separate loopback operator and client API ports; random, hashed, project-scoped client keys and reasoned key rotation.
- SQLite transactions reserve each attempt before execution. Independent per-project daily UTC quota, output ceiling, concurrency, rolling request rate and deadline.
- One fallback **before the first content delta**. Partial content is preserved and never combined with a replacement answer. Both attempted calls consume their own reservations.
- Exact-input cache scoped to project and policy version, with a TTL; completed idempotent replay preserves the original receipt. Uncertain operations return a conflict rather than running again.
- Unknown usage, cancellation, interruption and crash recovery account the full reservation. Invalid usage suspends a project until an explicit versioned operator review.
- Actual OpenTelemetry SDK spans exported as OTLP HTTP/protobuf. Receipts link trace IDs to attempts, timings and quota decisions. Prompt bodies and client secrets are excluded from metadata/telemetry.
- Request bench, searchable traffic register, versioned policy review and metadata downloads. Responses persist in the private local database for inspection/replay.

## A concrete recorded request

The synthetic reliability lab asks the model to explain why retrying after streamed content can mix two answers. The pre-content HTTP 503 drill first accounts **304 quota units** for its uncertain failed attempt, then settles the successful local fallback against its actual usage report. Inspect the two attempts and real trace phases in the walkthrough. The partial-stream drill retains actual model output with exactly one attempt.

**Quota units are local admission controls, not dollars or an upstream invoice.** The reservation formula and its limitations are in [the scope contract](docs/SCOPE.md). Primary and fallback use paths on the **same local adapter/model**; this does not demonstrate independent-provider availability.

## Run locally

Requires Go **1.27.5**, a C compiler for SQLite/CGO, Node **26.7+** and npm **11+**. Actual model inference additionally needs Apple silicon, Python **3.13**, about 2 GB available model storage and sufficient unified memory. No paid API or hosting account is needed. First dependency/checkpoint downloads need internet access.

```sh
npm ci --ignore-scripts --prefix frontend
npm run build --prefix frontend
go build -o .artifacts/bin/spillway ./cmd/spillway
```

For **actual model inference**, prepare the optional adapter in a separate terminal:

```sh
python3.13 -m venv .venv
.venv/bin/python -m pip install --require-hashes -r requirements-provider.lock
.venv/bin/python scripts/prepare_model.py
.venv/bin/python scripts/local_model.py --model-path .models/qwen3-1.7b
```

Then start the gateway from the repository root:

```sh
.artifacts/bin/spillway --provider-kind mlx
```

Open **http://127.0.0.1:8860/**. Select a project, stream a request, try a failure drill, inspect the receipt, then review the policy. Create a project or rotate its key to obtain a client secret once. Client requests use **127.0.0.1:8861**; that port does not serve operator routes. Keep the operator on loopback.

On other platforms, or to check protocol behavior without a model, run the explicit fixture instead:

```sh
go run ./cmd/protocol-fixture
# In another terminal:
.artifacts/bin/spillway --provider-kind protocol_fixture
```

The fixture identifies itself as **not AI inference**. It must not be presented as a live model demonstration. See [the user guide](docs/USER_GUIDE.md) for the complete local workflow and optional Collector setup.

## Verification

- **40 passing Go test cases including subcases / 26 top-level tests**, with the race detector: ledger admission under 20 competing requests, numerical quota assertions, midnight settlement, cache boundaries, cancellation, retries, invalid usage and overflow, key isolation, CSRF and actual protobuf export.
- **20 native checks**, including real local Qwen generation, cache and failure drills, client-key revocation, versioned review, client disconnect, actual SIGKILL/restart and an official OpenTelemetry Collector receiving matching native trace IDs without prompt bodies or secrets. See [the recorded evidence](docs/NATIVE_VERIFICATION.json).
- The [browser workflow suite](frontend/tests/workflows.spec.ts) exercises the built UI through an explicitly labeled protocol fixture. Check the [actual CI runs](https://github.com/SemmAlexx/spillway/actions) for its result; fixture tests do not measure model quality.

```sh
go test -race -count=1 ./...
go vet ./...
npm run check --prefix frontend
```

The public site is a **read-only viewer of curated native receipts**. It accepts no prompts/keys and runs no inference. The full product runs locally. Release source and walkthrough archives exclude environments, model weights, databases, secrets and toolchains.

## Boundaries and attribution

This is a completed, bounded portfolio release, built with AI assistance, using original synthetic inputs. It is not a customer engagement, production deployment, complete OpenAI-compatible SDK, internet multi-user service, commercial billing system or model-quality evaluation. There are no live paid-provider connectors, fine-tuning, Kubernetes or independent-provider HA claims. Read [the case study](docs/CASE_STUDY.md) and [scope](docs/SCOPE.md).

Original source/UI: [MIT](LICENSE). Exact dependency inventory and upstream texts: [DEPENDENCY_INVENTORY.json](docs/DEPENDENCY_INVENTORY.json), [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt). The separately downloaded [pinned Qwen checkpoint](https://huggingface.co/mlx-community/Qwen3-1.7B-4bit/blob/3b1b1768f8f8cf8351c712464f906e86c2b8269e/README.md) is Apache-2.0; no weights are redistributed.
