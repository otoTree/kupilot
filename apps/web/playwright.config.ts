import { defineConfig, devices } from "@playwright/test";

const e2eAPIAddress = "127.0.0.1:18082";
const e2eWebURL = "http://127.0.0.1:15174";

for (const key of [
  "http_proxy",
  "https_proxy",
  "all_proxy",
  "HTTP_PROXY",
  "HTTPS_PROXY",
  "ALL_PROXY",
])
  delete process.env[key];
process.env.NO_PROXY = "127.0.0.1,localhost,::1";
process.env.no_proxy = process.env.NO_PROXY;

export default defineConfig({
  testDir: "./e2e",
  testMatch: "**/*.e2e.ts",
  testIgnore: "governance-oidc.e2e.ts",
  fullyParallel: false,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? "github" : "list",
  projects: [
    {
      name: "desktop-chromium",
      use: { viewport: { width: 1440, height: 900 } },
    },
    { name: "mobile-chromium", use: { ...devices["Pixel 7"] } },
  ],
  use: {
    baseURL: e2eWebURL,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    ...(process.env.CI ? {} : { channel: "chrome" }),
  },
  webServer: [
    {
      command: `make db-migrate && KUPILOT_API_ADDRESS=${e2eAPIAddress} KUPILOT_CORS_ALLOWED_ORIGIN=${e2eWebURL} KUPILOT_AUTH_MODE=${process.env.E2E_AUTH_MODE || "dev"} go run ./cmd/api-server`,
      cwd: "../..",
      url: `http://${e2eAPIAddress}/healthz`,
      reuseExistingServer: false,
      timeout: 120_000,
    },
    {
      command: `VITE_API_BASE_URL=http://${e2eAPIAddress}/api/v1 VITE_AUTH_MODE=${process.env.E2E_AUTH_MODE || "dev"} pnpm exec vite --host 127.0.0.1 --port 15174 --strictPort`,
      cwd: ".",
      url: e2eWebURL,
      reuseExistingServer: false,
      timeout: 120_000,
    },
  ],
});
