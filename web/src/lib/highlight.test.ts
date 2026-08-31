import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { highlightCode } from './highlight.ts';

test('highlighting oversized code uses escaped plain text', async () => {
  const source = 'const value = 1\n'.repeat(3_000);
	const html = await highlightCode(source, 'go');

	assert.equal(html, source);
});
