# Local operator guide

1. Follow README setup and start either the real MLX adapter or the explicit protocol fixture. Build the frontend and start the Go gateway. The header tells you which provider is connected. A protocol fixture is not model inference.
2. Select Documentation or create a synthetic project under Project policy. A new/rotated client key appears once. Save it privately and dismiss the dialog before screenshots. Losing it means rotate again; raw keys cannot be recovered from storage.
3. At Request bench, compose a short text question and set a bounded output cap. Stream the request. Read the answer alongside actual timing phases, upstream attempts and accounted units. Metadata downloads exclude answer/prompt bodies.
4. Try HTTP 503 before content: two attempts are visible. Try Disconnect after content: a partial answer, one attempt and full conservative accounting remain visible. Omit usage also accounts the full reservation. Slow first content demonstrates the bounded primary timeout and eligible fallback. Stop this stream demonstrates cancellation.
5. Expand Replay & cache controls. Bypass cache and use an idempotency key to inspect a completed replay. A changed/unfinished operation using that same key is refused. Return to healthy/cache-enabled mode to inspect exact-input caching.
6. Use Traffic to filter state or search request/trace IDs. Select a row to inspect its stored evidence. Requests are capped at the newest 200 per workspace view.
7. In Project policy, review daily units, output, rate, concurrency, deadline and TTL. Add a reason before saving. Stale edits conflict. A suspended usage violation requires reviewing the provider, then explicitly checking resume; this does not fix a faulty provider for you.
8. Stop/restart the gateway with the same private data path. Completed receipts remain; uncertain active attempts become interrupted and retain their full accounted ceiling. Do not delete a database to erase an uncertain upstream operation.

## Optional real traces

Install the official OpenTelemetry Collector separately. The native verification used `otelcol` **0.167.0**; no Collector binary is shipped. Start:

```sh
otelcol --config config/collector.yaml
.artifacts/bin/spillway --provider-kind mlx --otlp http://127.0.0.1:8928
```

The config accepts local OTLP HTTP/protobuf and emits detailed span metadata. Match the UI trace ID to actual Collector output. Export batches can take about one second. Keep logs private unless explicitly curating synthetic evidence.

## Reproduce native verification

With the actual model adapter on 8911 and Collector on 8928, build `.artifacts/bin/spillway`, then run `python3 scripts/verify_native.py`. It creates its own child gateway on 8862/8863 and a fresh `.artifacts/native-audit` workspace. It kills/restarts only that child for the recovery check. Existing evidence directories are preserved; choose a fresh name using `SPILLWAY_NATIVE_RUN`. It prints counts and a trace ID, never client secrets. `scripts/curate_evidence.py` is an explicit publication step only for this script's synthetic records; do not use it on customer workspaces.

## Run browser checks

Build `.artifacts/bin/spillway` and `.artifacts/bin/protocol-fixture`, build the public viewer with `node scripts/build-showcase.mjs`, install Chromium using the pinned Playwright dependency, then run `npm run test:e2e --prefix frontend`. This suite uses ports 8864–8866 and 8912, its own database, and an explicitly labeled fixture. The GitHub workflow runs the browser with the Chromium sandbox enabled. It does not download a model or call paid services.

## Troubleshooting

- Provider unavailable: start the adapter first; confirm the fixed loopback provider port. The gateway retains earlier receipts while disconnected.
- Quota/rate/concurrency rejection: inspect the actual project limits and pending receipts. Unknown attempts consume their reservation even when they failed.
- An idempotency conflict is intentional. Inspect the original receipt before deciding whether a distinct new operation is appropriate.
- An existing port or evidence directory belongs to another process/run. Choose distinct ports/data paths; do not stop unrelated apps or overwrite records.
- Apple silicon inference requires normal Metal access. Protocol-only tests can run without MLX. Do not label fixture output as a real model response.
