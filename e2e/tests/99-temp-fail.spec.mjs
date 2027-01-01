import { test, expect } from '../lib/test.mjs';

test('101 temporary failing test (reverted)', async () => {
  expect(1).toBe(2);
});
