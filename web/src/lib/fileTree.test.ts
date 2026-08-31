import assert from 'node:assert/strict';
import test from 'node:test';
import type { FileEntry } from './types';
// @ts-expect-error
import { buildFileTree, filterFileEntries, flattenFileTree, getFolderPaths, type FileTreeFilter } from './fileTree.ts';

function entry(path: string, options: Partial<FileEntry> = {}): FileEntry {
  return {
    path,
    status: 0,
    diffStat: { added: 0, removed: 0 },
    isUpdated: false,
    ...options,
  };
}

test('buildFileTree groups nested paths while keeping submodules and Git directory entries as leaves', () => {
  const tree = buildFileTree([
    entry('README.md'),
    entry('src/app/main.go'),
    entry('src/app/util.go'),
    entry('vendor/child', { isSubmodule: true }),
    entry('.worktrees', { isDirectory: true }),
  ]);

  assert.deepEqual(tree.map(node => `${node.kind}:${node.path}`), [
    'folder:src',
    'folder:vendor',
    'entry:.worktrees',
    'entry:README.md',
  ]);
  const src = tree.find(node => node.path === 'src');
  assert.equal(src?.kind, 'folder');
  if (src?.kind === 'folder') {
    assert.equal(src.fileCount, 2);
    assert.deepEqual(src.children.map(node => `${node.kind}:${node.path}`), ['folder:src/app']);
  }
  const vendor = tree.find(node => node.path === 'vendor');
  assert.equal(vendor?.kind, 'folder');
  if (vendor?.kind === 'folder') {
    assert.equal(vendor.children[0].kind, 'entry');
    assert.equal(vendor.children[0].path, 'vendor/child');
    assert.equal(vendor.children[0].entry.isSubmodule, true);
  }
});

test('filterFileEntries gives special entries explicit filter modes', () => {
  const files = [
    entry('open.go'),
    entry('reviewed.go', { fileKey: 'reviewed-key' }),
    entry('updated.go', { isUpdated: true }),
    entry('vendor/child', { isSubmodule: true }),
    entry('.worktrees', { isDirectory: true }),
  ];
  const reviewed = new Set(['reviewed-key']);
  const paths = (filter: FileTreeFilter) => filterFileEntries(files, filter, reviewed).map(file => file.path);

  assert.deepEqual(paths('all'), ['open.go', 'reviewed.go', 'updated.go', 'vendor/child', '.worktrees']);
  assert.deepEqual(paths('files'), ['open.go', 'reviewed.go', 'updated.go']);
  assert.deepEqual(paths('unreviewed'), ['open.go', 'updated.go']);
  assert.deepEqual(paths('updated'), ['updated.go']);
  assert.deepEqual(paths('submodules'), ['vendor/child']);
});

test('flattenFileTree hides descendants only for collapsed folders', () => {
  const tree = buildFileTree([
    entry('src/a.go'),
    entry('src/nested/b.go'),
    entry('vendor/child', { isSubmodule: true }),
  ]);
  const folders = getFolderPaths(tree);
  const expanded = flattenFileTree(tree, folders).map(row => row.node.path);
  const collapsed = flattenFileTree(tree, new Set()).map(row => row.node.path);

  assert.deepEqual(expanded, ['src', 'src/nested', 'src/nested/b.go', 'src/a.go', 'vendor', 'vendor/child']);
  assert.deepEqual(collapsed, ['src', 'vendor']);
  assert.equal(tree.find(node => node.path === 'vendor')?.kind, 'folder');
});
