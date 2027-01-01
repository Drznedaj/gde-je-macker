// `make e2e`: starts a throwaway stack, runs the Playwright tests, and always removes the stack again.
//
//   Postgres + PostGIS (docker, compose project gdm-t-e2e-*, free port on 127.0.0.1)
//   Caddy with the real deploy/Caddyfile (docker, https://localhost:<free port>, internal certificate)
//   the Go server built with -tags e2e (on the host, ENV=test) with a fake AI and a fake push service
//
// Never touches the dev database (port 5432) or production. Refuses to run when SITE_URL is not localhost.
// Extra arguments go to Playwright:  node run.mjs --grep 088
import { spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import tls from 'node:tls';
import { fileURLToPath } from 'node:url';
import { startFakeAI, startFakePush } from './lib/fakes.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(HERE, '..');
const STACK = path.join(HERE, '.stack');
const SERVER_LOG = path.join(STACK, 'server.log');
const TOKENS = path.join(STACK, 'tokens.txt');
const PREFIX = 'gdm-t-e2e-';
const ADMIN_USER = 'e2e-admin';
const ADMIN_PASS = crypto.randomBytes(9).toString('hex');
const ADMIN_TOKEN = crypto.randomBytes(24).toString('hex');

const log = (...a) => console.log('[e2e]', ...a);
const die = (msg) => { throw new Error(msg); }; // main() catches it, so the stack is always cleaned up

// ---- safety: only a local machine, only localhost ----
function requireLocal() {
  const site = process.env.SITE_URL;
  if (site) {
    let host = '';
    try { host = new URL(site).hostname; } catch { /* refused below */ }
    if (host !== 'localhost' && host !== '127.0.0.1') die(`refusing to run: SITE_URL=${site} is not localhost. These tests start their own stack.`);
  }
  if (process.env.CI !== 'true' && process.env.DOCKER_HOST && !/^unix:\/\//.test(process.env.DOCKER_HOST)) die('refusing to run: DOCKER_HOST is not a local socket.');
}

// ---- small helpers ----
const children = new Set(); // every child process, so an interrupted run can stop a half-finished `compose up` before it removes the stack
function run(cmd, args, { cwd = ROOT, env = process.env, input, quiet = false } = {}) {
  return new Promise((ok) => {
    const p = spawn(cmd, args, { cwd, env, stdio: ['pipe', 'pipe', 'pipe'] });
    children.add(p);
    p.on('close', () => children.delete(p));
    let out = ''; let err = '';
    p.stdout.on('data', (d) => { out += d; if (!quiet) process.stdout.write(d); });
    p.stderr.on('data', (d) => { err += d; if (!quiet) process.stderr.write(d); });
    p.on('error', (e) => ok({ code: 127, out, err: String(e) }));
    p.on('close', (code) => ok({ code, out, err }));
    if (input != null) p.stdin.end(input); else p.stdin.end();
  });
}

const freePort = () => new Promise((ok, bad) => {
  const s = net.createServer();
  s.once('error', bad);
  s.listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); });
});

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function until(what, fn, { tries = 60, every = 1000 } = {}) {
  for (let i = 0; i < tries; i++) {
    try { if (await fn()) return; } catch { /* retry */ }
    await sleep(every);
  }
  throw new Error(`timed out waiting for ${what}`);
}

// ---- the stack ----
const state = { project: '', compose: null, server: null, fakes: [], composeUp: false, env: {}, done: false, problems: [] };

// ONE list of every variable that e2e/compose.yml requires. `compose up` gets the real values, `compose down` gets the same names
// (with a dummy value where the real one is not known), so that `down` can never fail on a missing `${VAR:?}`.
const STACK_VARS = ['E2E_EXTRA_HOST', 'E2E_DB_PORT', 'E2E_HTTPS_PORT', 'E2E_ADMIN_USER', 'E2E_ADMIN_HASH', 'E2E_WEB_DIR', 'E2E_TILES_DIR'];
const composeEnv = (values = {}) => ({ ...process.env, ...Object.fromEntries(STACK_VARS.map((k) => [k, values[k] ?? 'x'])) });

