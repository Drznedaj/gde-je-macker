// Story 093: where the live smoke check looks, and what it may check there. Read-only: see guard.mjs.
// SMOKE_URL = the address (default: the live site). E2E_BASE_URL is only used when the suite is started by `make e2e`
// (the proof against the throwaway stack, docs/testing.md).
export const BASE = (process.env.SMOKE_URL || process.env.E2E_BASE_URL || 'https://gdejemacker.rs').replace(/\/+$/, '');
if (!/^https:\/\/[a-z0-9.-]+(:\d+)?$/i.test(BASE)) throw new Error('SMOKE_URL must look like https://host (no path, no credentials)');
export const HOST = new URL(BASE).hostname.toLowerCase();
export const MAIN_HOST = 'gdejemacker.rs';
/** Checks that need the real domains (the redirect domains) run only here. */
export const IS_LIVE = HOST === MAIN_HOST;
/** The throwaway stack: its certificate is its own, and it has no map tiles. */
export const IS_LOCAL = HOST === 'localhost' || HOST === '127.0.0.1';
/** Test-only switch of the self-test (selftest.spec.mjs): write | stats | missing. Never set in the real job. */
export const BREAK = process.env.SMOKE_BREAK || '';
