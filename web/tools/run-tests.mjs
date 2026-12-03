// Runs every web/tests/*.test.mjs with Node's built-in test runner. Exits non-zero on failure.
// Usage: node web/tools/run-tests.mjs   (or: make test-web)
import { run } from 'node:test';
import { spec } from 'node:test/reporters';
import { readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const dir = fileURLToPath(new URL('../tests/', import.meta.url));
const files = readdirSync(dir).filter((f) => f.endsWith('.test.mjs')).sort().map((f) => join(dir, f));

let failed = false;
const stream = run({ files, concurrency: 1 });
stream.on('test:fail', () => { failed = true; });
stream.compose(spec).pipe(process.stdout);
stream.on('close', () => { process.exitCode = failed ? 1 : 0; });
