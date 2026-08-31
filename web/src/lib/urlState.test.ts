import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { readReviewURL, writeReviewURL } from './urlState.ts';

test('URL state restores only supported review navigation fields', () => {
  assert.deepEqual(readReviewURL('?file=src%2Fa.go&a=base&b=head&view=unified&drawer=1'), { file: 'src/a.go', a: 'base', b: 'head', view: 'unified', drawer: true });
  assert.equal(readReviewURL('?view=evil').view, null);
  assert.equal(writeReviewURL('?secret=no', { file: 'a.go', a: null, b: null, view: 'split', drawer: false }), '?secret=no&file=a.go&view=split');
});