// Runs that are alive right now. A stack whose run is not in this list is a leftover.
const LIVE_DIR = path.join(os.tmpdir(), 'gdm-e2e-live');
const isAlive = (pid) => { try { process.kill(pid, 0); return true; } catch (e) { return e.code === 'EPERM'; } };
function registerRun(project) {
  fs.mkdirSync(LIVE_DIR, { recursive: true });
  fs.writeFileSync(path.join(LIVE_DIR, project), String(process.pid));
}
function unregisterRun(project) { try { fs.rmSync(path.join(LIVE_DIR, project), { force: true }); } catch { /* ignore */ } }
function liveRuns() {
  const live = new Set();
  let names = [];
  try { names = fs.readdirSync(LIVE_DIR); } catch { return live; }
  for (const n of names) {
    const pid = Number(fs.readFileSync(path.join(LIVE_DIR, n), 'utf8'));
    if (pid > 0 && isAlive(pid)) live.add(n); else fs.rmSync(path.join(LIVE_DIR, n), { force: true });
  }
  return live;
}

async function detectCompose() {
  const a = await run('docker', ['compose', 'version'], { quiet: true });
  if (a.code === 0) return ['docker', 'compose'];
  const b = await run('docker-compose', ['version'], { quiet: true });
  if (b.code === 0) return ['docker-compose'];
  die('neither "docker compose" nor "docker-compose" works. Docker (Rancher Desktop) must be running.');
}

const dc = (args, opts = {}) => {
  const [cmd, ...pre] = state.compose;
  if (state.done) return Promise.resolve({ code: 1, out: '', err: 'the run is ending' }); // nothing new after an interrupt
  return run(cmd, [...pre, '-f', path.join(HERE, 'compose.yml'), '-p', state.project, ...args], { cwd: HERE, env: composeEnv(state.env), ...opts });
};

const LABEL = 'com.docker.compose.project';
const KINDS = [
  ['container', ['ps', '-a', '-q'], ['rm', '-f', '-v']],
  ['network', ['network', 'ls', '-q'], ['network', 'rm']],
  ['volume', ['volume', 'ls', '-q'], ['volume', 'rm', '-f']],
];

// Ask Docker what still carries the label of this project: containers, networks, volumes.
async function leftovers(project) {
  const found = [];
  for (const [kind, list] of KINDS) {
    const r = await run('docker', [...list, '--filter', `label=${LABEL}=${project}`], { quiet: true });
    if (r.code !== 0) found.push(`${kind}: could not ask Docker (${r.err.trim()})`);
    else for (const id of r.out.split('\n').filter(Boolean)) found.push(`${kind} ${id}`);
  }
  return found;
}

// Every gdm-t-e2e-* project Docker knows about (any container, network or volume with the label).
async function knownProjects() {
  const names = new Set();
  const fmt = `{{.Label "${LABEL}"}}`;
  for (const args of [['ps', '-a'], ['network', 'ls'], ['volume', 'ls']]) {
    const r = await run('docker', [...args, '--filter', `label=${LABEL}`, '--format', fmt], { quiet: true });
    if (r.code !== 0) die(`could not list Docker projects (${r.err.trim()})`);
    for (const n of r.out.split('\n').map((x) => x.trim())) if (n.startsWith(PREFIX)) names.add(n);
  }
  return [...names];
}

// Removes one throwaway stack and checks that it is really gone. Returns true when nothing is left.
async function removeProject(project) {
  if (!project.startsWith(PREFIX)) return true; // never touch any other project
  const compose = state.compose ?? await detectCompose();
  const [cmd, ...pre] = compose;
  const d = await run(cmd, [...pre, '-f', path.join(HERE, 'compose.yml'), '-p', project, 'down', '-v', '--remove-orphans'], { cwd: HERE, env: composeEnv(project === state.project ? state.env : {}), quiet: true });
  if (d.code !== 0) console.error(`[e2e] compose down for ${project} failed (exit ${d.code}): ${(d.err || d.out).trim().split('\n').slice(-3).join(' | ')}`);
  let left = await leftovers(project);
  if (left.length) {
    // Second try, straight through Docker, only for things that carry this project's label.
    for (const [, list, rm] of KINDS) {
      const r = await run('docker', [...list, '--filter', `label=${LABEL}=${project}`], { quiet: true });
      const ids = r.out.split('\n').filter(Boolean);
      if (ids.length) await run('docker', [...rm, ...ids], { quiet: true });
    }
    left = await leftovers(project);
  }
  if (left.length) {
    const msg = `stack ${project} was NOT removed completely, left: ${left.join(', ')}`;
    console.error(`[e2e] ERROR: ${msg}`);
    state.problems.push(msg);
    return false;
  }
  return true;
}

