import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { commentAnchorState, getCommentsForLine } from './commentState.ts';
import type { LineComment } from './types';

const base: LineComment = {
  id: 'comment-1', fileKey: 'repo:file.go', filePath: 'file.go', lineNumber: 8,
  lineType: 'new', content: 'review this', codeSnippet: 'value', checkpointSha: 'head',
  resolved: false, sessionId: 'session',
};

test('comment lookup uses the durable anchor side and line when available', () => {
  const anchored = { ...base, anchor: { version: 1, snapshotId: 'snap', fileKey: base.fileKey, side: 'old' as const, lineNumber: 3 } };
  assert.deepEqual(getCommentsForLine([anchored], 'file.go', 3, 'old'), [anchored]);
  assert.deepEqual(getCommentsForLine([anchored], 'file.go', 8, 'new'), []);
});

test('rendered Markdown block comments are visible on their source code line', () => {
  const rendered = {
    ...base,
    lineNumber: 12,
    lineType: 'block' as const,
    anchor: {
      version: 1,
      snapshotId: 'snap',
      fileKey: base.fileKey,
      side: 'new' as const,
      lineNumber: 12,
      markdownBlockId: 'new:block-heading',
    },
  };

  assert.deepEqual(getCommentsForLine([rendered], 'file.go', 12, 'new'), [rendered]);
  assert.deepEqual(getCommentsForLine([rendered], 'file.go', 12, 'old'), []);
});

test('resolved and stale comments remain representable for every diff surface', () => {
  assert.equal(commentAnchorState({ ...base, resolved: true, resolvedBy: 'manual' }), 'resolved-manual');
  assert.equal(commentAnchorState({ ...base, resolved: true, resolvedBy: 'auto' }), 'resolved-auto');
  assert.equal(commentAnchorState({ ...base, anchor: { version: 1, snapshotId: 'snap', fileKey: base.fileKey, side: 'new', lineNumber: 8, reassociation: 'stale' } }), 'stale-anchor');
});
