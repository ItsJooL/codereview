import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import assert from 'node:assert/strict';
import test from 'node:test';

const pageSource = readFileSync(resolve(process.cwd(), 'src/routes/+page.svelte'), 'utf8');
const toolbarSource = readFileSync(resolve(process.cwd(), 'src/lib/components/Toolbar.svelte'), 'utf8');
const sidebarSource = readFileSync(resolve(process.cwd(), 'src/lib/components/Sidebar.svelte'), 'utf8');

test('review layout lets the file viewer fill space beside the resizable sidebar', () => {
  const layoutRule = pageSource.match(/\.review-layout\s*\{([^}]*)\}/)?.[1] ?? '';
  const diffRule = pageSource.match(/\.diff-area\s*\{([^}]*)\}/)?.[1] ?? '';
  const drawerRule = pageSource.match(/\.drawer-host\s*\{([^}]*)\}/)?.[1] ?? '';

  assert.match(layoutRule, /display:\s*flex/);
  assert.match(diffRule, /flex:\s*1/);
  assert.match(drawerRule, /flex:\s*0\s+0\s+auto/);
});

test('workspace dialog exposes an explicit busy surface while contexts are discovered', () => {
  assert.match(toolbarSource, /aria-busy=\{workspaceLoading \|\| workspaceRefreshing\}/);
  assert.match(toolbarSource, /data-testid="workspace-loading"/);
  assert.match(toolbarSource, /workspace-loading-spinner/);
  assert.match(toolbarSource, /workspaceUpdatedLabel\(workspaceTab\)/);
  assert.match(toolbarSource, /loadWorkspaceData\(workspaceTab, \{ force: true \}\)/);
});

test('workspace dialog keeps a stable viewport and scrolls its context list', () => {
  const dialogRule = toolbarSource.match(/\.workspace-dialog\s*\{([^}]*)\}/)?.[1] ?? '';
  const listRule = toolbarSource.match(/\.workspace-list\s*\{([^}]*)\}/)?.[1] ?? '';

  assert.match(dialogRule, /height:\s*min\(/);
  assert.match(dialogRule, /display:\s*flex/);
  assert.match(dialogRule, /flex-direction:\s*column/);
  assert.match(listRule, /flex:\s*1/);
  assert.match(listRule, /overflow:\s*auto/);
});

test('submodule file entries open their repository context instead of expanding as directories', () => {
  const submoduleBranch = sidebarSource.indexOf('if (selected?.isSubmodule)');
  const directoryBranch = sidebarSource.indexOf('if (selected?.isDirectory)');
  assert.ok(submoduleBranch >= 0 && submoduleBranch < directoryBranch);
  assert.match(sidebarSource, /review-submodule-open/);
  assert.match(toolbarSource, /openSubmoduleFromFile/);
  assert.match(toolbarSource, /removeEventListener\('review-submodule-open'/);
});

test('file navigator exposes category filters and folder-only bulk expansion', () => {
  assert.match(sidebarSource, /filterOptions/);
  assert.match(sidebarSource, /aria-pressed=\{activeFilter === option\.id\}/);
  assert.match(sidebarSource, /onclick=\{expandAllFolders\}/);
  assert.match(sidebarSource, /onclick=\{collapseAllFolders\}/);
  assert.match(sidebarSource, /flattenFileTree/);
  assert.match(sidebarSource, /class="folder-item"/);
});

test('file navigator has a compact responsive mode and a reversible peek state', () => {
  assert.match(sidebarSource, /let sidebarWidth = 224/);
  assert.match(sidebarSource, /sidebarCollapsed/);
  assert.match(sidebarSource, /class:compact/);
  assert.match(sidebarSource, /'Collapse file navigator'/);
  assert.match(sidebarSource, /'Expand file navigator'/);
  assert.match(sidebarSource, /\.sidebar\.compact \.review-toggle/);
  assert.match(sidebarSource, /\.sidebar\.collapsed/);
  assert.match(sidebarSource, /max-width: 360px/);
  assert.match(sidebarSource, /class="review-toggle"/);
});

test('detached contexts use the server effective base instead of HEAD', () => {
  assert.match(toolbarSource, /result\.effectiveBase \?\? \(result\.branch === 'HEAD'/);
  assert.match(toolbarSource, /info\.branch === 'HEAD' \? 'detached HEAD'/);
});

test('review drawer fills the review viewport and presents a structured submission summary', () => {
  const drawerSource = readFileSync(resolve(process.cwd(), 'src/lib/components/ReviewDrawer.svelte'), 'utf8');
  const drawerRule = drawerSource.match(/\.drawer\s*\{([^}]*)\}/)?.[1] ?? '';
  assert.match(drawerRule, /height:\s*100%/);
  assert.match(drawerRule, /overflow:\s*hidden/);
  assert.match(drawerSource, /submission-metrics/);
  assert.match(drawerSource, /Submission summary/);
});

test('keepalive interruptions are debounced while EventSource reconnects', () => {
  assert.match(pageSource, /evtSource\.readyState !== EventSource\.OPEN/);
  assert.match(pageSource, /}, 5000\);/);
});
