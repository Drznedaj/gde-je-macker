// `make smoke-live` (story 093): the read-only look at the live site with a real browser.
//   SMOKE_URL   the address (default https://gdejemacker.rs)
// In CI (deploy.yml) the browser runs in Playwright's official image, started here; nothing is downloaded, and the container
// has no Docker socket and no secret. Set SMOKE_BROWSER_IMAGE (image@digest) and SMOKE_PW_DIR (a copy of playwright-core).
// Without SMOKE_BROWSER_IMAGE (a Mac) the installed Chrome is used.
// Extra arguments go to Playwright:  node live/run.mjs --project=phone-chrome
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const E2E = path.resolve(HERE, '..');
const url = (process.env.SMOKE_URL || 'https://gdejemacker.rs').replace(/\/+$/, '');
if (!/^https:\/\/[a-z0-9.-]+(:\d+)?$/i.test(url)) { console.error('[smoke] SMOKE_URL must look like https://host'); process.exit(2); }
console.log(`[smoke] looking at ${new URL(url).host} (read only)`);

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const docker = (args) => new Promise((ok) => {
  const p = spawn('docker', args, { stdio: ['ignore', 'pipe', 'pipe'] });
  let out = ''; let err = '';
  p.stdout.on('data', (d) => { out += d; });
  p.stderr.on('data', (d) => { err += d; });
  p.on('error', (e) => ok({ code: 127, out, err: String(e) }));
  p.on('close', (code) => ok({ code, out, err }));
});
const freePort = () => new Promise((ok, bad) => {
  const s = net.createServer();
  s.once('error', bad);
  s.listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); });
});

let container = '';
let cfgDir = '';
async function cleanup() {
  if (container) { await docker(['rm', '-f', container]); container = ''; }
  if (cfgDir) { fs.rmSync(cfgDir, { recursive: true, force: true }); cfgDir = ''; }
}
for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(sig, () => { cleanup().finally(() => process.exit(130)); });

// Same idea as startBrowserContainer in e2e/run.mjs: the browser is launched in the image (launchServer), the tests stay here.
async function startBrowser(image) {
  const pwDir = process.env.SMOKE_PW_DIR;
  if (!pwDir) throw new Error('SMOKE_BROWSER_IMAGE needs SMOKE_PW_DIR');
  const port = await freePort();
  cfgDir = fs.mkdtempSync(path.join(os.tmpdir(), 'gdm-smoke-'));
  fs.chmodSync(cfgDir, 0o755); // the container user must be able to read it
  const options = { headless: true, channel: 'chromium', args: ['--enable-unsafe-swiftshader', '--use-angle=swiftshader'], host: '127.0.0.1', port, wsPath: 'pw' };
  fs.writeFileSync(path.join(cfgDir, 'launch.cjs'), [
    "const pw = require('/pw');",
    `pw.chromium.launchServer(${JSON.stringify(options)}).then((s) => console.log('browser server', s.wsEndpoint()), (e) => { console.error(e); process.exit(1); });`,
    '',
  ].join('\n'));
  console.log(`[smoke] starting chromium in ${image.split('@')[0]}`);
  const r = await docker(['run', '-d', '--init', '--ipc=host', '--network', 'host', '--user', 'pwuser', '--label', 'gdm-smoke=1',
    '-v', `${pwDir}:/pw:ro`, '-v', `${cfgDir}:/cfg:ro`, image, 'node', '/cfg/launch.cjs']);
  if (r.code !== 0) throw new Error(`could not start the browser container: ${r.err.trim()}`);
  container = r.out.trim();
  for (let i = 0; ; i++) {
    const up = await new Promise((ok) => { const s = net.connect(port, '127.0.0.1', () => { s.end(); ok(true); }); s.on('error', () => ok(false)); });
    if (up) break;
    if (i >= 60) { const l = await docker(['logs', container]); console.error((l.out + l.err).split('\n').slice(-15).join('\n')); throw new Error('timed out waiting for the browser server'); }
    await sleep(500);
  }
  return `ws://127.0.0.1:${port}/pw`;
}

async function main() {
  const env = { ...process.env, SMOKE_URL: url };
  if (process.env.SMOKE_BROWSER_IMAGE) env.PW_TEST_CONNECT_WS_ENDPOINT = await startBrowser(process.env.SMOKE_BROWSER_IMAGE);
  const bin = path.join(E2E, 'node_modules', '@playwright', 'test', 'cli.js');
  const pw = spawn(process.execPath, [bin, 'test', '--config', 'live/playwright.config.mjs', 'smoke.spec.mjs', ...process.argv.slice(2)], { cwd: E2E, env, stdio: 'inherit' });
  return new Promise((ok) => pw.on('close', (c) => ok(c ?? 1)));
}

main()
  .then((code) => { process.exitCode = code; })
  .catch((e) => { console.error('[smoke]', e.message); process.exitCode = 1; })
  .finally(async () => { await cleanup(); process.exit(process.exitCode ?? 0); });
