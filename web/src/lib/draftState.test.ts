import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { reviewedFilesForViewedKeys, restoreCheckpointRange } from './draftState.ts';

test('only files actually opened are included in review coverage', () => {
  const result = reviewedFilesForViewedKeys([
    { path: 'a.go', fileKey: 'repo:a.go', status: 3, diffStat: { added: 1, removed: 0 }, isUpdated: false },
    { path: 'b.go', fileKey: 'repo:b.go', status: 3, diffStat: { added: 1, removed: 0 }, isUpdated: false },
  ], new Set(['repo:a.go']), 'working-tree', 123);
  assert.deepEqual(Object.keys(result), ['repo:a.go']);
  assert.equal(result['repo:a.go'].lastReviewedSha, 'working-tree');
});

test('restoreCheckpointRange restores saved valid draft checkpoints', () => {
  const checkpoints = [
    { sha: 'base-sha' },
    { sha: 'commit-1' },
    { sha: 'commit-2' },
    { sha: 'working-tree' },
  ];

  const custom = restoreCheckpointRange(checkpoints, 'commit-1', 'commit-2');
  assert.deepEqual(custom, { a: 'commit-1', b: 'commit-2' });

  const fallback = restoreCheckpointRange(checkpoints, 'nonexistent', undefined);
  assert.deepEqual(fallback, { a: 'base-sha', b: 'working-tree' });
});
