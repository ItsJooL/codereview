import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { execFile as execFileCallback } from 'node:child_process';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';

const require = createRequire(`${process.env.PLAYWRIGHT_TEST_ROOT}/package.json`);
const { test, expect } = require('@playwright/test');
const execFile = promisify(execFileCallback);

let server;
let baseURL;
let stateDir;
let keepaliveContext;
let primaryFixtureRoot;

test.beforeAll(async ({ browser }) => {
  primaryFixtureRoot = await mkdtemp(path.join(tmpdir(), 'code-review-browser-fixture-'));
  const repo = await createPrimaryReviewRepository(primaryFixtureRoot);
  const instance = await startEmbeddedBinary(repo);
  server = instance.child;
  stateDir = instance.stateDir;
  baseURL = instance.baseURL;
  keepaliveContext = await browser.newContext();
  const keepalivePage = await keepaliveContext.newPage();
  await keepalivePage.goto(baseURL, { waitUntil: 'domcontentloaded' });
});

test.afterAll(async () => {
  if (keepaliveContext) await keepaliveContext.close();
  if (server && server.exitCode === null && !server.killed) {
    server.kill('SIGTERM');
    await once(server, 'exit');
  }
  if (stateDir) await rm(stateDir, { recursive: true, force: true });
  if (primaryFixtureRoot) await rm(primaryFixtureRoot, { recursive: true, force: true });
});

async function responseJSON(pathname, options) {
  const response = await fetch(`${baseURL}${pathname}`, options);
  if (!response.ok) throw new Error(`${pathname} failed: ${response.status} ${await response.text()}`);
  return response.json();
}

function waitForLoopbackAddress(child) {
  return new Promise((resolve, reject) => {
    let stderr = '';
    const onData = output => {
      stderr += output.toString();
      const match = stderr.match(/http:\/\/([^\s]+)/);
      if (match) {
        cleanup();
        resolve(`http://${match[1]}`);
      }
    };
    const onExit = code => {
      cleanup();
      reject(new Error(`embedded binary exited early: ${code}; stderr: ${stderr}`));
    };
    const cleanup = () => {
      child.stderr.off('data', onData);
      child.off('exit', onExit);
    };
    child.stderr.on('data', onData);
    child.once('exit', onExit);
  });
}

async function commentFixtureMetadata() {
  const fileResponse = await responseJSON('/api/files');
  return { codePaths: fileResponse.files.filter(file => file.path.endsWith('.go')).map(file => file.path), markdownPaths: fileResponse.files.filter(file => file.path.endsWith('.md')).map(file => file.path) };
}

async function createChangedRepository(root, name) {
  const repo = path.join(root, name);
  await execFile('git', ['init', '-b', 'main', repo]);
  await execFile('git', ['config', 'user.email', 'browser-fixture@example.test'], { cwd: repo });
  await execFile('git', ['config', 'user.name', 'Browser Fixture'], { cwd: repo });
  await writeFile(path.join(repo, 'same.txt'), 'base line\n');
  await execFile('git', ['add', 'same.txt'], { cwd: repo });
  await execFile('git', ['commit', '-m', 'base'], { cwd: repo });
  await execFile('git', ['checkout', '-b', 'feature'], { cwd: repo });
  await writeFile(path.join(repo, 'same.txt'), `${name} changed line\n`);
  await execFile('git', ['add', 'same.txt'], { cwd: repo });
  await execFile('git', ['commit', '-m', 'change same path'], { cwd: repo });
  return repo;
}

async function createPrimaryReviewRepository(root) {
  const repo = path.join(root, 'review');
  await execFile('git', ['init', '-b', 'main', repo]);
  await execFile('git', ['config', 'user.email', 'browser-fixture@example.test'], { cwd: repo });
  await execFile('git', ['config', 'user.name', 'Browser Fixture'], { cwd: repo });
  await writeFile(path.join(repo, 'review.go'), 'package review\n\nfunc Value() int { return 1 }\n');
  await writeFile(path.join(repo, 'plan.md'), '# Plan\n\nBefore intro\n\n## Details\n\nBefore detail\n');
  await writeFile(path.join(repo, '.gitignore'), 'dist/\n');
  await execFile('git', ['add', '.'], { cwd: repo });
  await execFile('git', ['commit', '-m', 'base'], { cwd: repo });
  await execFile('git', ['checkout', '-b', 'feature'], { cwd: repo });
  await writeFile(path.join(repo, 'review.go'), 'package review\n\nfunc Value() int { return 2 }\n');
  await writeFile(path.join(repo, 'plan.md'), '# Plan\n\nAfter intro\n\n## Details\n\nAfter detail\n');
  await execFile('git', ['add', '.'], { cwd: repo });
  await execFile('git', ['commit', '-m', 'review changes'], { cwd: repo });
  return repo;
}

async function createManyWorktrees(repository, root, count) {
  for (let index = 0; index < count; index += 1) {
    const branch = `review-worktree-${String(index).padStart(2, '0')}`;
    const worktree = path.join(root, `checkout-${String(index).padStart(2, '0')}`);
    await execFile('git', ['worktree', 'add', '-b', branch, worktree, 'main'], { cwd: repository });
  }
}