// At the start: remove every gdm-t-e2e-* stack whose run is gone, never one whose run is still going.
async function removeStaleStacks() {
  const live = liveRuns();
  for (const project of await knownProjects()) {
    if (live.has(project)) { log(`leaving ${project} alone: its run is still going`); continue; }
    log(`removing the leftover stack ${project}`);
    if (!await removeProject(project)) die(`could not remove the leftover stack ${project}`);
  }
}

let cleaning = null;
export function cleanup() {
  cleaning ??= (async () => {
    state.done = true;
    for (const c of children) { try { c.kill('SIGTERM'); } catch { /* already gone */ } } // a half-finished `compose up` must not create more after `down`
    try { state.server?.kill('SIGTERM'); } catch { /* already gone */ }
    for (const f of state.fakes) { try { await f.close(); } catch { /* ignore */ } }
    if (state.project) {
      await sleep(300);
      await removeProject(state.project);
      unregisterRun(state.project);
    }
  })();
  return cleaning;
}
for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  process.on(sig, () => { log(`${sig}: cleaning up`); cleanup().finally(() => process.exit(state.problems.length ? 1 : 130)); });
}

function caddyfile(serverPort) {
  const src = fs.readFileSync(path.join(ROOT, 'deploy', 'Caddyfile'), 'utf8');
  const from = 'server:8080';
  const n = src.split(from).length - 1;
  if (n < 1) die('deploy/Caddyfile no longer mentions server:8080; update e2e/run.mjs');
  const out = src.split(from).join(`host.docker.internal:${serverPort}`);
  // Prove that this is the real file: every line is equal, except the lines that name the server address.
  const a = src.split('\n'); const b = out.split('\n');
  const changed = a.filter((l, i) => l !== b[i]);
  if (a.length !== b.length || changed.some((l) => !l.includes(from))) die('the test Caddyfile differs from deploy/Caddyfile by more than the server address');
  fs.writeFileSync(path.join(STACK, 'Caddyfile'), out);
}

function caddyImage() {
  const m = /^\s*image:\s*(caddy:\S+)/m.exec(fs.readFileSync(path.join(ROOT, 'deploy', 'compose.yml'), 'utf8'));
  const own = /^\s*image:\s*(caddy:\S+)/m.exec(fs.readFileSync(path.join(HERE, 'compose.yml'), 'utf8'));
  if (!m || !own || m[1] !== own[1]) die('e2e/compose.yml and deploy/compose.yml use different Caddy images');
  return m[1];
}

async function migrate() {
  const dir = path.join(ROOT, 'migrations');
  const files = fs.readdirSync(dir).filter((f) => /^\d{4}.*\.sql$/.test(f)).sort();
  for (const f of files) {
    const sql = fs.readFileSync(path.join(dir, f), 'utf8');
    const up = sql.slice(sql.indexOf('-- +goose Up'), sql.includes('-- +goose Down') ? sql.indexOf('-- +goose Down') : undefined)
      .split('\n').filter((l) => !l.startsWith('-- +goose')).join('\n');
    const r = await dc(['exec', '-T', 'db', 'psql', '-U', 'macker', '-d', 'macker', '-v', 'ON_ERROR_STOP=1', '-q'], { input: up, quiet: true });
    if (r.code !== 0) throw new Error(`migration ${f} failed: ${r.err}`);
  }
  const r = await dc(['exec', '-T', 'db', 'psql', '-U', 'macker', '-d', 'macker', '-v', 'ON_ERROR_STOP=1', '-q', '-c', "ALTER ROLE macker_app PASSWORD 'macker_app'"], { quiet: true });
  if (r.code !== 0) throw new Error(`could not set the app role password: ${r.err}`);
}

