import { defineConfig } from '@playwright/test';

// End-to-end tests against a real server, database and web client.
// global-setup starts a throwaway PostgreSQL container, the Go server and Vite;
// global-teardown stops them. Run with `make e2e` (needs Docker, Go and Node).
// PW_CHROMIUM_PATH points at a local Chromium when the bundled one isn't installed.
export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  workers: 1,
  timeout: 60_000,
  expect: { timeout: 8_000 },
  reporter: [['list']],
  globalSetup: './global-setup.ts',
  globalTeardown: './global-teardown.ts',
  use: {
    baseURL: 'http://localhost:5174',
    locale: 'en-US',
    viewport: { width: 1360, height: 860 },
    launchOptions: process.env.PW_CHROMIUM_PATH ? { executablePath: process.env.PW_CHROMIUM_PATH } : {},
    trace: 'retain-on-failure',
  },
});