async function createLargeDiffRepository(root, name) {
  const repo = path.join(root, name);
  await execFile('git', ['init', '-b', 'main', repo]);
  await execFile('git', ['config', 'user.email', 'browser-fixture@example.test'], { cwd: repo });
  await execFile('git', ['config', 'user.name', 'Browser Fixture'], { cwd: repo });
  await writeFile(path.join(repo, 'generated.txt'), Array.from({ length: 6000 }, (_, index) => `before ${index}\n`).join(''));
  await execFile('git', ['add', 'generated.txt'], { cwd: repo });
  await execFile('git', ['commit', '-m', 'base generated file'], { cwd: repo });
  await execFile('git', ['checkout', '-b', 'feature'], { cwd: repo });
  await writeFile(path.join(repo, 'generated.txt'), Array.from({ length: 6000 }, (_, index) => `after ${index}\n`).join(''));
  await execFile('git', ['add', 'generated.txt'], { cwd: repo });
  await execFile('git', ['commit', '-m', 'change generated file'], { cwd: repo });
  return repo;
}

async function createLargeMarkdownRepository(root, name) {
  const repo = path.join(root, name);
  await execFile('git', ['init', '-b', 'main', repo]);
  await execFile('git', ['config', 'user.email', 'browser-fixture@example.test'], { cwd: repo });
  await execFile('git', ['config', 'user.name', 'Browser Fixture'], { cwd: repo });
  await writeFile(path.join(repo, 'plan.md'), Array.from({ length: 3000 }, (_, index) => `Before block ${index}\n\n`).join(''));
  await execFile('git', ['add', 'plan.md'], { cwd: repo });
  await execFile('git', ['commit', '-m', 'base plan'], { cwd: repo });
  await execFile('git', ['checkout', '-b', 'feature'], { cwd: repo });
  await writeFile(path.join(repo, 'plan.md'), Array.from({ length: 3000 }, (_, index) => `After block ${index}\n\n`).join(''));
  await execFile('git', ['add', 'plan.md'], { cwd: repo });
  await execFile('git', ['commit', '-m', 'change plan'], { cwd: repo });
  return repo;
}

async function startEmbeddedBinary(cwd) {
  const isolatedStateDir = await mkdtemp(path.join(tmpdir(), 'code-review-workspace-state-'));
  const binary = path.resolve(process.cwd(), 'dist/codereview');
  const child = spawn(binary, ['--no-open', '--state-dir', isolatedStateDir, '--depth', '1'], {
    cwd,
    stdio: ['ignore', 'ignore', 'pipe'],
  });
  const baseURL = await waitForLoopbackAddress(child);
  return { child, baseURL, stateDir: isolatedStateDir };
}

async function stopEmbeddedBinary(instance) {
  if (instance.child.exitCode === null && !instance.child.killed) {
    instance.child.kill('SIGTERM');
    await once(instance.child, 'exit');
  }
  await rm(instance.stateDir, { recursive: true, force: true });
}

test('embedded binary hydrates offline without CSP or browser errors', async ({ browser }) => {
  const context = await browser.newContext();
  await context.route('**/*', route => {
    const url = new URL(route.request().url());
    return url.hostname === '127.0.0.1' ? route.continue() : route.abort();
  });
  const page = await context.newPage();
  const errors = [];
  page.on('console', message => {
    if (message.type() === 'error') errors.push(message.text());
  });
  page.on('pageerror', error => errors.push(error.message));
  const response = await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  expect(response?.ok()).toBeTruthy();
  await expect(page.locator('body')).not.toContainText('Server shut down.');
  await expect.poll(() => page.evaluate(() => performance.getEntriesByType('resource').some(entry => entry.name.includes('/api/info')))).toBeTruthy();
  expect(errors.filter(error => /csp|content security|blocked|hydration|uncaught/i.test(error))).toEqual([]);
  await context.close();
});

test('mobile review keeps the diff primary and presents navigators as bounded overlays', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const page = await context.newPage();
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });

  await expect(page.locator('.diff-area')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();

  const filesButton = page.getByRole('button', { name: 'Open file navigator' });
  await expect(filesButton).toBeVisible();
  await filesButton.click();
  await expect(page.locator('.sidebar')).toBeVisible();
  await expect(page.locator('#file-filter')).toBeFocused();
  await page.keyboard.press('Tab');
  expect(await page.locator('.sidebar').evaluate(element => element.contains(document.activeElement))).toBeTruthy();
  await page.keyboard.press('Escape');
  await expect(page.locator('.sidebar-backdrop')).toHaveCount(0);
  await expect(filesButton).toBeFocused();

  await filesButton.click();
  await expect(page.locator('.sidebar')).toBeVisible();
  await page.waitForTimeout(220);
  const sidebarBox = await page.locator('.sidebar').boundingBox();
  expect(sidebarBox?.x).toBeGreaterThanOrEqual(0);
  expect(sidebarBox?.width).toBeLessThanOrEqual(390);

  await page.locator('.sidebar-backdrop').click({ position: { x: 380, y: 400 } });
  await expect(page.locator('.sidebar-backdrop')).toHaveCount(0);

  const reviewButton = page.getByRole('button', { name: /open review drawer/i });
  await reviewButton.click();
  const drawerBox = await page.locator('.drawer').boundingBox();
  expect(drawerBox?.x).toBeGreaterThanOrEqual(0);
  expect(drawerBox?.width).toBeLessThanOrEqual(390);
  await expect(page.getByRole('button', { name: /close review panel/i })).toBeFocused();
  await page.keyboard.press('Tab');
  expect(await page.locator('.drawer').evaluate(element => element.contains(document.activeElement))).toBeTruthy();
  await page.keyboard.press('Escape');
  await expect(page.locator('.drawer-host.drawer-hidden')).toHaveCount(1);
  await context.close();
});