async function startStack() {
  fs.rmSync(STACK, { recursive: true, force: true }); // after cleaning up a stack left by a killed run (see main)
  fs.mkdirSync(path.join(STACK, 'photos'), { recursive: true });
  fs.mkdirSync(path.join(STACK, 'no-tiles'), { recursive: true });
  // Caddy serves a copy of web/ without tiles/: the tiles folder is mounted inside the read-only /srv/web, so its mountpoint
  // must exist, and web/tiles does not exist in a fresh checkout. The copy has the empty mountpoint; the checkout stays untouched.
  const webDir = path.join(STACK, 'web');
  fs.cpSync(path.join(ROOT, 'web'), webDir, { recursive: true, filter: (src) => src !== path.join(ROOT, 'web', 'tiles') });
  fs.mkdirSync(path.join(webDir, 'tiles'), { recursive: true });
  fs.writeFileSync(TOKENS, '');
  state.compose = await detectCompose();
  state.project = `${PREFIX}${Date.now().toString(36)}${crypto.randomBytes(2).toString('hex')}`;
  registerRun(state.project); // from now on other runs know that this stack belongs to a living run

  // The same guard the dev database targets use: refuses a production host, a remote Docker, or a project name outside gdm-t*.
  const g = await run('make', ['-s', 'db-guard', `DB_PROJECT=${state.project}`], { quiet: false });
  if (g.code !== 0) die('the dev guard (make db-guard) refused this machine or project name.');

  const [dbPort, httpsPort, serverPort] = [await freePort(), await freePort(), await freePort()];
  const ai = await startFakeAI();
  const push = await startFakePush();
  state.fakes.push(ai, push);

  const tilesFile = path.join(ROOT, 'web', 'tiles', 'serbia.pmtiles');
  const withTiles = fs.existsSync(tilesFile) && process.env.E2E_NO_TILES !== '1';
  log(withTiles ? 'map tiles: serbia.pmtiles is used' : 'map tiles: none (the app must work without them)');

  log('building the server with -tags e2e');
  fs.mkdirSync(path.join(STACK, 'bin'), { recursive: true });
  const b = await run('go', ['build', '-tags', 'nodynamic,e2e', '-o', path.join(STACK, 'bin', 'server'), './cmd/server'], { cwd: path.join(ROOT, 'server'), env: { ...process.env, CGO_ENABLED: '0' } });
  if (b.code !== 0) throw new Error('go build -tags e2e failed');
  const k = await run('go', ['run', './cmd/vapid-keygen'], { cwd: path.join(ROOT, 'server'), env: { ...process.env, CGO_ENABLED: '0' }, quiet: true });
  const vapid = Object.fromEntries(k.out.split('\n').filter((l) => l.includes('=')).map((l) => [l.slice(0, l.indexOf('=')), l.slice(l.indexOf('=') + 1)]));
  if (!vapid.VAPID_PUBLIC_KEY || !vapid.VAPID_PRIVATE_KEY) throw new Error('vapid-keygen gave no keys');

  const h = await run('docker', ['run', '--rm', caddyImage(), 'caddy', 'hash-password', '--plaintext', ADMIN_PASS], { quiet: true });
  const adminHash = h.out.trim();
  if (h.code !== 0 || !adminHash.startsWith('$2')) throw new Error('caddy hash-password failed');
  caddyfile(serverPort);

  state.env = {
    E2E_EXTRA_HOST: process.platform === 'linux' ? 'host.docker.internal:host-gateway' : 'unused.e2e.test:127.0.0.1',
    E2E_DB_PORT: String(dbPort), E2E_HTTPS_PORT: String(httpsPort), E2E_ADMIN_USER: ADMIN_USER,
    E2E_ADMIN_HASH: adminHash.replaceAll('$', '$$'), // compose would read a single $ as a variable
    E2E_WEB_DIR: webDir,
    E2E_TILES_DIR: withTiles ? path.join(ROOT, 'web', 'tiles') : path.join(STACK, 'no-tiles'),
  };
  const missing = STACK_VARS.filter((k) => !state.env[k]);
  if (missing.length) die(`e2e/run.mjs: no value for ${missing.join(', ')}`);
  state.composeUp = true;
  log(`starting the database (project ${state.project})`);
  let r = await dc(['up', '-d', '--build', 'db']);
  if (r.code !== 0) throw new Error('docker compose up (db) failed');
  await until('the database', async () => (await dc(['exec', '-T', 'db', 'pg_isready', '-h', '127.0.0.1', '-U', 'macker', '-d', 'macker'], { quiet: true })).code === 0);
  await migrate();

  const siteUrl = `https://localhost:${httpsPort}`;
  const serverEnv = {
    PATH: process.env.PATH, HOME: process.env.HOME ?? STACK, TMPDIR: process.env.TMPDIR ?? '/tmp', // no other variable is passed on (no real API key)
    ENV: 'test', E2E_ALLOW: '1', PORT: String(serverPort),
    DATABASE_URL: `postgres://macker_app:macker_app@127.0.0.1:${dbPort}/macker?sslmode=disable`,
    PHOTO_DIR: path.join(STACK, 'photos'), TRUSTED_PROXIES: '127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16',
    SITE_URL: siteUrl, ANTHROPIC_API_KEY: 'e2e-fake-key', ADMIN_TOKEN_HASH: crypto.createHash('sha256').update(ADMIN_TOKEN).digest('hex'),
    VAPID_PUBLIC_KEY: vapid.VAPID_PUBLIC_KEY, VAPID_PRIVATE_KEY: vapid.VAPID_PRIVATE_KEY, VAPID_SUBJECT: 'https://localhost/',
    ALERTS_OPT_IN: 'true', E2E_AI_URL: ai.url, E2E_PUSH_ADDR: push.addr, E2E_RELAX_LIMITS: '1', E2E_FAST_WORKERS: '1',
  };
  const out = fs.openSync(SERVER_LOG, 'a');
  state.server = spawn(path.join(STACK, 'bin', 'server'), [], { cwd: STACK, env: serverEnv, stdio: ['ignore', out, out] });
  state.server.on('exit', (code) => { if (!state.done) console.error(`[e2e] the server stopped early (code ${code}); see ${SERVER_LOG}`); });
  await until('the server', async () => (await fetch(`http://127.0.0.1:${serverPort}/healthz`)).ok, { tries: 40, every: 500 });

  log('starting Caddy');
  r = await dc(['up', '-d', 'caddy']);
  if (r.code !== 0) throw new Error('docker compose up (caddy) failed');
  process.env.NODE_TLS_REJECT_UNAUTHORIZED = '0'; // this process only talks to its own Caddy, which has an internal certificate
  try {
    await until('Caddy', async () => (await fetch(`${siteUrl}/healthz`)).ok, { tries: 40, every: 500 });
  } catch (e) {
    const l = await dc(['logs', '--no-color', '--tail', '200', 'caddy'], { quiet: true });
    console.error((l.out + l.err).split('\n').filter((x) => !x.includes('http.log.access')).slice(-8).join('\n'));
    const probe = await dc(['exec', '-T', 'caddy', 'wget', '-qO-', '-T', '3', `http://host.docker.internal:${serverPort}/healthz`], { quiet: true });
    console.error(`[e2e] Caddy container -> host server: exit ${probe.code} ${probe.out} ${probe.err}`.trim());
    throw e;
  }
  delete process.env.NODE_TLS_REJECT_UNAUTHORIZED;

  // Chrome refuses to register a service worker on a page with an untrusted certificate, whatever ignoreHTTPSErrors says.
  // So Chrome is told to trust exactly the key of Caddy's certificate for this stack (its SPKI hash), for this run only.
  const leaf = await new Promise((ok, bad) => {
    const s = tls.connect({ host: '127.0.0.1', port: httpsPort, servername: 'localhost', rejectUnauthorized: false }, () => { const c = s.getPeerX509Certificate(); s.end(); ok(c); });
    s.on('error', bad);
  });
  const spki = crypto.createHash('sha256').update(leaf.publicKey.export({ type: 'spki', format: 'der' })).digest('base64');

  const browserEnv = await startBrowserContainer(spki);

  return {
    ...browserEnv,
    E2E_SPKI: spki, E2E_DB_CONTAINER: `${state.project}-db-1`,
    E2E_BASE_URL: siteUrl, E2E_AI_URL: ai.url, E2E_PUSH_URL: push.url, E2E_ADMIN_USER: ADMIN_USER, E2E_ADMIN_PASS: ADMIN_PASS,
    E2E_ADMIN_TOKEN: ADMIN_TOKEN, E2E_PHOTO_DIR: path.join(STACK, 'photos'), E2E_TOKENS_FILE: TOKENS, E2E_TILES: withTiles ? '1' : '0',
  };
}

