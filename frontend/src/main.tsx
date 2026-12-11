import { useState, useEffect, useRef, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import {
  ArrowRight,
  ArrowUpRight,
  Check,
  Clock,
  Code,
  Copy,
  DownloadSimple,
  GitBranch,
  Key,
  Pause,
  Play,
  Plus,
  ShieldCheck,
  Stop,
  WarningCircle,
  X,
} from "@phosphor-icons/react";
import type { Policy, Project, Receipt, Workspace } from "./types";
import "./style.css";
const showcase = import.meta.env.VITE_PUBLIC_SHOWCASE === "true";
const defaultPolicy: Policy = {
  daily_units: 4096,
  max_output: 128,
  concurrent: 2,
  requests_per_minute: 12,
  timeout_ms: 20000,
  cache_seconds: 300,
  fallback: true,
};
const initialPrompt =
  "Explain in one sentence why retrying after streamed content can mix two answers.";
const fmt = (n: number) => n.toLocaleString("en-US");
const ms = (n: number | null | undefined) =>
  n == null
    ? "—"
    : n < 1000
      ? Math.round(n) + " ms"
      : (n / 1000).toFixed(2) + " s";
const short = (s: string) => (s ? s.slice(0, 8) + "…" + s.slice(-4) : "—");
const clock = (s: string) =>
  new Date(s).toLocaleTimeString("en-GB", { hour12: false, timeZone: "UTC" });
const statusLabel = (r: Receipt) =>
  r.cache_from ? "cache hit" : r.state.replaceAll("_", " ");
let csrf = "";
let archive: Promise<{
  workspace: Workspace;
  receipts: Record<string, Receipt>;
  default_request_id: string;
}> | null = null;
async function api(path: string, method = "GET", body?: unknown): Promise<any> {
  if (showcase) {
    const s = await (archive ??= fetch("./snapshot.json").then((r) =>
      r.json(),
    ));
    if (method !== "GET")
      throw new Error(
        "Run Spillway locally to send requests or change policies.",
      );
    if (path === "/api/session") return { csrf: "" };
    if (path === "/api/workspace") return s.workspace;
    if (path.startsWith("/api/requests/"))
      return s.receipts[path.split("/")[3]];
    throw new Error("This is a read-only recorded workspace.");
  }
  const r = await fetch(path, {
    method,
    headers: {
      "Content-Type": "application/json",
      ...(method !== "GET" ? { "X-Spillway-CSRF": csrf } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await r.json();
  if (!r.ok)
    throw new Error(data.error?.message ?? "Workspace operation failed.");
  return data;
}
function Modal({
  title,
  close,
  children,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    ref.current?.showModal();
    return () => ref.current?.close();
  }, []);
  return (
    <dialog
      ref={ref}
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
      aria-labelledby="dialog-title"
    >
      <div className="dialog-heading">
        <h2 id="dialog-title">{title}</h2>
        <button
          className="icon-button"
          aria-label="Close dialog"
          onClick={close}
        >
          <X size={19} />
        </button>
      </div>
      {children}
    </dialog>
  );
}
function App() {
  const [workspace, setWorkspace] = useState<Workspace | null>(null),
    [projectID, setProjectID] = useState(""),
    [selected, setSelected] = useState<Receipt | null>(null),
    [tab, setTab] = useState("bench"),
    [prompt, setPrompt] = useState(initialPrompt),
    [maxTokens, setMaxTokens] = useState(96),
    [scenario, setScenario] = useState("healthy"),
    [bypass, setBypass] = useState(false),
    [idem, setIdem] = useState(""),
    [streaming, setStreaming] = useState(false),
    [streamText, setStreamText] = useState(""),
    [liveID, setLiveID] = useState(""),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [connectionError, setConnectionError] = useState(false),
    [stateFilter, setStateFilter] = useState("all"),
    [search, setSearch] = useState(""),
    [modal, setModal] = useState<"create" | "policy" | "rotate" | "key" | null>(
      null,
    ),
    [busy, setBusy] = useState(false),
    [policy, setPolicy] = useState<Policy>(defaultPolicy),
    [note, setNote] = useState(""),
    [name, setName] = useState(""),
    [newKey, setNewKey] = useState(""),
    [resume, setResume] = useState(false);
  const abort = useRef<AbortController | null>(null),
    selectedRef = useRef("");
  const project =
    workspace?.projects.find((p) => p.id === projectID) ??
    workspace?.projects[0];
  async function load(prefer?: string) {
    const w: Workspace = await api("/api/workspace");
    setWorkspace(w);
    setConnectionError(false);
    const pid = projectID || w.projects[0]?.id || "";
    if (!projectID) setProjectID(pid);
    let id = prefer ?? selectedRef.current;
    if (!id) id = w.requests.find((r) => r.project_id === pid)?.id ?? "";
    if (id) {
      const receipt: Receipt = await api("/api/requests/" + id);
      setSelected(receipt);
      selectedRef.current = receipt.id;
    }
  }
  useEffect(() => {
    (async () => {
      try {
        csrf = (await api("/api/session")).csrf;
        if (showcase) {
          const a = await archive!;
          selectedRef.current = a.default_request_id;
        }
        await load();
      } catch {
        setConnectionError(true);
      }
    })();
  }, []);
  useEffect(() => {
    if (showcase) return;
    const timer = setInterval(
      () => {
        load().catch(() => setConnectionError(true));
      },
      streaming ? 700 : 4000,
    );
    return () => clearInterval(timer);
  }, [projectID, streaming]);
  async function selectProject(id: string) {
    setProjectID(id);
    const p = workspace?.projects.find((p) => p.id === id);
    setMaxTokens((n) => Math.min(n, p?.policy.max_output ?? 128));
    const r = workspace?.requests.find((r) => r.project_id === id);
    selectedRef.current = r?.id ?? "";
    setSelected(r ? await api("/api/requests/" + r.id) : null);
    setError("");
    setNotice("");
  }
  async function selectReceipt(id: string) {
    try {
      setSelected(await api("/api/requests/" + id));
      selectedRef.current = id;
      setTab("bench");
    } catch (e) {
      setError((e as Error).message);
    }
  }
  async function send() {
    if (!project || streaming) return;
    setError("");
    setNotice("");
    setStreaming(true);
    setStreamText("");
    setLiveID("");
    const controller = new AbortController();
    abort.current = controller;
    let id = "";
    try {
      const response = await fetch("/api/playground", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Spillway-CSRF": csrf,
        },
        signal: controller.signal,
        body: JSON.stringify({
          project_id: project.id,
          chat: {
            model: "local-qwen",
            messages: [{ role: "user", content: prompt }],
            max_tokens: maxTokens,
            stream: true,
          },
          scenario,
          idempotency_key: idem,
          bypass_cache: bypass,
        }),
      });
      id = response.headers.get("X-Spillway-Request-ID") ?? "";
      if (id) {
        setLiveID(id);
        selectedRef.current = id;
      }
      if (!response.ok) {
        const b = await response.json();
        throw new Error(b.error?.message ?? "Request was refused.");
      }
      if (response.headers.get("X-Spillway-Replay"))
        setNotice(
          "Idempotent replay: returned the completed response without a new provider attempt.",
        );
      if (response.headers.get("X-Spillway-Cache"))
        setNotice(
          "Project cache hit: returned the earlier completed response without a new provider attempt.",
        );
      const reader = response.body!.getReader(),
        decoder = new TextDecoder();
      let buffer = "";
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const events = buffer.split("\n\n");
        buffer = events.pop() ?? "";
        for (const event of events) {
          const data = event
            .split("\n")
            .filter((l) => l.startsWith("data:"))
            .map((l) => l.slice(5).trim())
            .join("\n");
          if (!data || data === "[DONE]") continue;
          const obj = JSON.parse(data);
          if (obj.error) setError(obj.error.message);
          for (const c of obj.choices ?? [])
            if (c.delta?.content) setStreamText((t) => t + c.delta.content);
        }
      }
    } catch (e) {
      if ((e as Error).name === "AbortError")
        setNotice(
          "Stop requested. Inspect the final receipt for the accounted quota and cancellation state.",
        );
      else setError((e as Error).message);
    } finally {
      setStreaming(false);
      abort.current = null;
      try {
        await load(id || undefined);
      } catch {
        setConnectionError(true);
      }
    }
  }
  function open(mode: "create" | "policy" | "rotate") {
    if (!project && mode !== "create") return;
    setModal(mode);
    setNote("");
    setResume(false);
    setName("");
    setPolicy(project?.policy ?? defaultPolicy);
    setError("");
  }
  async function save() {
    setBusy(true);
    setError("");
    try {
      if (modal === "create") {
        const r = await api("/api/projects", "POST", { name, policy });
        setNewKey(r.key);
        setModal("key");
        setProjectID(r.project.id);
        selectedRef.current = "";
        setSelected(null);
        await load();
      } else if (modal === "rotate" && project) {
        const r = await api(
          "/api/projects/" + project.id + "/rotate-key",
          "POST",
          { version: project.version, note },
        );
        setNewKey(r.key);
        setModal("key");
        await load();
      } else if (modal === "policy" && project) {
        await api("/api/projects/" + project.id + "/policy", "PUT", {
          version: project.version,
          policy,
          note,
          resume,
        });
        setModal(null);
        setNotice("Versioned project policy saved with its review note.");
        await load();
      }
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  const currentRequests = (workspace?.requests ?? []).filter(
    (r) => r.project_id === project?.id,
  );
  const filtered = currentRequests.filter(
    (r) =>
      (stateFilter === "all" ||
        (stateFilter === "cached"
          ? !!r.cache_from
          : r.state === stateFilter)) &&
      `${r.id} ${r.trace_id} ${r.scenario}`
        .toLowerCase()
        .includes(search.toLowerCase()),
  );
  const selectedVisible =
    selected?.project_id === project?.id ? selected : null;
  const responseText = streaming ? streamText : (selectedVisible?.answer ?? "");
  const maxSpan = Math.max(
    1,
    selectedVisible?.duration_ms ?? 0,
    ...(selectedVisible?.spans ?? []).map((s) => s.start_ms + s.duration_ms),
  );
  const knownTokens =
    selectedVisible?.attempts
      .filter((a) => a.usage_known)
      .reduce((sum, a) => sum + a.input_tokens + a.output_tokens, 0) ?? 0;
  const exportHref = showcase
    ? `./evidence/${selectedVisible?.id}.json`
    : `/api/requests/${selectedVisible?.id}/evidence`;
  return (
    <>
      <header className="app-header">
        <a
          className="brand"
          href="#"
          onClick={(e) => {
            e.preventDefault();
            setTab("bench");
          }}
        >
          <span className="spill-mark" aria-hidden="true">
            <i />
            <i />
            <i />
          </span>
          spillway<span className="brand-tag">REQUEST OPERATIONS</span>
        </a>
        <nav aria-label="Workspace">
          {[
            ["bench", "Request bench"],
            ["traffic", "Traffic"],
            ["policy", "Project policy"],
            ["about", "Protocol & scope"],
          ].map(([key, label]) => (
            <button
              key={key}
              className={tab === key ? "active" : ""}
              onClick={() => setTab(key)}
            >
              {label}
            </button>
          ))}
        </nav>
        <span className="header-mode">
          <i className={workspace?.provider.ready ? "online" : "offline"} />
          {showcase ? "Recorded sample" : "Local operator"}
        </span>
      </header>
      {showcase && (
        <div className="showcase-strip">
          Recorded native model requests · Read-only evidence viewer · No
          inference runs on this website{" "}
          <a href="https://github.com/SemmAlexx/spillway#run-locally">
            Run the full gateway
            <ArrowUpRight size={14} />
          </a>
        </div>
      )}
      <main>
        <div className="context-bar">
          <div>
            <span className="context-label">PROJECT</span>
            <label className="sr-only" htmlFor="project-select">
              Active project
            </label>
            <select
              id="project-select"
              value={project?.id ?? ""}
              disabled={streaming}
              onChange={(e) => selectProject(e.target.value)}
            >
              {workspace?.projects.map((p) => (
                <option value={p.id} key={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <span className="project-version">
              POLICY v{project?.version ?? "—"}
            </span>
          </div>
          <div className="provider-state">
            <span
              className={
                workspace?.provider.ready ? "status-dot ready" : "status-dot"
              }
            />
            <span>
              {workspace?.provider.model ?? "Connecting to local adapter…"}
            </span>
            <span className="provider-kind">
              {workspace?.provider.kind ?? "unknown"}
            </span>
          </div>
        </div>
        {connectionError && (
          <div className="alert error" role="alert">
            <WarningCircle size={18} />
            <span>
              Workspace connection unavailable. Saved receipts remain in the
              local database.
            </span>
            <button
              className="text-button"
              onClick={() => load().catch(() => setConnectionError(true))}
            >
              Reconnect
            </button>
          </div>
        )}
        {error && !modal && (
          <div className="alert error" role="alert">
            <WarningCircle size={18} />
            <span>{error}</span>
            <button
              className="icon-button"
              aria-label="Dismiss error"
              onClick={() => setError("")}
            >
              <X size={17} />
            </button>
          </div>
        )}
        {notice && (
          <div className="alert notice" role="status">
            <Check size={18} />
            <span>{notice}</span>
            <button
              className="icon-button"
              aria-label="Dismiss notice"
              onClick={() => setNotice("")}
            >
              <X size={17} />
            </button>
          </div>
        )}
        {project?.suspended && (
          <div className="alert error">
            <ShieldCheck size={18} />
            <span>Project suspended: {project.suspended}</span>
            <button className="text-button" onClick={() => open("policy")}>
              Review policy
            </button>
          </div>
        )}
        {!workspace && !connectionError && (
          <div className="loading">Opening the request workspace…</div>
        )}
        {workspace && project && (
          <>
            <div className="page-title">
              <div>
                <p className="eyebrow">
                  {tab === "bench"
                    ? "01 / REQUEST BENCH"
                    : tab === "traffic"
                      ? "02 / TRAFFIC REGISTER"
                      : tab === "policy"
                        ? "03 / PROJECT POLICY"
                        : "04 / PROTOCOL & SCOPE"}
                </p>
                <h1>
                  {tab === "bench"
                    ? "One request. Every decision visible."
                    : tab === "traffic"
                      ? "Follow the requests, including the failures."
                      : tab === "policy"
                        ? "Give each project its own limits."
                        : "A small protocol. Explicit boundaries."}
                </h1>
              </div>
              <div className="quota-summary">
                <div>
                  <span>UTC DAY QUOTA</span>
                  <strong>
                    {fmt(project.used + project.held)}{" "}
                    <small>/ {fmt(project.policy.daily_units)} units</small>
                  </strong>
                </div>
                <div className="quota-meter">
                  <i
                    style={{
                      width: `${project.policy.daily_units ? Math.min(100, ((project.used + project.held) / project.policy.daily_units) * 100) : 0}%`,
                    }}
                  />
                </div>
                <p>
                  {fmt(project.used)} accounted · {fmt(project.held)} held ·{" "}
                  {project.active} active
                </p>
              </div>
            </div>
            {tab === "bench" && (
              <>
                <section className="bench-grid" aria-label="Request bench">
                  <div className="compose-pane">
                    <div className="pane-heading">
                      <span className="step-number">01</span>
                      <h2>Compose a request</h2>
                      <Code size={18} />
                    </div>
                    <label className="field-label" htmlFor="prompt">
                      Message <span>Text only · local model</span>
                    </label>
                    <textarea
                      id="prompt"
                      value={prompt}
                      onChange={(e) => setPrompt(e.target.value)}
                      maxLength={8192}
                      disabled={showcase || streaming}
                    />
                    <div className="compose-fields">
                      <label htmlFor="max-tokens">Max output tokens</label>
                      <input
                        id="max-tokens"
                        type="number"
                        min="1"
                        max={project.policy.max_output}
                        value={maxTokens}
                        disabled={showcase || streaming}
                        onChange={(e) => setMaxTokens(Number(e.target.value))}
                      />
                    </div>
                    <label className="field-label" htmlFor="scenario">
                      Local failure drill
                    </label>
                    <select
                      id="scenario"
                      value={
                        showcase
                          ? (selectedVisible?.scenario ?? scenario)
                          : scenario
                      }
                      onChange={(e) => setScenario(e.target.value)}
                      disabled={showcase || streaming}
                    >
                      <option value="healthy">Healthy route</option>
                      <option value="unavailable">
                        HTTP 503 before content
                      </option>
                      <option value="interrupt">
                        Disconnect after content
                      </option>
                      <option value="slow">Slow first content</option>
                      <option value="missing_usage">Omit usage report</option>
                    </select>
                    <p className="field-help">
                      Drills alter the local adapter path. They do not represent
                      a second independent provider.
                    </p>
                    <details className="advanced">
                      <summary>Replay & cache controls</summary>
                      <label className="field-label" htmlFor="idempotency">
                        Idempotency key{" "}
                        <span>Optional · 8–64 safe characters</span>
                      </label>
                      <input
                        id="idempotency"
                        value={idem}
                        onChange={(e) => setIdem(e.target.value)}
                        placeholder="e.g. local_trial_001"
                        disabled={showcase || streaming}
                      />
                      <label className="checkbox">
                        <input
                          type="checkbox"
                          checked={bypass}
                          onChange={(e) => setBypass(e.target.checked)}
                          disabled={showcase || streaming}
                        />
                        Bypass completed-response cache
                      </label>
                    </details>
                    <button
                      className="button primary send"
                      onClick={send}
                      disabled={
                        showcase ||
                        streaming ||
                        !prompt.trim() ||
                        maxTokens < 1 ||
                        maxTokens > project.policy.max_output ||
                        !!project.suspended
                      }
                    >
                      <Play size={16} weight="fill" />
                      Stream request
                      <ArrowRight size={17} />
                    </button>
                    {streaming && (
                      <button
                        className="button stop"
                        onClick={() => abort.current?.abort()}
                      >
                        <Stop size={15} weight="fill" />
                        Stop this stream
                      </button>
                    )}
                    <p className="compose-boundary">
                      {showcase
                        ? "Run locally to compose new requests. This page shows recorded evidence."
                        : "Prompt text is sent to the local model; request metadata stores its hash and byte count, not the prompt body."}
                    </p>
                  </div>
                  <div className="response-pane">
                    <div className="pane-heading">
                      <span className="step-number">02</span>
                      <h2>Response stream</h2>
                      <span
                        className={`stream-indicator ${streaming ? "live" : ""}`}
                      >
                        {streaming
                          ? "LIVE"
                          : selectedVisible
                            ? statusLabel(selectedVisible)
                            : "WAITING"}
                      </span>
                    </div>
                    <div className="response-meta">
                      <span>
                        {streaming
                          ? short(liveID)
                          : selectedVisible
                            ? short(selectedVisible.id)
                            : "No request selected"}
                      </span>
                      <span>
                        {selectedVisible?.provider_kind ??
                          workspace.provider.kind}
                      </span>
                    </div>
                    <div className="response-body" aria-label="Model response">
                      {responseText ? (
                        <pre>
                          {responseText}
                          {streaming && <span className="cursor" />}
                        </pre>
                      ) : (
                        <div className="response-empty">
                          <span className="empty-glyph">⌁</span>
                          <h3>
                            {streaming
                              ? "Waiting for first content…"
                              : "The answer is only half the story."}
                          </h3>
                          <p>
                            {streaming
                              ? "The gateway has admitted this request. Inspect the final receipt after it completes."
                              : "Run a request or select one below to inspect the actual stream, route attempts and accounted quota."}
                          </p>
                        </div>
                      )}
                    </div>
                    <div className="response-footer">
                      <span>
                        {selectedVisible?.cache_from ? (
                          <>
                            <Check size={14} />
                            Cached from {short(selectedVisible.cache_from)}
                          </>
                        ) : selectedVisible?.scenario &&
                          selectedVisible.scenario !== "healthy" ? (
                          <>
                            <GitBranch size={14} />
                            Explicit{" "}
                            {selectedVisible.scenario.replaceAll("_", " ")}{" "}
                            drill
                          </>
                        ) : (
                          <>
                            <ShieldCheck size={14} />
                            Local adapter · no paid API
                          </>
                        )}
                      </span>
                      <span>
                        {selectedVisible?.replays
                          ? `${selectedVisible.replays} idempotent replay${selectedVisible.replays === 1 ? "" : "s"}`
                          : "Text is model output, not verified advice."}
                      </span>
                    </div>
                    {selectedVisible?.reason && (
                      <div
                        className={`receipt-reason ${selectedVisible.state}`}
                      >
                        <span
                          className={`state-dot ${selectedVisible.state}`}
                        />
                        {selectedVisible.reason}
                      </div>
                    )}
                  </div>
                  <div className="trace-pane">
                    <div className="pane-heading">
                      <span className="step-number">03</span>
                      <h2>Inspect the path</h2>
                      <GitBranch size={18} />
                    </div>
                    {selectedVisible ? (
                      <>
                        <div className="trace-measures">
                          <div>
                            <span>FIRST CONTENT</span>
                            <strong>
                              {ms(selectedVisible.first_token_ms)}
                            </strong>
                          </div>
                          <div>
                            <span>WHOLE REQUEST</span>
                            <strong>{ms(selectedVisible.duration_ms)}</strong>
                          </div>
                        </div>
                        <div className="trace-axis">
                          <span>0</span>
                          <span>{ms(maxSpan)}</span>
                        </div>
                        <div
                          className="waterfall"
                          aria-label="Measured request phases"
                        >
                          {selectedVisible.spans.map((s, i) => (
                            <div className="span-row" key={s.span_id + "_" + i}>
                              <div>
                                <span>{s.name}</span>
                                <small>{ms(s.duration_ms)}</small>
                              </div>
                              <div className="span-track">
                                <i
                                  className={
                                    s.outcome === "ok" ||
                                    s.outcome === "completed"
                                      ? "ok"
                                      : "failed"
                                  }
                                  style={{
                                    left: `${(s.start_ms / maxSpan) * 100}%`,
                                    width: `${Math.max(1, (s.duration_ms / maxSpan) * 100)}%`,
                                  }}
                                />
                              </div>
                            </div>
                          ))}
                          {!selectedVisible.spans.length && (
                            <p className="muted">
                              No completed timing phases were recorded for this
                              receipt.
                            </p>
                          )}
                        </div>
                        <div className="attempts">
                          <p className="eyebrow">UPSTREAM ATTEMPTS</p>
                          {selectedVisible.attempts.map((a) => (
                            <div className="attempt" key={a.id}>
                              <span className="attempt-index">{a.number}</span>
                              <div>
                                <strong>
                                  {a.route}
                                  <span
                                    className={
                                      "http-code " +
                                      (a.http_status === 200 ? "good" : "bad")
                                    }
                                  >
                                    {a.http_status || "—"}
                                  </span>
                                </strong>
                                <small>
                                  {a.usage_known
                                    ? `${a.input_tokens} input + ${a.output_tokens} output tokens`
                                    : "Usage unknown · full reservation"}
                                </small>
                              </div>
                              <span>
                                {fmt(a.accounted)}
                                <small>units</small>
                              </span>
                            </div>
                          ))}
                          {!selectedVisible.attempts.length && (
                            <p className="muted">
                              {selectedVisible.cache_from
                                ? "Cache served the existing response. No upstream attempt."
                                : "No upstream attempt was started."}
                            </p>
                          )}
                        </div>
                        <div className="trace-accounting">
                          <span>ACCOUNTED QUOTA</span>
                          <strong>
                            {fmt(selectedVisible.accounted)}{" "}
                            <small>units</small>
                          </strong>
                          <p>
                            {selectedVisible.cache_from
                              ? "Cache hit: no new upstream execution or quota reservation."
                              : !selectedVisible.attempts.length
                                ? "Admission stopped before an upstream attempt."
                                : knownTokens
                                  ? `${fmt(knownTokens)} provider-reported tokens; uncertain attempts use their full reservation.`
                                  : "Missing or uncertain usage is never treated as free."}
                          </p>
                        </div>
                        <div className="trace-id">
                          <span>OTEL TRACE ID</span>
                          <code>{selectedVisible.trace_id}</code>
                          <button
                            className="text-button"
                            onClick={() =>
                              navigator.clipboard.writeText(
                                selectedVisible.trace_id,
                              )
                            }
                          >
                            <Copy size={13} />
                            Copy trace ID
                          </button>
                        </div>
                        <a
                          className="button ghost export"
                          href={exportHref}
                          download
                        >
                          <DownloadSimple size={16} />
                          Download metadata evidence
                        </a>
                      </>
                    ) : (
                      <div className="trace-empty">
                        <GitBranch size={35} weight="light" />
                        <p>
                          Actual timings and route decisions appear here after a
                          request.
                        </p>
                        <small>No placeholder measurements.</small>
                      </div>
                    )}
                  </div>
                </section>
                <div className="bench-caption">
                  <span>
                    <ShieldCheck size={15} />
                    Quota units are local admission controls, not an upstream
                    invoice.
                  </span>
                  <span>
                    <Clock size={15} />A partial stream is never silently
                    replaced with a fallback answer.
                  </span>
                </div>
              </>
            )}
            {(tab === "bench" || tab === "traffic") && (
              <section className="traffic-section">
                <div className="section-heading">
                  <div>
                    <p className="eyebrow">THE REQUEST REGISTER</p>
                    <h2>
                      {tab === "traffic"
                        ? "All outcomes matter."
                        : "Recent traffic"}
                      <span>{currentRequests.length}</span>
                    </h2>
                  </div>
                  <div className="traffic-filters">
                    <label className="sr-only" htmlFor="request-search">
                      Search requests
                    </label>
                    <input
                      id="request-search"
                      value={search}
                      onChange={(e) => setSearch(e.target.value)}
                      placeholder="Request ID, trace or drill…"
                    />
                    <label className="sr-only" htmlFor="state-filter">
                      Filter request state
                    </label>
                    <select
                      id="state-filter"
                      value={stateFilter}
                      onChange={(e) => setStateFilter(e.target.value)}
                    >
                      <option value="all">All outcomes</option>
                      {[
                        "completed",
                        "cached",
                        "blocked",
                        "interrupted",
                        "cancelled",
                        "timed_out",
                        "failed",
                        "running",
                      ].map((s) => (
                        <option key={s} value={s}>
                          {s.replaceAll("_", " ")}
                        </option>
                      ))}
                    </select>
                  </div>
                </div>
                <div className="traffic-scroll">
                  <table className="traffic-table">
                    <thead>
                      <tr>
                        <th>REQUEST / UTC</th>
                        <th>OUTCOME</th>
                        <th>SCENARIO</th>
                        <th>FIRST CONTENT</th>
                        <th>TOTAL TIME</th>
                        <th>ACCOUNTED</th>
                        <th>TRACE</th>
                      </tr>
                    </thead>
                    <tbody>
                      {filtered.map((r) => (
                        <tr
                          key={r.id}
                          className={
                            r.id === selectedVisible?.id ? "selected" : ""
                          }
                        >
                          <td>
                            <button
                              onClick={() => selectReceipt(r.id)}
                              aria-label={`Inspect request ${r.id}`}
                            >
                              <strong>{short(r.id)}</strong>
                              <small>{clock(r.started_at)}</small>
                            </button>
                          </td>
                          <td>
                            <span
                              className={`state-pill ${r.cache_from ? "cached" : r.state}`}
                            >
                              <i />
                              {statusLabel(r)}
                            </span>
                          </td>
                          <td>{r.scenario.replaceAll("_", " ")}</td>
                          <td>{ms(r.first_token_ms)}</td>
                          <td>{ms(r.duration_ms)}</td>
                          <td>
                            <strong>{fmt(r.accounted)}</strong>
                            <small>
                              {r.held ? `${fmt(r.held)} held` : "units"}
                            </small>
                          </td>
                          <td>
                            <code>{short(r.trace_id)}</code>
                            <ArrowUpRight size={13} />
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  {!filtered.length && (
                    <div className="empty-register">
                      {currentRequests.length
                        ? "No requests match these filters."
                        : "No requests yet. Stream the first request from the bench."}
                    </div>
                  )}
                </div>
                <div className="register-footer">
                  <span>
                    {filtered.length} shown · up to 200 newest receipts per
                    workspace
                  </span>
                  <span>
                    {project.name} ·{" "}
                    {showcase ? "Recorded sample" : "Persisted in local SQLite"}
                  </span>
                </div>
              </section>
            )}
            {tab === "policy" && (
              <section className="policy-layout">
                <div className="policy-panel">
                  <div className="section-heading">
                    <div>
                      <p className="eyebrow">PROJECT / {short(project.id)}</p>
                      <h2>{project.name}</h2>
                    </div>
                    <button
                      className="button primary"
                      disabled={showcase}
                      onClick={() => open("policy")}
                    >
                      Review policy
                      <ArrowRight size={15} />
                    </button>
                  </div>
                  <div className="policy-values">
                    {[
                      [
                        "Daily quota",
                        fmt(project.policy.daily_units) + " units",
                        "Settled + held admission units, current UTC day",
                      ],
                      [
                        "Output ceiling",
                        fmt(project.policy.max_output) + " tokens",
                        "Maximum requested output per attempt",
                      ],
                      [
                        "Concurrency",
                        String(project.policy.concurrent) + " requests",
                        "Atomic active-slot admission",
                      ],
                      [
                        "Rate window",
                        String(project.policy.requests_per_minute) + " / min",
                        "Accepted requests over the preceding 60 seconds",
                      ],
                      [
                        "Whole deadline",
                        ms(project.policy.timeout_ms),
                        "Includes primary and any fallback attempt",
                      ],
                      [
                        "Response cache",
                        String(project.policy.cache_seconds) + " seconds",
                        "Exact input, project and policy version",
                      ],
                      [
                        "Safe fallback",
                        project.policy.fallback
                          ? "One attempt permitted"
                          : "Disabled",
                        "Only before upstream content is emitted",
                      ],
                    ].map(([label, value, help]) => (
                      <div key={label}>
                        <span>
                          {label}
                          <small>{help}</small>
                        </span>
                        <strong>{value}</strong>
                      </div>
                    ))}
                  </div>
                  <div className="key-control">
                    <Key size={26} />
                    <div>
                      <h3>Project client key</h3>
                      <p>
                        Revision {project.key_revision}. Only a hash is stored.
                        Rotate to obtain a new one-time secret; earlier keys
                        then fail new client authorization.
                      </p>
                    </div>
                    <button
                      className="button ghost"
                      disabled={showcase}
                      onClick={() => open("rotate")}
                    >
                      Rotate key
                    </button>
                  </div>
                  <p className="policy-boundary">
                    The client API and operator UI use separate loopback ports.
                    The local operator is an OS-local trust boundary, not an
                    internet-authenticated multi-user account.
                  </p>
                </div>
                <aside className="audit-panel">
                  <div className="section-heading">
                    <div>
                      <p className="eyebrow">VERSIONED CHANGES</p>
                      <h2>Review notes</h2>
                    </div>
                  </div>
                  <ol>
                    {workspace.audit
                      .filter((a) => a.project_id === project.id)
                      .map((a, i) => (
                        <li key={a.at + i}>
                          <span>v{a.version}</span>
                          <div>
                            <strong>{a.action.replaceAll("_", " ")}</strong>
                            <p>{a.note}</p>
                            <small>{clock(a.at)} UTC</small>
                          </div>
                        </li>
                      ))}
                  </ol>
                  <button
                    className="button ghost create-project"
                    disabled={showcase}
                    onClick={() => open("create")}
                  >
                    <Plus size={16} />
                    Create another local project
                  </button>
                </aside>
              </section>
            )}
            {tab === "about" && (
              <section className="about-grid">
                {[
                  [
                    "01",
                    "A reservation before every attempt",
                    "The gateway atomically checks quota, active slots and a rolling rate window. Each route attempt needs its own durable reservation, including fallback. Successful well-formed usage can release an unused hold; unknown outcomes account the full reservation. Units are not money.",
                  ],
                  [
                    "02",
                    "Fallback has a clear stopping point",
                    "A failed route may fall back once before upstream content. Once text has appeared, interruption ends the response instead of mixing model answers. Local drill paths share one model process; they do not demonstrate independent-provider availability.",
                  ],
                  [
                    "03",
                    "A replay is not a new generation",
                    "An idempotency key returns the original completed response only when its input matches. An unfinished operation returns a conflict. Completed-response caching is scoped to exact input, project and policy version, with a bounded TTL. Fault drills bypass cache.",
                  ],
                  [
                    "04",
                    "Recovery assumes uncertainty",
                    "A restarted process marks pending requests interrupted, accounts their held attempt ceilings and retains the partial text already saved. It does not start another upstream request automatically. Completed request receipts and policy history remain available.",
                  ],
                  [
                    "05",
                    "Trace metadata, not request bodies",
                    "Actual OpenTelemetry spans carry request/project IDs, input byte counts, limits and outcomes. Prompts and authorization keys are excluded. Responses still live in the private workspace for replay and inspection; this is not a zero-retention service. Metadata exports omit response text.",
                  ],
                  [
                    "06",
                    "A bounded local protocol",
                    "The implemented client subset accepts local-qwen, stream:true, text messages and bounded max_tokens. There are no tools, vision, live paid provider integrations, production Kubernetes deployment or fine-tuning claims. The native demo uses actual MLX inference; CI fixtures identify themselves as protocol exercisers.",
                  ],
                ].map(([n, title, text]) => (
                  <article key={n}>
                    <span>{n}</span>
                    <h2>{title}</h2>
                    <p>{text}</p>
                  </article>
                ))}
                <div className="source-links">
                  <a href="https://github.com/SemmAlexx/spillway">
                    Source, setup and verification
                    <ArrowUpRight size={16} />
                  </a>
                  <a href="https://opentelemetry.io/docs/languages/go/">
                    OpenTelemetry Go documentation
                    <ArrowUpRight size={16} />
                  </a>
                </div>
              </section>
            )}
          </>
        )}
        <footer className="app-footer">
          <span>
            SPILLWAY / v1.0 <i />
            Go gateway · Local evidence
          </span>
          <span>
            {showcase
              ? "Actual recorded synthetic requests · Read-only walkthrough"
              : "One local operator · No external orders or paid API calls"}
          </span>
          <a href="https://github.com/SemmAlexx/spillway">
            View source
            <ArrowUpRight size={12} />
          </a>
        </footer>
      </main>
      {modal && (
        <Modal
          title={
            modal === "create"
              ? "Create a local project"
              : modal === "policy"
                ? "Review the project policy"
                : modal === "rotate"
                  ? "Rotate the client key"
                  : "One-time client key"
          }
          close={() => {
            if (!busy) {
              setNewKey("");
              setModal(null);
              setError("");
            }
          }}
        >
          {error && (
            <div className="alert error" role="alert">
              <WarningCircle size={17} />
              {error}
            </div>
          )}
          {modal === "key" ? (
            <>
              <p className="modal-copy">
                This secret is shown once. It authorizes only the separate local
                client API. Keep it out of public screenshots and source files.
              </p>
              <div className="secret-key" data-testid="one-time-key">
                {newKey}
              </div>
              <button
                className="button primary"
                onClick={() => navigator.clipboard.writeText(newKey)}
              >
                <Copy size={16} />
                Copy local client key
              </button>
              <button
                className="button ghost"
                onClick={() => {
                  setNewKey("");
                  setModal(null);
                }}
              >
                I have saved it
              </button>
            </>
          ) : (
            <>
              {modal === "create" && (
                <label className="modal-label">
                  Project name
                  <input
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    maxLength={80}
                  />
                </label>
              )}
              {(modal === "create" || modal === "policy") && (
                <>
                  <div className="policy-form">
                    {[
                      ["daily_units", "Daily quota units"],
                      ["max_output", "Output token ceiling"],
                      ["concurrent", "Concurrent requests"],
                      ["requests_per_minute", "Requests per minute"],
                      ["timeout_ms", "Whole deadline ms"],
                      ["cache_seconds", "Cache TTL seconds"],
                    ].map(([key, label]) => (
                      <label key={key}>
                        {label}
                        <input
                          type="number"
                          step="1"
                          value={policy[key as keyof Policy] as number}
                          onChange={(e) =>
                            setPolicy({
                              ...policy,
                              [key]: Number(e.target.value),
                            })
                          }
                        />
                      </label>
                    ))}
                  </div>
                  <label className="checkbox">
                    <input
                      type="checkbox"
                      checked={policy.fallback}
                      onChange={(e) =>
                        setPolicy({ ...policy, fallback: e.target.checked })
                      }
                    />
                    Allow one fallback before content
                  </label>
                  {project?.suspended && modal === "policy" && (
                    <label className="checkbox">
                      <input
                        type="checkbox"
                        checked={resume}
                        onChange={(e) => setResume(e.target.checked)}
                      />
                      Resume after reviewing the usage violation
                    </label>
                  )}
                </>
              )}
              {modal === "rotate" && (
                <p className="modal-copy">
                  A new random key will be shown once. Earlier keys will no
                  longer authorize new client requests; already admitted
                  operations retain their recorded policy.
                </p>
              )}
              {modal !== "create" && (
                <label className="modal-label">
                  Review note
                  <textarea
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                    minLength={8}
                    maxLength={200}
                    placeholder="What did you review before making this change?"
                  />
                </label>
              )}
              <div className="modal-actions">
                <button
                  className="button ghost"
                  disabled={busy}
                  onClick={() => setModal(null)}
                >
                  Cancel
                </button>
                <button
                  className="button primary"
                  disabled={
                    busy ||
                    (modal === "create" ? !name.trim() : note.trim().length < 8)
                  }
                  onClick={save}
                >
                  <Check size={15} />
                  {busy
                    ? "Saving…"
                    : modal === "create"
                      ? "Create & show key"
                      : modal === "rotate"
                        ? "Rotate & show key"
                        : "Save policy review"}
                </button>
              </div>
            </>
          )}
        </Modal>
      )}
    </>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
