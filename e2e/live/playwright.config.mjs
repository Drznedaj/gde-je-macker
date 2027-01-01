// Story 093: Playwright settings of the live smoke check. Started by e2e/live/run.mjs (`make smoke-live`).
// Chromium only, phone and desktop size. No screenshots, traces or video: the repository and its logs are public,
// and a page of the live site can show a real post. The output folder is outside the repository.
import os from 'node:os';
import path from 'node:path';
import { defineConfig, devices } from '@playwright/test';
import { BASE, IS_LOCAL } from './target.mjs';

const CI = process.env.CI === 'true';
// In CI the browser runs in Playwright's official image (PW_TEST_CONNECT_WS_ENDPOINT, set by run.mjs): the full Chromium.
// On a Mac the installed Chrome is used. Nothing is downloaded.
const chrome = CI ? { channel: 'chromium' } : { channel: 'chrome' };
const args = ['--enable-unsafe-swiftshader', '--use-angle=swiftshader']; // WebGL for the map in headless runs
if (process.env.E2E_SPKI) args.push(`--ignore-certificate-errors-spki-list=${process.env.E2E_SPKI}`); // only when started by `make e2e`

export default defineConfig({
  testDir: '.',
  testMatch: '*.spec.mjs',
  outputDir: process.env.SMOKE_OUT || path.join(os.tmpdir(), 'gdm-smoke-results'),
  timeout: 60_000,
  expect: { timeout: 15_000 },
  fullyParallel: true,
  workers: 2,
  retries: 1, // one retry: a short network problem must not turn the run red
  forbidOnly: CI,
  reporter: [['list']],
  use: {
    baseURL: BASE,
    ignoreHTTPSErrors: IS_LOCAL, // only the throwaway stack has its own certificate; the live site is never checked loosely
    trace: 'off',
    screenshot: 'off',
    video: 'off',
    serviceWorkers: 'block', // so that every request goes through the write guard of the page
  },
  projects: [
    { name: 'phone-chrome', use: { ...devices['Pixel 5'], ...chrome, viewport: { width: 375, height: 812 }, launchOptions: { args } } },
    { name: 'desktop-chrome', use: { ...devices['Desktop Chrome'], ...chrome, viewport: { width: 1280, height: 800 }, launchOptions: { args } } },
  ],
});
