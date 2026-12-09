import { defineConfig } from "@playwright/test";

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
  testMatch: "governance-oidc.e2e.ts",
  fullyParallel: false,
  workers: 1,
  timeout: 120_000,
  retries: 0,
  reporter: "list",
  use: {
    baseURL: "http://127.0.0.1:15174",
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    ...(process.env.CI ? {} : { channel: "chrome" }),
  },
  webServer: [
    {
      command:
        "KUPILOT_API_ADDRESS=127.0.0.1:18088 KUPILOT_AUTH_MODE=oidc OIDC_ISSUER=http://127.0.0.1:18081/dex OIDC_CLIENT_ID=kupilot-web KUPILOT_CORS_ALLOWED_ORIGIN=http://127.0.0.1:15174 go run ./cmd/api-server",
      cwd: "../..",
      url: "http://127.0.0.1:18088/healthz",
      reuseExistingServer: false,
      timeout: 120_000,
    },
    {
      command:
        "VITE_API_BASE_URL=http://127.0.0.1:18088/api/v1 VITE_AUTH_MODE=oidc VITE_OIDC_ISSUER=http://127.0.0.1:18081/dex VITE_OIDC_CLIENT_ID=kupilot-web pnpm exec vite --host 127.0.0.1 --port 15174",
      cwd: ".",
      url: "http://127.0.0.1:15174",
      reuseExistingServer: false,
      timeout: 120_000,
    },
  ],
});
