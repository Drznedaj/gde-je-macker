// Story 093: proof that the live smoke check really catches things. NOT part of `make smoke-live` (run.mjs runs smoke.spec.mjs only).
// Run it on the throwaway stack, which is the only place where it may write (it seeds one post there):
//   make e2e E2E_ARGS="--config live/playwright.config.mjs" SMOKE_SELFTEST=1
// It starts the smoke suite again, in child processes, with SMOKE_BREAK set, and checks what came out.
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import { IS_LOCAL, BREAK } from './target.mjs';
import { createPost, waitPublic } from '../lib/api.mjs';

const E2E = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const CLI = path.join(E2E, 'node_modules', '@playwright', 'test', 'cli.js');

function smoke(mode) {
  const out = fs.mkdtempSync(path.join(os.tmpdir(), 'gdm-smoke-self-'));
  const r = spawnSync(process.execPath, [CLI, 'test', '--config', 'live/playwright.config.mjs', 'smoke.spec.mjs', '--project=phone-chrome', '--retries=0'], {
    cwd: E2E, encoding: 'utf8', timeout: 240_000,
    env: { ...process.env, SMOKE_BREAK: mode, SMOKE_OUT: out, SMOKE_SELFTEST: '' },
  });
  fs.rmSync(out, { recursive: true, force: true });
  return { code: r.status, out: `${r.stdout}\n${r.stderr}` };
}

test.describe.configure({ mode: 'serial' });
test.skip(!process.env.SMOKE_SELFTEST || !!BREAK || !IS_LOCAL, 'self-test: only on the throwaway stack, with SMOKE_SELFTEST=1');
test.setTimeout(900_000);
test.beforeEach(({}, testInfo) => { test.skip(testInfo.project.name !== 'desktop-chrome', 'one project is enough for the self-test'); });

test('the smoke check is green on a healthy site with a post, and post page check really ran', async ({ request }) => {
  const post = await createPost(request, { body: { name: 'Selftest', description: 'Smoke self-test post' } });
  await waitPublic(request, post.id);
  const r = smoke('');
  console.log(r.out);
  expect(r.code, 'healthy run is green').toBe(0);
  expect(r.out).toContain('SMOKE: post page checked');
});

test('red proof 1: a write that is not statistics is caught', async () => {
  const r = smoke('write');
  console.log(r.out);
  expect(r.code, 'the run must be red').not.toBe(0);
  expect(r.out).toContain('the page tried to send a write request');
  expect(r.out).toContain('POST /api/v1/posts');
});

test('statistics are blocked and are not an error', async () => {
  const r = smoke('stats');
  console.log(r.out);
  expect(r.code, 'the run stays green').toBe(0);
  expect(r.out).toContain('SMOKE: the statistics request was blocked');
});

test('red proof 2: a missing page fails the run', async () => {
  const r = smoke('missing');
  console.log(r.out);
  expect(r.code, 'the run must be red').not.toBe(0);
  expect(r.out).toContain('/terms/ answers 200');
});
