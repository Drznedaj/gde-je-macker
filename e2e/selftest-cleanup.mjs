// Self-test of the stack cleanup in run.mjs (story 092, fix round 2):  make e2e-cleanup-test
// A run must leave no container, network or volume: after a failing test, after SIGTERM, and it must remove
// leftovers of dead runs but never the stack of a run that is still going.
// Only touches Docker objects whose project name starts with gdm-t-e2e- (and makes its own fakes with that prefix).
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const LABEL = 'com.docker.compose.project';
const LIVE_DIR = path.join(os.tmpdir(), 'gdm-e2e-live');

const docker = (...args) => spawnSync('docker', args, { encoding: 'utf8' });
const mine = (n) => n.startsWith('gdm-t-e2e-');

// Everything in Docker that carries a gdm-t-e2e-* project label: "kind name project".
function e2eObjects() {
  const out = [];
  for (const [kind, args, field] of [['container', ['ps', '-a'], 'Names'], ['network', ['network', 'ls'], 'Name'], ['volume', ['volume', 'ls'], 'Name']]) {
    const r = docker(...args, '--filter', `label=${LABEL}`, '--format', `{{.${field}}}\t{{.Label "${LABEL}"}}`);
    assert.equal(r.status, 0, `docker ${args.join(' ')} failed: ${r.stderr}`);
    for (const line of r.stdout.split('\n').filter(Boolean)) {
      const [name, project] = line.split('\t');
      if (mine(project)) out.push(`${kind} ${name} ${project}`);
    }
  }
  return out;
}

function runE2E(extraArgs, { onLine } = {}) {
  return new Promise((ok) => {
    const p = spawn(process.execPath, [path.join(HERE, 'run.mjs'), ...extraArgs], { cwd: HERE, stdio: ['ignore', 'pipe', 'pipe'] });
    let text = '';
    const feed = (d) => { text += d; onLine?.(p, text); };
    p.stdout.on('data', feed); p.stderr.on('data', feed);
    p.on('close', (code) => ok({ code, text }));
  });
}

function makeFake(project, { live = false } = {}) {
  assert.ok(mine(project));
  assert.equal(docker('network', 'create', '--label', `${LABEL}=${project}`, `${project}_default`).status, 0);
  assert.equal(docker('volume', 'create', '--label', `${LABEL}=${project}`, `${project}_data`).status, 0);
  if (live) { fs.mkdirSync(LIVE_DIR, { recursive: true }); fs.writeFileSync(path.join(LIVE_DIR, project), String(process.pid)); }
}

function dropFake(project) {
  docker('network', 'rm', `${project}_default`);
  docker('volume', 'rm', '-f', `${project}_data`);
  fs.rmSync(path.join(LIVE_DIR, project), { force: true });
}

test('a run whose test fails leaves nothing behind', async () => {
  const before = e2eObjects();
  const r = await runE2E(['--grep', 'NO-SUCH-TEST-ANYWHERE']); // Playwright exits with 1: "no tests found"
  assert.notEqual(r.code, 0, 'the run should fail');
  assert.match(r.text, /stack removed \(checked/);
  assert.deepEqual(e2eObjects().filter((o) => !before.includes(o)), [], 'the failed run left Docker objects');
});

test('a run stopped with SIGTERM leaves nothing behind', async () => {
  let sent = false;
  const r = await runE2E(['--grep', 'NO-SUCH-TEST-ANYWHERE'], {
    onLine: (p, text) => { if (!sent && text.includes('starting Caddy')) { sent = true; p.kill('SIGTERM'); } },
  });
  assert.ok(sent, 'the run never got as far as Caddy');
  assert.match(r.text, /SIGTERM: cleaning up/);
  assert.deepEqual(e2eObjects(), [], 'the interrupted run left Docker objects');
});

test('leftovers of dead runs are removed, a living run is left alone', async () => {
  const dead1 = 'gdm-t-e2e-selftest-dead1'; const dead2 = 'gdm-t-e2e-selftest-dead2'; const alive = 'gdm-t-e2e-selftest-alive';
  try {
    makeFake(dead1); makeFake(dead2); makeFake(alive, { live: true });
    const r = await runE2E(['--grep', 'NO-SUCH-TEST-ANYWHERE']);
    assert.match(r.text, new RegExp(`removing the leftover stack ${dead1}`));
    assert.match(r.text, new RegExp(`removing the leftover stack ${dead2}`));
    assert.match(r.text, new RegExp(`leaving ${alive} alone`));
    const left = e2eObjects().map((o) => o.split(' ')[2]);
    assert.ok(!left.includes(dead1) && !left.includes(dead2), 'a dead run\'s stack is still there');
    assert.ok(left.includes(alive), 'the stack of a living run was removed');
  } finally { dropFake(dead1); dropFake(dead2); dropFake(alive); }
  assert.deepEqual(e2eObjects(), []);
});