// CI only (story 101): the browsers run in Playwright's official image, the tests stay on this machine and connect to it.
// Set E2E_BROWSER_IMAGE (image@digest), E2E_PW_DIR (a copy of playwright-core) and E2E_BROWSER (chromium | webkit).
// Without E2E_BROWSER_IMAGE (a Mac, or anything else) nothing happens here: the installed Chrome is used as before.
// The browser is launched HERE, with the launch options in the config (Chromium must trust this stack's certificate key, args of the
// client are not enough for a service worker). The container carries the project label, so the normal cleanup removes it.
// No Docker socket and no secret inside the container; only the playwright-core copy is mounted, read-only.
async function startBrowserContainer(spki) {
  const image = process.env.E2E_BROWSER_IMAGE;
  if (!image) return {};
  const pwDir = process.env.E2E_PW_DIR;
  const browser = process.env.E2E_BROWSER;
  if (!pwDir || !['chromium', 'webkit'].includes(browser)) die('E2E_BROWSER_IMAGE needs E2E_PW_DIR and E2E_BROWSER=chromium|webkit');
  const port = await freePort();
  const dir = path.join(STACK, 'browser');
  fs.mkdirSync(dir, { recursive: true });
  const options = browser === 'chromium'
    ? { headless: true, channel: 'chromium', args: ['--enable-unsafe-swiftshader', '--use-angle=swiftshader', `--ignore-certificate-errors-spki-list=${spki}`] }
    : { headless: true };
  fs.writeFileSync(path.join(dir, 'launch.cjs'), [
    "const pw = require('/pw');",
    `const options = ${JSON.stringify({ ...options, host: '127.0.0.1', port, wsPath: 'pw' })};`,
    `pw.${browser}.launchServer(options).then((s) => console.log('browser server', s.wsEndpoint()), (e) => { console.error(e); process.exit(1); });`,
    '',
  ].join('\n'));
  log(`starting ${browser} in ${image.split('@')[0]}`);
  const r = await run('docker', ['run', '-d', '--init', '--ipc=host', '--network', 'host', '--user', 'pwuser', '--label', `${LABEL}=${state.project}`,
    '-v', `${pwDir}:/pw:ro`, '-v', `${dir}:/cfg:ro`, image, 'node', '/cfg/launch.cjs'], { quiet: true });
  if (r.code !== 0) throw new Error(`could not start the browser container: ${r.err.trim()}`);
  const id = r.out.trim();
  try {
    await until('the browser server', async () => new Promise((ok) => {
      const s = net.connect(port, '127.0.0.1', () => { s.end(); ok(true); });
      s.on('error', () => ok(false));
    }), { tries: 60, every: 500 });
  } catch (e) {
    const l = await run('docker', ['logs', id], { quiet: true });
    console.error((l.out + l.err).split('\n').slice(-15).join('\n'));
    throw e;
  }
  return { PW_TEST_CONNECT_WS_ENDPOINT: `ws://127.0.0.1:${port}/pw` };
}

