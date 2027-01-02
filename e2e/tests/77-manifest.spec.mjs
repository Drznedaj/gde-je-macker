// Story 107: the manifest and every icon in it answer 200 with the right type; the home page links it.
import { test, expect } from '../lib/test.mjs';

test('manifest and its icons are served with the right type', async ({ page, request }) => {
  await page.goto('/');
  await expect(page.locator('link[rel="manifest"]')).toHaveAttribute('href', '/manifest.json');
  const res = await request.get('/manifest.json');
  expect(res.status()).toBe(200);
  expect(res.headers()['content-type']).toMatch(/json/);
  const m = await res.json();
  expect(m.display).toBe('standalone');
  expect(m.icons.length).toBeGreaterThanOrEqual(3);
  for (const icon of m.icons) {
    const r = await request.get(icon.src);
    expect(r.status(), icon.src).toBe(200);
    expect(r.headers()['content-type'], icon.src).toMatch(/image\/png/);
  }
});