test('worktree management stays searchable, keyboard-operable, and bounded with 12 linked worktrees', async ({ browser }) => {
  const workspace = await mkdtemp(path.join(tmpdir(), 'code-review-many-worktrees-'));
  const worktreeRoot = await mkdtemp(path.join(tmpdir(), 'code-review-many-linked-worktrees-'));
  let workspaceServer;
  try {
    const repository = await createChangedRepository(workspace, 'alpha');
    await createManyWorktrees(repository, worktreeRoot, 12);
    workspaceServer = await startEmbeddedBinary(workspace);
    const context = await browser.newContext({ viewport: { width: 320, height: 700 } });
    const page = await context.newPage();
    await page.goto(workspaceServer.baseURL, { waitUntil: 'domcontentloaded' });
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();

    for (const width of [375, 390, 768, 1024, 1440, 2560]) {
      await page.setViewportSize({ width, height: 844 });
      await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy();
    }

    const trigger = page.getByRole('button', { name: /open workspace/i });
    await trigger.click();
    const dialog = page.getByRole('dialog', { name: 'Workspace' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('tab', { name: /repositories/i })).toBeVisible();
    await expect(dialog.getByRole('tab', { name: /worktrees/i })).toBeVisible();
    await expect(dialog.getByRole('tab', { name: /submodules/i })).toBeVisible();
    await dialog.getByRole('tab', { name: /worktrees/i }).click();
    await expect(dialog.locator('.worktree-item')).toHaveCount(13);
    await expect(page.locator('#workspace-filter')).toBeFocused();
    await page.locator('#workspace-filter').fill('review-worktree-11');
    await expect(dialog.locator('.worktree-item')).toHaveCount(1);
    await expect(dialog.locator('.worktree-item')).toContainText('review-worktree-11');
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await context.close();
  } finally {
    if (workspaceServer) await stopEmbeddedBinary(workspaceServer);
    await rm(workspace, { recursive: true, force: true });
    await rm(worktreeRoot, { recursive: true, force: true });
  }
});

test('workspace context modal reuses recent data and refreshes on demand', async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  let repositoryRequests = 0;
  page.on('request', request => {
    if (new URL(request.url()).pathname === '/api/repositories') repositoryRequests += 1;
  });
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  await expect(page.locator('.refresh-btn')).toBeEnabled();
  await expect(page.locator('[data-testid="review-loading-indicator"]')).toHaveCount(0);

  const trigger = page.getByRole('button', { name: /open workspace/i });
  const requestsBeforeOpen = repositoryRequests;
  await trigger.click();
  let dialog = page.getByRole('dialog', { name: 'Workspace' });
  await expect(dialog).toBeVisible();
  await expect.poll(() => repositoryRequests).toBeGreaterThan(requestsBeforeOpen);
  const requestsAfterInitialLoad = repositoryRequests;
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toHaveCount(0);

  await trigger.click();
  dialog = page.getByRole('dialog', { name: 'Workspace' });
  await expect(dialog).toBeVisible();
  await expect.poll(() => repositoryRequests).toBe(requestsAfterInitialLoad);
  await expect(dialog.getByText('Updated just now')).toBeVisible();

  await dialog.getByRole('button', { name: 'Refresh workspace contexts' }).click();
  await expect.poll(() => repositoryRequests).toBe(requestsAfterInitialLoad + 1);
  await expect(dialog.getByText('Updated just now')).toBeVisible();
  await context.close();
});

