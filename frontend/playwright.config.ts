import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: "./tests",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 30000,
  reporter: [
    ["list"],
    ["json", { outputFile: "../.artifacts/browser-results.json" }],
  ],
  use: {
    baseURL: "http://127.0.0.1:8864",
    viewport: { width: 1440, height: 1000 },
    headless: true,
    launchOptions: { chromiumSandbox: true },
    trace: "retain-on-failure",
  },
  webServer: [
    {
      command: "cd .. && .artifacts/bin/protocol-fixture --port 8912",
      url: "http://127.0.0.1:8912/health",
      reuseExistingServer: false,
    },
    {
      command:
        "cd .. && .artifacts/bin/spillway --admin-port 8864 --client-port 8865 --provider-port 8912 --provider-kind protocol_fixture --data .artifacts/browser/workspace.sqlite",
      url: "http://127.0.0.1:8864/api/health",
      reuseExistingServer: false,
    },
    {
      command:
        "cd .. && python3 -m http.server 8866 --bind 127.0.0.1 --directory .artifacts/showcase-site",
      url: "http://127.0.0.1:8866",
      reuseExistingServer: false,
    },
  ],
});