// A manage token must never reach a log. The tests write every token they see into TOKENS.
async function scanLogs() {
  const tokens = fs.readFileSync(TOKENS, 'utf8').split('\n').filter((t) => t.length >= 8);
  if (!tokens.length) { log('log check: no manage tokens were recorded (nothing to look for)'); return true; }
  const c = await dc(['logs', '--no-color', 'caddy'], { quiet: true });
  const logs = { 'server log': fs.readFileSync(SERVER_LOG, 'utf8'), 'caddy log': c.out + c.err };
  let ok = true;
  for (const [name, text] of Object.entries(logs)) {
    const hit = tokens.find((t) => text.includes(t));
    if (hit) { ok = false; console.error(`[e2e] FAIL: a manage token was found in the ${name}`); }
  }
  log(ok ? `log check: ${tokens.length} manage tokens, none in the server or Caddy log` : 'log check FAILED');
  return ok;
}

async function main() {
  requireLocal();
  state.compose = await detectCompose();
  // Runs that were killed hard (power, kill -9, a crash) leave stacks behind: remove all of them, but never one of a run that is still going.
  await removeStaleStacks();

  const env = await startStack();
  log(`site: ${env.E2E_BASE_URL}`);
  const bin = path.join(HERE, 'node_modules', '@playwright', 'test', 'cli.js');
  const pw = spawn(process.execPath, [bin, 'test', ...process.argv.slice(2)], { cwd: HERE, env: { ...process.env, ...env }, stdio: 'inherit' });
  const code = await new Promise((ok) => pw.on('close', (c) => ok(c ?? 1)));
  const logsOk = await scanLogs();
  return code === 0 && logsOk ? 0 : code || 1;
}

main()
  .then((code) => { process.exitCode = code; })
  .catch((e) => { console.error('[e2e]', e.message); process.exitCode = 1; })
  .finally(async () => {
    await cleanup();
    if (state.problems.length) { console.error(`[e2e] ERROR: ${state.problems.length} stack(s) left behind, see above. Remove them by hand: docker ps -a --filter label=com.docker.compose.project`); process.exitCode = 1; }
    else log('stack removed (checked: no container, network or volume of this run is left)');
    process.exit(process.exitCode ?? 0);
  });
