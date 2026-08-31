import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { normalizeInitialReviewContext, normalizeReviewContext } from './reviewContext.ts';

const snapshot = (id: string) => ({
  version: 2,
  id,
  baseRef: 'main',
  baseSha: 'base',
  headSha: 'head',
  indexTree: 'index',
  workingState: 'working',
});

const session = (draft?: Record<string, unknown>) => ({
  schemaVersion: 1,
  reviewRunId: 'run',
  id: 'session',
  timestamp: 0,
  iteration: 0,
  branch: 'feature',
  baseRef: 'main',
  headCommitSha: 'head',
  treeHash: 'tree',
  files: {},
  comments: [],
  activeContextKey: 'repo@main',
  ...(draft ? { draft } : {}),
});

const info = { csrfToken: 'csrf', repoKey: 'repo', contextKey: 'repo@main' };

test('an older draft is excluded without aborting refresh', () => {
  const oldDraft = { contextKey: 'repo@main', snapshotId: 'old-snapshot', summary: 'stale work' };
  const context = normalizeReviewContext(
    { contextKey: 'repo@main', snapshot: snapshot('new-snapshot'), files: [] },
    { checkpoints: [], fileTouchMap: {}, snapshot: snapshot('new-snapshot') },
    session(oldDraft),
    { ...info, snapshot: snapshot('new-snapshot') },
  );

  assert.equal(context.staleDraft, 'snapshot');
  assert.equal(context.session.draft, undefined);
  assert.deepEqual(context.files.files, []);
});

test('a current draft remains available after refresh', () => {
  const currentDraft = { contextKey: 'repo@main', snapshotId: 'current-snapshot', summary: 'keep work' };
  const context = normalizeReviewContext(
    { contextKey: 'repo@main', snapshot: snapshot('current-snapshot'), files: [] },
    { checkpoints: [], fileTouchMap: {}, snapshot: snapshot('current-snapshot') },
    session(currentDraft),
    { ...info, snapshot: snapshot('current-snapshot') },
  );

  assert.equal(context.staleDraft, undefined);
  assert.equal(context.session.draft?.summary, 'keep work');
});

test('the initial context does not require timeline metadata', () => {
  const context = normalizeInitialReviewContext(
    { contextKey: 'repo@main', snapshot: snapshot('current-snapshot'), files: [] },
    session({ contextKey: 'repo@main', snapshotId: 'current-snapshot', summary: 'keep work' }),
    { ...info, snapshot: snapshot('current-snapshot') },
  );

  assert.equal(context.info.contextKey, 'repo@main');
  assert.equal(context.session.draft?.summary, 'keep work');
});
