// Playwright settings (story 092, ADR 0012). Started by `make e2e` (run.mjs), which sets the E2E_* variables.
// On a Mac the installed Google Chrome is used (channel 'chrome'); nothing is downloaded. In CI (CI=true) the browsers run in
// Playwright's official image, reached through PW_TEST_CONNECT_WS_ENDPOINT (story 101), and the iPhone project runs there too.
import { defineConfig, devices } from '@playwright/test';

const CI = process.env.CI === 'true';
const baseURL = process.env.E2E_BASE_URL;
if (!baseURL && !process.argv.includes('--list')) throw new Error('E2E_BASE_URL is not set: run the tests with `make e2e`, which starts the stack.');
if (baseURL && !/^https:\/\/localhost:\d+$/.test(baseURL)) throw new Error(`E2E_BASE_URL must be https://localhost:<port>, got ${baseURL}`);

// In CI: channel 'chromium' is the full Chromium (new headless mode), which has push, notifications and service workers like Chrome;
// the default headless shell lacks them.
const chrome = CI ? { channel: 'chromium' } : { channel: 'chrome' };
// WebGL for the map in headless runs; and trust of this stack's own CA (by its key hash), which Chrome needs to register a service worker.
const launchOptions = { args: ['--enable-unsafe-swiftshader', '--use-angle=swiftshader', `--ignore-certificate-errors-spki-list=${process.env.E2E_SPKI ?? ''}`] };

export default defineConfig({
  testDir: './tests',
  outputDir: './test-results',
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: true,
  workers: CI ? 2 : 4,
  retries: CI ? 1 : 0, // a test that passes only on the retry is reported as flaky
  forbidOnly: CI,
  reporter: CI ? [['list'], ['github'], ['html', { open: 'never' }]] : [['list']],
  use: {
    baseURL,
    ignoreHTTPSErrors: true, // Caddy's internal certificate, this stack only
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    video: 'off',
    serviceWorkers: 'allow',
  },
  projects: [
    {
      name: 'phone-chrome',
      use: { ...devices['Pixel 5'], ...chrome, viewport: { width: 375, height: 812 }, launchOptions },
    },
    {
      name: 'desktop-chrome',
      use: { ...devices['Desktop Chrome'], ...chrome, viewport: { width: 1280, height: 800 }, launchOptions },
    },
    // WebKit has no push and no CDP: it runs everything that is not tagged @chromium-only.
    ...(CI || process.env.E2E_WEBKIT === '1'
      ? [{ name: 'iphone-webkit', grepInvert: /@chromium-only/, use: { ...devices['iPhone 13'] } }]
      : []),
  ],
});
