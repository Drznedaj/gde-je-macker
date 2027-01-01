// A SQL command on the throwaway database of this run (the `db` container of the e2e stack, owner role).
// Only for tests that must make the database refuse something; never any other database.
import { spawnSync } from 'node:child_process';

export function psql(sql) {
  const c = process.env.E2E_DB_CONTAINER ?? '';
  if (!/^gdm-t-e2e-[a-z0-9]+-db-1$/.test(c)) throw new Error('E2E_DB_CONTAINER is not a throwaway e2e database');
  const r = spawnSync('docker', ['exec', '-i', c, 'psql', '-U', 'macker', '-d', 'macker', '-v', 'ON_ERROR_STOP=1', '-q'], { input: sql, encoding: 'utf8' });
  if (r.status !== 0) throw new Error(`psql failed: ${r.stderr}`);
}
