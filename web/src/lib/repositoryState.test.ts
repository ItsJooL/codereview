import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { scopedFileKey } from './repositoryState.ts';

test('scopedFileKey separates identical paths in different repositories', () => {
  assert.equal(scopedFileKey('repo:/workspace/one', 'src/app.go'), 'repo:/workspace/one:src/app.go');
  assert.notEqual(
    scopedFileKey('repo:/workspace/one', 'src/app.go'),
    scopedFileKey('repo:/workspace/two', 'src/app.go'),
  );
});
