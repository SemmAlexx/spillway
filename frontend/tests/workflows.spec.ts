import { test, expect, type Page } from "@playwright/test";
const policy = {
  daily_units: 10000,
  max_output: 128,
  concurrent: 2,
  requests_per_minute: 120,
  timeout_ms: 20000,
  cache_seconds: 300,
  fallback: true,
};
let pid = "",
  key = "",
  csrf = "";
test.beforeEach(async ({ page, request }, info) => {
  const session = await request.get("/api/session");
  csrf = (await session.json()).csrf;
  const r = await request.post("/api/projects", {
    headers: { "X-Spillway-CSRF": csrf },
    data: { name: `Browser scenario ${info.testId}`, policy },
  });
  expect(r.ok()).toBeTruthy();
  const data = await r.json();
  pid = data.project.id;
  key = data.key;
  await page.goto("/");
  await page.getByLabel("Active project").selectOption(pid);
  await expect(
    page.getByRole("heading", { name: "One request. Every decision visible." }),
  ).toBeVisible();
});
async function send(page: Page, scenario = "healthy") {
  await page.getByLabel("Local failure drill").selectOption(scenario);
  await page
    .getByRole("button", { name: "Stream request", exact: true })
    .click();
  await expect(page.locator(".receipt-reason")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Stream request", exact: true }),
  ).toBeEnabled();
}
async function receipt(page: Page) {
  const href = await page
    .getByRole("link", { name: "Download metadata evidence" })
    .getAttribute("href");
  return (await page.request.get(href!.replace("/evidence", ""))).json();
}
test("stream text, inspect actual timing, download metadata without bodies", async ({
  page,
}) => {
  await send(page);
  await expect(page.getByLabel("Model response")).toContainText(
    "Protocol fixture response.",
  );
  const r = await receipt(page);
  expect(r.provider_kind).toBe("protocol_fixture");
  expect(r.accounted).toBe(18);
  expect(r.spans.length).toBeGreaterThanOrEqual(3);
  const download = page.waitForEvent("download");
  await page.getByRole("link", { name: "Download metadata evidence" }).click();
  const file = await download;
  expect(await file.path()).toBeTruthy();
  const data = await (
    await page.request.get("/api/requests/" + r.id + "/evidence")
  ).json();
  expect(data.receipt.answer).toBe("");
  expect(JSON.stringify(data)).not.toContain(key);
});
test("completed cache has no attempt or charge", async ({ page }) => {
  await send(page);
  const first = await receipt(page);
  await send(page);
  const second = await receipt(page);
  expect(second.cache_from).toBe(first.id);
  expect(second.attempts).toHaveLength(0);
  expect(second.accounted).toBe(0);
  await expect(page.locator(".trace-accounting")).toContainText(
    "Cache hit: no new upstream",
  );
});
test("pre-content failure accounts both reservations and falls back", async ({
  page,
}) => {
  await send(page, "unavailable");
  const r = await receipt(page);
  expect(r.state).toBe("completed");
  expect(r.attempts).toHaveLength(2);
  expect(r.attempts[0].http_status).toBe(503);
  expect(r.accounted).toBe(r.attempts[0].reserved + 18);
});
test("partial content remains visible and never falls back", async ({
  page,
}) => {
  await send(page, "interrupt");
  const r = await receipt(page);
  expect(r.state).toBe("interrupted");
  expect(r.attempts).toHaveLength(1);
  expect(r.answer).toBe("Protocol fixture ");
  expect(r.accounted).toBe(r.attempts[0].reserved);
});
test("stop button cancels a real in-flight request", async ({ page }) => {
  await page.getByLabel("Local failure drill").selectOption("slow");
  await page
    .getByRole("button", { name: "Stream request", exact: true })
    .click();
  await expect
    .poll(async () => {
      const w = await (await page.request.get("/api/workspace")).json();
      return w.requests.find((r: any) => r.project_id === pid)?.state;
    })
    .toBe("running");
  await page
    .getByRole("button", { name: "Stop this stream", exact: true })
    .click();
  await expect
    .poll(async () => {
      const w = await (await page.request.get("/api/workspace")).json();
      return w.requests.find((r: any) => r.project_id === pid)?.state;
    })
    .toBe("cancelled");
  const w = await (await page.request.get("/api/workspace")).json();
  expect(w.projects.find((p: any) => p.id === pid).held).toBe(0);
});
test("missing usage accounts the full hold", async ({ page }) => {
  await send(page, "missing_usage");
  const r = await receipt(page);
  expect(r.state).toBe("completed");
  expect(r.accounted).toBe(r.attempts[0].reserved);
  expect(r.attempts[0].usage_known).toBe(false);
});
test("idempotent retry replays exactly one completed attempt", async ({
  page,
}) => {
  await page.getByText("Replay & cache controls", { exact: true }).click();
  await page.getByLabel("Idempotency key").fill("browser_replay_001");
  await page.getByLabel("Bypass completed-response cache").check();
  await send(page);
  const first = await receipt(page);
  await send(page);
  const r = await receipt(page);
  expect(r.id).toBe(first.id);
  expect(r.replays).toBe(1);
  expect(r.attempts).toHaveLength(1);
  expect(r.spans).toEqual(first.spans);
});
test("changed input cannot reuse an idempotency key", async ({ page }) => {
  await page.getByText("Replay & cache controls", { exact: true }).click();
  await page.getByLabel("Idempotency key").fill("browser_conflict_001");
  await send(page);
  await page
    .getByLabel("Message Text only")
    .fill("A different synthetic question.");
  await send(page);
  await expect(page.getByRole("alert")).toContainText("different input");
});
test("create a project and close the one-time key", async ({ page }) => {
  await page
    .getByRole("button", { name: "Project policy", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Create another local project", exact: true })
    .click();
  await page.getByLabel("Project name").fill("UI created project");
  await page.getByRole("button", { name: "Create & show key" }).click();
  await expect(page.getByTestId("one-time-key")).toHaveText(/^spwy_/);
  await page.getByRole("button", { name: "I have saved it" }).click();
  await expect(page.getByTestId("one-time-key")).toHaveCount(0);
  await expect(page.getByLabel("Active project")).toHaveValue(/prj_/);
});
test("policy requires a review note and persists version", async ({ page }) => {
  await page
    .getByRole("button", { name: "Project policy", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Review policy", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Save policy review" }),
  ).toBeDisabled();
  await page.getByLabel("Daily quota units").fill("9000");
  await page
    .getByLabel("Review note")
    .fill("Reviewed the synthetic project quota.");
  await page.getByRole("button", { name: "Save policy review" }).click();
  await expect(page.locator(".project-version")).toContainText("v2");
  const w = await (await page.request.get("/api/workspace")).json();
  expect(w.projects.find((p: any) => p.id === pid).policy.daily_units).toBe(
    9000,
  );
  expect(
    w.audit.some(
      (a: any) =>
        a.project_id === pid &&
        a.note === "Reviewed the synthetic project quota.",
    ),
  ).toBe(true);
});
test("key rotation revokes the former client credential", async ({ page }) => {
  await page
    .getByRole("button", { name: "Project policy", exact: true })
    .click();
  await page.getByRole("button", { name: "Rotate key", exact: true }).click();
  await page
    .getByLabel("Review note")
    .fill("Rotating the synthetic test client key.");
  await page.getByRole("button", { name: "Rotate & show key" }).click();
  const next = await page.getByTestId("one-time-key").innerText();
  await page.getByRole("button", { name: "I have saved it" }).click();
  const get = (k: string) =>
    page.request.get("http://127.0.0.1:8865/v1/models", {
      headers: { Authorization: "Bearer " + k },
    });
  expect((await get(key)).status()).toBe(401);
  expect((await get(next)).status()).toBe(200);
});
test("quota block shows no upstream attempt", async ({ page, request }) => {
  await request.put("/api/projects/" + pid + "/policy", {
    headers: { "X-Spillway-CSRF": csrf },
    data: {
      version: 1,
      policy: { ...policy, daily_units: 100 },
      note: "Bound the admission check to 100 units.",
      resume: false,
    },
  });
  await page.reload();
  await page.getByLabel("Active project").selectOption(pid);
  await send(page);
  const r = await receipt(page);
  expect(r.state).toBe("blocked");
  expect(r.attempts).toHaveLength(0);
  expect(r.accounted).toBe(0);
  await expect(page.locator(".trace-accounting")).toContainText(
    "Admission stopped",
  );
});
test("traffic search, filter and inspect use stored receipts", async ({
  page,
}) => {
  await send(page);
  const healthy = await receipt(page);
  await send(page, "interrupt");
  await page.getByRole("button", { name: "Traffic", exact: true }).click();
  await page.getByLabel("Filter request state").selectOption("interrupted");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByLabel("Filter request state").selectOption("all");
  await page.getByLabel("Search requests").fill(healthy.id);
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page
    .getByRole("button", { name: "Inspect request " + healthy.id, exact: true })
    .click();
  await expect(page.getByLabel("Model response")).toContainText(
    "Protocol fixture response.",
  );
});
test("unfinished idempotent operation is not retried", async ({ page }) => {
  await page.getByText("Replay & cache controls", { exact: true }).click();
  await page.getByLabel("Idempotency key").fill("browser_unfinished_001");
  await send(page, "interrupt");
  const first = await receipt(page);
  await send(page, "interrupt");
  await expect(page.getByRole("alert")).toContainText("will not be repeated");
  const r = await receipt(page);
  expect(r.id).toBe(first.id);
  expect(r.attempts).toHaveLength(1);
});
test("all four views fit four viewport widths", async ({ page }) => {
  for (const width of [360, 390, 768, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    for (const name of [
      "Request bench",
      "Traffic",
      "Project policy",
      "Protocol & scope",
    ]) {
      await page.getByRole("button", { name, exact: true }).click();
      await expect(page.locator("h1")).toBeVisible();
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth + 1,
        ),
        `${width}px: ${name}`,
      ).toBe(true);
    }
  }
});
test("public native evidence is read-only, inspectable and downloadable", async ({
  page,
}) => {
  await page.goto("http://127.0.0.1:8866/");
  await expect(
    page.getByRole("button", { name: "Stream request", exact: true }),
  ).toBeDisabled();
  await expect(page.locator(".showcase-strip")).toContainText(
    "No inference runs on this website",
  );
  await expect(page.getByLabel("Model response")).not.toContainText(
    "Protocol fixture",
  );
  const response = await page.request.get(
    "http://127.0.0.1:8866/snapshot.json",
  );
  const snapshot = await response.json();
  expect(snapshot.workspace.provider.kind).toBe("mlx");
  expect(snapshot.receipts[snapshot.default_request_id].attempts).toHaveLength(
    2,
  );
  const download = page.waitForEvent("download");
  await page.getByRole("link", { name: "Download metadata evidence" }).click();
  expect(await (await download).path()).toBeTruthy();
});