test('theme follows system changes until an explicit choice and dialogs close from keyboard focus', async ({ browser }) => {
  const context = await browser.newContext({ colorScheme: 'dark' });
  const page = await context.newPage();
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.emulateMedia({ colorScheme: 'light' });
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await page.getByRole('button', { name: 'Switch to dark mode' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.emulateMedia({ colorScheme: 'light' });
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

  const help = page.getByRole('button', { name: /keyboard shortcuts/i });
  await help.click();
  const shortcuts = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
  await expect(shortcuts).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(shortcuts).toHaveCount(0);
  await expect(help).toBeFocused();

  const worktrees = page.getByRole('button', { name: /open workspace/i });
  await worktrees.click();
  const worktreeDialog = page.getByRole('dialog', { name: 'Workspace' });
  await expect(worktreeDialog).toBeVisible();
  await worktreeDialog.getByRole('tab', { name: /worktrees/i }).click();
  await page.keyboard.press('Escape');
  await expect(worktreeDialog).toHaveCount(0);
  await expect(worktrees).toBeFocused();
  await context.close();
});

test('embedded binary marks a bounded large diff instead of presenting it as complete', async ({ browser }) => {
  const root = await mkdtemp(path.join(tmpdir(), 'code-review-large-diff-'));
  let largeServer;
  try {
    const repo = await createLargeDiffRepository(root, 'large');
    largeServer = await startEmbeddedBinary(repo);
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(largeServer.baseURL, { waitUntil: 'domcontentloaded' });
		await expect(page.getByRole('option', { name: /modified: generated\.txt/i })).toBeVisible({ timeout: 10_000 });
		const bounded = await page.evaluate(async () => {
			const files = await fetch('/api/files').then(response => response.json());
			const response = await fetch(`/api/diff/generated.txt?a=main&b=working-tree&snapshot=${encodeURIComponent(files.snapshot.id)}`);
			return { status: response.status, body: await response.json() };
		});
		expect(bounded.status, JSON.stringify(bounded.body)).toBe(200);
		expect(bounded.body.diff.truncated).toBe(true);
    await page.getByRole('option', { name: /modified: generated\.txt/i }).click();
		await expect(page.locator('.split-diff > .truncated-notice')).toContainText('This diff is limited to 5,000 lines');
    await context.close();
  } finally {
    if (largeServer) await stopEmbeddedBinary(largeServer);
    await rm(root, { recursive: true, force: true });
  }
});

test('full-file requests show an unchanged file when the selected range has no diff', async ({ page }) => {
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  const files = await responseJSON('/api/files');
  const response = await page.evaluate(async snapshot => {
    const result = await fetch(`/api/diff/.gitignore?a=main&b=working-tree&context=10000&snapshot=${encodeURIComponent(snapshot)}`);
    return { status: result.status, body: await result.json() };
  }, files.snapshot.id);
  expect(response.status, JSON.stringify(response.body)).toBe(200);
  expect(response.body.diff.fullFile).toBe(true);
  expect(response.body.diff.hunks[0].lines.map(line => line.content)).toEqual(['dist/']);
});

test('embedded binary bounds rendered Markdown blocks with a Code-view fallback', async ({ browser }) => {
  const root = await mkdtemp(path.join(tmpdir(), 'code-review-large-markdown-'));
  let markdownServer;
  try {
    const repo = await createLargeMarkdownRepository(root, 'markdown');
    markdownServer = await startEmbeddedBinary(repo);
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(markdownServer.baseURL, { waitUntil: 'domcontentloaded' });
    await page.getByRole('option', { name: /modified: plan\.md/i }).click();
    await page.getByRole('button', { name: 'Rendered', exact: true }).click();
		await expect.poll(() => page.locator('.old-body .block-wrapper').count()).toBeGreaterThan(0);
		expect(await page.locator('.old-body .block-wrapper').count()).toBe(1000);
    await expect(page.locator('.render-limit-notice')).toContainText('Use Code view');
    await expect(page.locator('.old-body .block-wrapper')).toHaveCount(1000);
    await expect(page.locator('.new-body .block-wrapper')).toHaveCount(1000);
    await context.close();
  } finally {
    if (markdownServer) await stopEmbeddedBinary(markdownServer);
    await rm(root, { recursive: true, force: true });
  }
});

test('embedded binary restores valid navigation and safely ignores invalid URL state', async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto(`${baseURL}?file=not-a-file&view=not-a-view`, { waitUntil: 'domcontentloaded' });
  const files = page.locator('button.file-item');
  await expect(files.first()).toBeVisible();
  await expect(page.locator('button.file-item[aria-selected="true"]')).toHaveCount(0);

  const selected = files.first();
  const label = await selected.getAttribute('aria-label');
  await selected.click();
  await expect(selected).toHaveAttribute('aria-selected', 'true');
  await expect.poll(() => new URL(page.url()).searchParams.get('file')).not.toBeNull();
  await page.reload({ waitUntil: 'domcontentloaded' });
  const selectedOption = page.getByRole('listbox', { name: /changed files/i }).getByRole('option', { selected: true });
  await expect(selectedOption).toHaveCount(1);
  await expect(selectedOption).toContainText(label?.split(': ').at(-1) ?? '');
  const selectedRow = selectedOption.locator('..');
  const markReviewed = selectedRow.getByRole('button', { name: /mark .* reviewed/i });
  await expect(markReviewed).toBeVisible();
  await markReviewed.click();
  await expect(selectedRow.getByRole('button', { name: /mark .* unreviewed/i })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(selectedOption).toBeVisible();
  await page.getByRole('button', { name: /open review drawer/i }).click();
  await expect(page.getByRole('button', { name: /close review panel/i })).toBeVisible();
  await context.close();
});

test('embedded binary keeps active review state when a context switch is cancelled', async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  await expect(page.locator('button.file-item').first()).toBeVisible();
  await page.getByRole('button', { name: /open review drawer/i }).click();
  await page.getByRole('radio', { name: /approve/i }).click();
  const base = page.getByRole('combobox', { name: /select base branch/i });
  await expect(base).not.toHaveValue('');
  const original = await base.inputValue();
  const candidate = (await base.locator('option').allTextContents()).find(branch => branch !== original);
  expect(candidate).toBeTruthy();
  page.once('dialog', dialog => dialog.dismiss());
  await base.selectOption({ label: candidate });
  await expect(base).toHaveValue(original);
  await expect(page.getByRole('radio', { name: /approve/i })).toHaveAttribute('aria-checked', 'true');
  await context.close();
});

test('persisted comments remain anchored in split, unified, and rendered Markdown views', async ({ page }) => {
  const { codePaths, markdownPaths } = await commentFixtureMetadata();
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  let codePath;
  let oldLineNumber;
  let newLineNumber;
  for (const candidate of codePaths) {
    await page.locator('button.file-item').filter({ hasText: candidate }).click();
    await expect(page.locator('.split-diff')).toHaveAttribute('data-file-path', candidate);
    const oldRows = page.locator('.old-side .diff-line[data-old-line]:not([data-old-line=""])');
    const newRows = page.locator('.new-side .diff-line[data-new-line]:not([data-new-line=""])');
    if (await oldRows.count() > 0 && await newRows.count() > 0) {
      codePath = candidate;
      oldLineNumber = await oldRows.first().getAttribute('data-old-line');
      newLineNumber = await newRows.first().getAttribute('data-new-line');
      break;
    }
  }
  if (!codePath || !oldLineNumber || !newLineNumber) throw new Error('fixture needs a split code diff with both sides');
  const oldTarget = page.locator(`.old-side [data-old-line="${oldLineNumber}"]`);
  const newTarget = page.locator(`.new-side [data-new-line="${newLineNumber}"]`);
  await expect(oldTarget).toHaveCount(1);
  await expect(newTarget).toHaveCount(1);
  await oldTarget.getByRole('button', { name: /add comment/i }).evaluate(button => button.click());
  await page.getByRole('textbox', { name: /add a comment/i }).fill('persisted old-side comment');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await newTarget.getByRole('button', { name: /add comment/i }).evaluate(button => button.click());
  await page.getByRole('textbox', { name: /add a comment/i }).fill('persisted new-side comment');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(oldTarget).toHaveCount(1);
  await expect(newTarget).toHaveCount(1);
  await expect(page.locator('.old-side .comment-text', { hasText: 'persisted old-side comment' })).toHaveCount(1);
  await expect(page.locator('.new-side .comment-text', { hasText: 'persisted new-side comment' })).toHaveCount(1);
  await page.getByRole('button', { name: /open review drawer/i }).click();
  await page.getByRole('button', { name: /comments \(/i }).click();
  const oldJump = page.locator(`.jump-link[aria-label^="Jump to ${codePath}:old:"]`);
  await expect(oldJump).toHaveCount(1);
  await oldJump.click();
  await expect(oldTarget).toHaveClass(/line-highlight/);
  await page.getByRole('button', { name: `Edit comment on ${codePath}:old:${oldLineNumber}` }).click();
  await page.locator('.edit-textarea').fill('edited old-side comment');
  await page.locator('.comment-edit-form').getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.locator('.old-side .comment-text', { hasText: 'edited old-side comment' })).toHaveCount(1);
  await page.getByRole('button', { name: `Resolve comment on ${codePath}:old:${oldLineNumber}` }).click();
  await expect(page.locator('.old-side .comment-status', { hasText: 'Resolved' })).toHaveCount(1);
  await page.getByRole('button', { name: `Delete comment on ${codePath}:new:${newLineNumber}` }).click();
  await expect(page.getByRole('button', { name: 'Undo', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Undo', exact: true }).click();
  await page.getByRole('button', { name: /export review as markdown/i }).click();
  await expect(page.locator('.submit-feedback[role="status"]')).toContainText(/Review copied|Clipboard access was denied/);
  await page.getByRole('button', { name: /close review panel/i }).click();

  await page.getByRole('button', { name: /switch to unified view/i }).click();
  await expect(page.locator('.comment-text', { hasText: 'edited old-side comment' })).toHaveCount(1);
  await expect(page.locator('.comment-text', { hasText: 'persisted new-side comment' })).toHaveCount(1);
  await page.getByRole('button', { name: /switch to split view/i }).click();

  const markdownFile = page.locator('button.file-item').filter({ hasText: markdownPaths[0] });
  await expect(markdownFile).toBeVisible();
  await markdownFile.click();
  await expect(page.locator('.split-diff')).toHaveAttribute('data-file-path', markdownPaths[0]);
  await expect(page.getByRole('button', { name: 'Rendered', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Rendered', exact: true }).click();
  const oldSide = page.locator('.rendered-side').first();
  const newSide = page.locator('.rendered-side').nth(1);
  await expect(oldSide).toBeVisible();
  await expect(oldSide.getByRole('button', { name: /comment on old markdown block/i }).first()).toBeVisible();
  await oldSide.getByRole('button', { name: /comment on old markdown block/i }).first().click();
  await oldSide.getByRole('textbox', { name: /add a comment/i }).fill('persisted old-block comment');
  await oldSide.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(oldSide.locator('.comment-text', { hasText: 'persisted old-block comment' })).toHaveCount(1);
  await newSide.getByRole('button', { name: /comment on markdown block/i }).first().click();
  await newSide.getByRole('textbox', { name: /add a comment/i }).fill('persisted new-block comment');
  await newSide.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(oldSide.locator('.comment-text', { hasText: 'persisted old-block comment' })).toHaveCount(1);
  await expect(newSide.locator('.comment-text', { hasText: 'persisted new-block comment' })).toHaveCount(1);

  const detailsBlock = newSide.locator('.block-wrapper[data-source-line="5"]');
  await expect(detailsBlock).toHaveCount(1);
  await detailsBlock.getByRole('button', { name: /comment on markdown block at line 5/i }).click();
  await detailsBlock.getByRole('textbox', { name: /add a comment/i }).fill('persisted source-line block comment');
  await detailsBlock.getByRole('button', { name: 'Save', exact: true }).click();
  await page.getByRole('button', { name: 'Code', exact: true }).click();
  const sourceLine = page.locator('.new-side .diff-line[data-new-line="5"]');
  await expect(sourceLine).toHaveCount(1);
  await expect(sourceLine.locator('xpath=following-sibling::*[1]').locator('.comment-text', { hasText: 'persisted source-line block comment' })).toHaveCount(1);

  await expect(page.locator('.save-status .status.saved')).toBeVisible({ timeout: 10_000 });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByRole('button', { name: 'Rendered', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Rendered', exact: true }).click();
  await expect(page.locator('.rendered-side').first().locator('.comment-text', { hasText: 'persisted old-block comment' })).toHaveCount(1);
  await expect(page.locator('.rendered-side').nth(1).locator('.comment-text', { hasText: 'persisted new-block comment' })).toHaveCount(1);
});

test('same-path comments and jumps remain scoped to their repository context', async ({ browser }) => {
  const workspace = await mkdtemp(path.join(tmpdir(), 'code-review-workspace-'));
  let workspaceServer;
  try {
    await createChangedRepository(workspace, 'alpha');
    await createChangedRepository(workspace, 'beta');
    workspaceServer = await startEmbeddedBinary(workspace);
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(workspaceServer.baseURL, { waitUntil: 'domcontentloaded' });
    await page.evaluate(() => { window.confirm = () => true; });
    const workspaceTrigger = page.getByRole('button', { name: /open workspace/i });
    await workspaceTrigger.click();
    const initialDialog = page.getByRole('dialog', { name: 'Workspace' });
    const alphaRow = initialDialog.locator('#workspace-repositories .context-row').filter({ hasText: 'alpha' });
    await expect(alphaRow).toHaveCount(1, { timeout: 15_000 });
    const alphaValue = await alphaRow.locator('.context-row-main span').first().textContent();
    if (!alphaValue) throw new Error('workspace fixture active repository is missing');
    await page.keyboard.press('Escape');

    async function openRepository(name) {
      await workspaceTrigger.click();
      const dialog = page.getByRole('dialog', { name: 'Workspace' });
      await dialog.getByRole('tab', { name: /repositories/i }).click();
      const row = dialog.locator('#workspace-repositories .context-row').filter({ hasText: name });
      await expect(row).toHaveCount(1, { timeout: 15_000 });
      await row.getByRole('button', { name: 'Open review' }).click();
    }

    async function saveOldSideComment(text) {
      const fileOption = page.getByRole('option', { name: /modified: same\.txt/i });
      await expect(fileOption).toBeVisible({ timeout: 15_000 });
      await fileOption.click();
      const oldRow = page.locator('.old-side .diff-line[data-old-line]:not([data-old-line=""])');
      await expect(oldRow).toHaveCount(1, { timeout: 10_000 });
      await oldRow.getByRole('button', { name: /add comment/i }).evaluate(button => button.click());
      await page.getByRole('textbox', { name: /add a comment/i }).fill(text);
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(page.locator('.old-side .comment-text', { hasText: text })).toHaveCount(1);
    }

    await saveOldSideComment('alpha same-path comment');
    await openRepository('beta');
    const betaValue = await page.locator('.repo-info').getAttribute('title');
    if (!betaValue) throw new Error('beta repository did not become active');
    await expect(page.locator('.repo-info')).toHaveAttribute('title', betaValue);
    await saveOldSideComment('beta same-path comment');

    await openRepository('alpha');
    await expect(page.locator('.repo-info')).toHaveAttribute('title', alphaValue);
    await page.getByRole('option', { name: /modified: same\.txt/i }).click();
    await expect(page.locator('.old-side .comment-text', { hasText: 'alpha same-path comment' })).toHaveCount(1);
    await expect(page.locator('.comment-text', { hasText: 'beta same-path comment' })).toHaveCount(0);
    await page.getByRole('button', { name: /open review drawer/i }).click();
    await page.getByRole('button', { name: /comments \(/i }).click();
    await page.getByRole('button', { name: /jump to same\.txt:old:1/i }).click();
    await expect(page.locator('.split-diff[data-file-path="same.txt"] .old-side .diff-line[data-old-line="1"]')).toHaveClass(/line-highlight/);

    await context.close();
  } finally {
    if (workspaceServer) await stopEmbeddedBinary(workspaceServer);
    await rm(workspace, { recursive: true, force: true });
  }
});

test('workspace navigation exposes a linked worktree as its own dirty context', async ({ browser }) => {
  const workspace = await mkdtemp(path.join(tmpdir(), 'code-review-worktree-workspace-'));
  const worktreeRoot = await mkdtemp(path.join(tmpdir(), 'code-review-linked-worktree-'));
  let workspaceServer;
  try {
    const repository = await createChangedRepository(workspace, 'alpha');
    const worktree = path.join(worktreeRoot, 'alternate');
    await execFile('git', ['worktree', 'add', '-b', 'alternate', worktree, 'main'], { cwd: repository });
    await writeFile(path.join(worktree, 'same.txt'), 'alternate dirty line\n');
    workspaceServer = await startEmbeddedBinary(workspace);
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(workspaceServer.baseURL, { waitUntil: 'domcontentloaded' });
    await page.evaluate(() => { window.confirm = () => true; });
    await expect(page.locator('.repo-info .worktree-count-badge')).toHaveCount(0);
    await expect(page.locator('.workspace-action')).toBeVisible();
    await page.getByRole('button', { name: /open workspace/i }).click();
    const workspaceDialog = page.getByRole('dialog', { name: 'Workspace' });
    await workspaceDialog.getByRole('tab', { name: /worktrees/i }).click();
    const worktreeRow = workspaceDialog.locator('.worktree-item').filter({ hasText: 'alternate' });
    await expect(worktreeRow).toHaveCount(1, { timeout: 15_000 });
    const worktreeValue = await worktreeRow.locator('.context-row-main span').first().textContent();
    if (!worktreeValue) throw new Error('linked worktree row is incomplete');
    await worktreeRow.getByRole('button', { name: 'Open review' }).click();
    await expect(page.locator('.repo-info')).toHaveAttribute('title', worktreeValue);
    await expect(page.locator('.repo-info')).toContainText('worktree');
    await expect(page.getByRole('option', { name: /modified: same\.txt/i })).toBeVisible();

    await page.getByRole('button', { name: /open workspace/i }).click();
    const returnDialog = page.getByRole('dialog', { name: 'Workspace' });
    await returnDialog.getByRole('tab', { name: /worktrees/i }).click();
    const mainWorktree = returnDialog.locator('.worktree-item').filter({ hasText: repository });
    await expect(mainWorktree).toHaveCount(1, { timeout: 15_000 });
    await mainWorktree.getByRole('button', { name: 'Open review' }).click();
    await expect(page.locator('.repo-info')).not.toContainText('worktree');
    await expect(page.getByRole('option', { name: /modified: same\.txt/i })).toBeVisible();
    await context.close();
  } finally {
    if (workspaceServer) await stopEmbeddedBinary(workspaceServer);
    await rm(workspace, { recursive: true, force: true });
    await rm(worktreeRoot, { recursive: true, force: true });
  }
});

test('embedded binary distinguishes the parent gitlink from dirty child submodule state', async ({ browser }) => {
  const root = await mkdtemp(path.join(tmpdir(), 'code-review-submodule-'));
  let submoduleServer;
  try {
    const parent = await createChangedRepository(root, 'parent');
    const child = await createChangedRepository(root, 'child');
    await execFile('git', ['-c', 'protocol.file.allow=always', 'submodule', 'add', child, 'vendor/child'], { cwd: parent });
    await execFile('git', ['commit', '-am', 'add child submodule'], { cwd: parent });
    await writeFile(path.join(parent, 'vendor/child', 'dirty.txt'), 'dirty child state\n');
    submoduleServer = await startEmbeddedBinary(parent);
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(submoduleServer.baseURL, { waitUntil: 'domcontentloaded' });
    await page.getByRole('button', { name: /open workspace/i }).click();
    const workspaceDialog = page.getByRole('dialog', { name: 'Workspace' });
    await workspaceDialog.getByRole('tab', { name: /submodules/i }).click();
    await expect(page.locator('.context-dialog')).toContainText('vendor/child');
    await expect(page.locator('.context-dialog')).toContainText('dirty');
    const viewSubmoduleDiff = page.getByRole('button', { name: 'View diff', exact: true });
    await expect(viewSubmoduleDiff).toBeEnabled({ timeout: 10_000 });
    await viewSubmoduleDiff.click();
    await expect(page.locator('.submodule-diff')).toContainText('Parent records');
    await expect(page.locator('.submodule-diff')).toContainText('with local changes');
    await context.close();
  } finally {
    if (submoduleServer) await stopEmbeddedBinary(submoduleServer);
    await rm(root, { recursive: true, force: true });
  }
});

test('a rejected repository switch restores the active review controls', async ({ browser }) => {
  const workspace = await mkdtemp(path.join(tmpdir(), 'code-review-workspace-failure-'));
  let workspaceServer;
  try {
    await createChangedRepository(workspace, 'alpha');
    await createChangedRepository(workspace, 'beta');
    workspaceServer = await startEmbeddedBinary(workspace);
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(workspaceServer.baseURL, { waitUntil: 'domcontentloaded' });
    await page.getByRole('button', { name: /open workspace/i }).click();
    const workspaceDialog = page.getByRole('dialog', { name: 'Workspace' });
    await workspaceDialog.getByRole('tab', { name: /repositories/i }).click();
    const betaRow = workspaceDialog.locator('#workspace-repositories .context-row').filter({ hasText: 'beta' });
    await expect(betaRow).toHaveCount(1, { timeout: 15_000 });
    await page.route('**/api/repositories/switch', route => route.fulfill({
      status: 500,
      contentType: 'application/json',
      body: JSON.stringify({ error: 'simulated switch failure' }),
    }));
    await betaRow.getByRole('button', { name: 'Open review' }).click();
    await expect(page.getByRole('alert')).toContainText('simulated switch failure');
    await expect(page.getByRole('button', { name: /open workspace/i })).toBeEnabled();
    await expect(page.getByRole('button', { name: /open review drawer/i })).toBeEnabled();
    await context.close();
  } finally {
    if (workspaceServer) await stopEmbeddedBinary(workspaceServer);
    await rm(workspace, { recursive: true, force: true });
  }
});

test('a stale comment remains visible and explains why its anchor cannot be jumped to', async ({ browser }) => {
  const info = await responseJSON('/api/info');
  const files = await responseJSON('/api/files');
  const filePath = files.files[0]?.path;
  if (!filePath) throw new Error('fixture requires one changed file');
  const response = await fetch(`${baseURL}/api/draft`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': info.csrfToken },
    body: JSON.stringify({
      contextKey: info.contextKey,
      revision: 1,
      comments: [{
        id: 'stale-anchor-comment', fileKey: `${info.repoKey}:${filePath}`, repo: info.repoKey,
        filePath, lineNumber: 9999, lineType: 'old', content: 'stale anchor comment', codeSnippet: 'missing line',
        checkpointSha: '', resolved: false, sessionId: '',
        anchor: { version: 1, snapshotId: 'obsolete-snapshot', fileKey: `${info.repoKey}:${filePath}`, side: 'old', lineNumber: 9999, reassociation: 'stale' },
      }],
    }),
  });
  expect(response.status).toBe(200);
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  await page.getByRole('button', { name: /open review drawer/i }).click();
  await page.getByRole('button', { name: /comments \(/i }).click();
  await page.getByLabel('Filter comments').selectOption('stale');
  await expect(page.getByText('stale anchor comment')).toBeVisible();
  await page.getByRole('button', { name: /jump to .*:old:9999/i }).click();
  await expect(page.getByRole('alert')).toContainText(/anchor is not present.*reload or re-anchor/i);
  await context.close();
});

test('refresh loads the new file list when the saved draft is stale', async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  await expect(page.getByRole('button', { name: 'Refresh files' })).toBeEnabled({ timeout: 10_000 });

  const info = await responseJSON('/api/info');
  const files = await responseJSON('/api/files');
  const stalePath = path.join(primaryFixtureRoot, 'review', 'agent-refresh.txt');
  const draftResponse = await fetch(`${baseURL}/api/draft`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': info.csrfToken },
    body: JSON.stringify({ contextKey: info.contextKey, snapshotId: files.snapshot.id, summary: 'draft before agent change' }),
  });
  expect(draftResponse.status).toBe(200);

  try {
    await writeFile(stalePath, 'created by the agent\n');
    await page.getByRole('button', { name: 'Refresh files' }).click();
    await expect(page.getByRole('option', { name: /added: agent-refresh\.txt/i })).toBeVisible({ timeout: 10_000 });
    await expect(page.getByRole('alert')).toContainText(/saved draft was not restored because the repository changed/i);
  } finally {
    await context.close();
    await rm(stalePath, { force: true });
  }
});

test('refresh exposes visible progress while review files are loading', async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto(baseURL, { waitUntil: 'domcontentloaded' });
  const refresh = page.getByRole('button', { name: 'Refresh files' });
  await expect(refresh).toBeEnabled({ timeout: 10_000 });

  let releaseReload;
  const reloadStarted = new Promise(resolve => {
    page.route('**/api/reload', async route => {
      resolve();
      await new Promise(release => { releaseReload = release; });
      await route.continue();
    });
  });

  const refreshPromise = refresh.click();
  await reloadStarted;
  const loadingIndicator = page.locator('[data-testid="review-loading-indicator"]');
  await expect(loadingIndicator).toBeVisible();
  await expect(loadingIndicator).toHaveCSS('height', '3px');
  await expect(loadingIndicator).toHaveCSS('width', `${await page.evaluate(() => document.documentElement.clientWidth)}px`);
  releaseReload();
  await refreshPromise;
  await expect(page.locator('[data-testid="review-loading-indicator"]')).toBeHidden();
  await context.close();
});
