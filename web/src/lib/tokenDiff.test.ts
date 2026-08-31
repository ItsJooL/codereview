import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { computeTokenDiff } from './tokenDiff.ts';

test('token diff uses a bounded plain fallback for oversized generated lines', () => {
  const oldLine = 'old '.repeat(20_000);
  const newLine = 'new '.repeat(20_000);
  const result = computeTokenDiff(oldLine, newLine);

  assert.equal(result.oldTokens.length, 1);
  assert.equal(result.newTokens.length, 1);
  assert.equal(result.oldTokens[0].type, 'removed');
  assert.equal(result.newTokens[0].type, 'added');
});
