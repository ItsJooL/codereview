import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { WORKSPACE_CACHE_TTL_MS, createWorkspaceCache, hasWorkspaceCache, isWorkspaceCacheFresh, workspaceCacheKeys } from './workspaceCache.ts';

test('workspace cache requires repositories and the selected context collection', () => {
  const cache = createWorkspaceCache();

  assert.deepEqual(workspaceCacheKeys('repositories'), ['repositories']);
  assert.deepEqual(workspaceCacheKeys('worktrees'), ['repositories', 'worktrees']);
  assert.deepEqual(workspaceCacheKeys('submodules'), ['repositories', 'submodules']);
  assert.equal(hasWorkspaceCache(cache, 'repositories'), false);
  assert.equal(hasWorkspaceCache(cache, 'worktrees'), false);

  cache.repositories = {
    value: {
      contexts: [],
      discovery: { repoDepth: 0, submoduleDepth: 0, maxContexts: 0, discoveredContexts: 0, truncated: false },
    },
    loadedAt: 1000,
  };
  assert.equal(hasWorkspaceCache(cache, 'repositories'), true);
  assert.equal(hasWorkspaceCache(cache, 'worktrees'), false);
});

test('workspace cache freshness expires only after the configured TTL', () => {
  const entry = { value: ['repo'], loadedAt: 1000 };

  assert.equal(isWorkspaceCacheFresh(entry, 1000 + WORKSPACE_CACHE_TTL_MS - 1), true);
  assert.equal(isWorkspaceCacheFresh(entry, 1000 + WORKSPACE_CACHE_TTL_MS), false);
  assert.equal(isWorkspaceCacheFresh(null, 1000), false);
});
