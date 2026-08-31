<script lang="ts">
  import { onMount, onDestroy, tick } from 'svelte';
  import { get } from 'svelte/store';
  import { appState, markFileViewed, resetReviewContext } from '$lib/state';
  import * as api from '$lib/api';
  import type { DiscoveryReport, RepositoryInfo, SubmoduleDiff } from '$lib/types';
  import { addError } from '$lib/errors';
  import { ContextController, detailRequestController } from '$lib/contextController';
  import { flushSave, saveStateStore } from '$lib/draft';
import { applyReviewContext, applyReviewTimeline, fetchInitialReviewContext, fetchReviewTimeline } from '$lib/reviewContext';
import {
  createWorkspaceCache,
  hasWorkspaceCache,
  isWorkspaceCacheFreshForTab,
  workspaceCacheUpdatedAt,
  type WorkspaceCache,
  type WorkspaceTab,
} from '$lib/workspaceCache';
  import SaveStatus from './SaveStatus.svelte';
  import ShortcutsHelp from './ShortcutsHelp.svelte';
  import { Columns, Rows, MessageSquare, GitBranch, GitCompare, RefreshCw, Folder, Package, GitMerge, Moon, Sun, HelpCircle } from 'lucide-svelte';

  let showShortcuts = false;
  let branches: string[] = [];
  let currentBranch = '';
  let baseBranch = '';
  let repoRoot = '';
  let repoPath = '';
  let isWorktree = false;
  let submodules: api.SubmoduleInfo[] = [];
  let worktrees: api.WorktreeInfo[] = [];
  let repositories: RepositoryInfo[] = [];
  let submoduleDiff: SubmoduleDiff | null = null;
  let submoduleLoading = '';
  type WorkspaceWorktreeRow = api.WorktreeInfo & { context?: RepositoryInfo };
  let showWorkspace = false;
  let workspaceTab: WorkspaceTab = 'repositories';
  let workspaceFilter = '';
	let workspaceLoading = false;
	let workspaceRefreshing = false;
  let workspaceCache: WorkspaceCache = createWorkspaceCache();
  let discoveryReport: DiscoveryReport | null = null;
  let filteredRepositories: RepositoryInfo[] = [];
  let workspaceWorktrees: WorkspaceWorktreeRow[] = [];
  let filteredWorkspaceWorktrees: WorkspaceWorktreeRow[] = [];
  let workspaceSubmodules: RepositoryInfo[] = [];
  let filteredWorkspaceSubmodules: RepositoryInfo[] = [];
  let isDark = false;
  let systemThemeQuery: MediaQueryList | undefined;
  let toolbarStarted = false;
  let stopStateSubscription: (() => void) | undefined;
  const toolbarController = new ContextController();
  const toolbarTimelineController = new ContextController();
  const workspaceController = new ContextController();
  const submoduleController = new ContextController();

  let showCreateForm = false;
  let newWorktreeBranch = '';
  let newWorktreePath = '';
  let worktreeError = '';
  let worktreeLoading = false;
  let contextDialog: HTMLElement | null = null;
  let contextTrigger: HTMLButtonElement | null = null;

  $: {
    const query = workspaceFilter.trim().toLowerCase();
    filteredRepositories = repositories.filter(repository => repository.type === 'repository' && matchesWorkspaceFilter(repository, query));
    const listedWorktrees = new Set(worktrees.map(worktree => worktree.path));
    const repositoryRoots = repositories.filter(repository => repository.type === 'repository' && !listedWorktrees.has(repository.root));
    const worktreeRows = [
      ...repositoryRoots.map(repository => repositoryWorktreeRow(repository)),
      ...worktrees.map(worktree => ({ ...worktree, context: repositories.find(repository => repository.root === worktree.path) })),
      ...repositories
        .filter(repository => repository.type === 'worktree' && !listedWorktrees.has(repository.root))
        .map(repository => repositoryWorktreeRow(repository)),
    ];
    workspaceWorktrees = worktreeRows.filter((worktree, index, rows) => rows.findIndex(candidate => candidate.path === worktree.path) === index);
    filteredWorkspaceWorktrees = workspaceWorktrees.filter(worktree => matchesWorkspaceFilter(worktree, query));
    workspaceSubmodules = repositories.filter(repository => repository.type === 'submodule');
    filteredWorkspaceSubmodules = workspaceSubmodules.filter(repository => matchesWorkspaceFilter(repository, query));
  }

  if (typeof window !== 'undefined') {
    const stored = localStorage.getItem('theme');
    if (stored) {
      isDark = stored === 'dark';
    } else {
      isDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
    }
    document.documentElement.setAttribute('data-theme', isDark ? 'dark' : 'light');
  }

  function applyInfo(info: api.ReviewInfo) {
    currentBranch = info.branch === 'HEAD' ? 'detached HEAD' : (info.branch ?? 'main');
    baseBranch = info.effectiveBase ?? info.branch ?? 'main';
    repoRoot = info.root ?? '';
    isWorktree = info.worktree ?? false;
    repoPath = pathBasename(repoRoot);
    $appState.activeContextKey = info.contextKey ?? null;
  }

  function pathBasename(value: string): string {
    return value.split(/[\\/]/).filter(Boolean).pop() ?? value;
  }

  function matchesWorkspaceFilter(value: { path?: string; root?: string; relativePath?: string; branch?: string; headSha?: string }, query: string): boolean {
    if (!query) return true;
    return [value.path, value.root, value.relativePath, value.branch, value.headSha]
      .filter((item): item is string => Boolean(item))
      .some(item => item.toLowerCase().includes(query));
  }

  function repositoryWorktreeRow(repository: RepositoryInfo): WorkspaceWorktreeRow {
    return {
      path: repository.root,
      headSha: repository.headSha,
      branch: repository.branch,
      isBare: false,
      isDetached: Boolean(repository.detached),
      locked: false,
      prunable: !repository.initialized,
      dirty: Boolean(repository.dirty),
      stagedCount: repository.stagedCount ?? 0,
      unstagedCount: repository.unstagedCount ?? 0,
      untrackedCount: repository.untrackedCount ?? 0,
      context: repository,
    };
  }

  function repositoryLabel(repository: RepositoryInfo): string {
    return repository.type === 'submodule' ? repository.relativePath : pathBasename(repository.root);
  }

  function repositoryParentLabel(repository: RepositoryInfo): string {
    if (!repository.parentKey) return 'Workspace root';
    const parent = repositories.find(item => item.key === repository.parentKey);
    return parent ? repositoryLabel(parent) : 'Nested repository';
  }

  function submoduleDetail(repository: RepositoryInfo): api.SubmoduleInfo | undefined {
    return submodules.find(submodule => submodule.path === repository.relativePath);
  }

  function activeWorkspaceCacheKey(): string | null {

    return $appState.activeContextKey || repoRoot || null;
  }

  function syncWorkspaceCacheContext(): void {
    const contextKey = activeWorkspaceCacheKey();
    if (workspaceCache.contextKey !== null && workspaceCache.contextKey !== contextKey) {
      workspaceCache = createWorkspaceCache(contextKey);
    } else if (workspaceCache.contextKey === null && contextKey !== null) {
      workspaceCache = { ...workspaceCache, contextKey };
    }
  }

  function invalidateWorkspaceCache(): void {
    workspaceCache = createWorkspaceCache(activeWorkspaceCacheKey());
  }

  function applyWorkspaceCache(tab: WorkspaceTab): void {
    const repositoryCache = workspaceCache.repositories;
    if (repositoryCache) {
      repositories = repositoryCache.value.contexts ?? [];
      discoveryReport = repositoryCache.value.discovery ?? null;
    }
    if (tab === 'worktrees' && workspaceCache.worktrees) worktrees = workspaceCache.worktrees.value;
    if (tab === 'submodules' && workspaceCache.submodules) submodules = workspaceCache.submodules.value;
  }

  function workspaceHasCachedData(tab: WorkspaceTab): boolean {
    return hasWorkspaceCache(workspaceCache, tab);
  }

  function workspaceUpdatedLabel(tab: WorkspaceTab): string {
    const updatedAt = workspaceCacheUpdatedAt(workspaceCache, tab);
    if (!updatedAt) return 'Not loaded';
    const age = Math.max(0, Date.now() - updatedAt);
    if (age < 1_000) return 'Updated just now';
    if (age < 60_000) return `Updated ${Math.floor(age / 1_000)}s ago`;
    return `Updated ${Math.floor(age / 60_000)}m ago`;
  }

  async function loadToolbar() {
    const info = $appState.info;
    if (!info) return;
    const request = toolbarController.begin();
    try {
      const branchesList = await api.fetchBranches({ signal: request.signal });
      if (!toolbarController.accepts(request.generation)) return false;
      branches = branchesList ?? [];
      applyInfo(info);
      $appState.activeRepositoryKey = info.repoKey ?? null;
      $appState.activeContextKey = info.contextKey ?? null;
      toolbarController.succeed(request.generation);
    } catch (e) {
      if (!toolbarController.fail(request.generation)) return;
      addError({ operation: 'Load repository controls', error: e, retry: () => { void loadToolbar(); } });
    }
  }

  onMount(() => {
    stopStateSubscription = appState.subscribe(state => {
      if (!toolbarStarted && state.info) {
        toolbarStarted = true;
        void loadToolbar();
      }
    });
    systemThemeQuery = window.matchMedia('(prefers-color-scheme: dark)');
    const handleSystemThemeChange = (event: MediaQueryListEvent) => {
      if (localStorage.getItem('theme') === null) {
        isDark = event.matches;
        document.documentElement.setAttribute('data-theme', isDark ? 'dark' : 'light');
      }
    };
    systemThemeQuery.addEventListener('change', handleSystemThemeChange);
    const handleSubmoduleOpen = (event: Event) => {
      const detail = (event as Event & { detail?: { path?: string } }).detail;
      if (detail?.path) void openSubmoduleFromFile(detail.path);
    };
    window.addEventListener('review-submodule-open', handleSubmoduleOpen);
    return () => {
      systemThemeQuery?.removeEventListener('change', handleSystemThemeChange);
      window.removeEventListener('review-submodule-open', handleSubmoduleOpen);
    };
  });

  onDestroy(() => {
    stopStateSubscription?.();
    toolbarController.dispose();
    toolbarTimelineController.dispose();
    workspaceController.dispose();
    submoduleController.dispose();
  });

  function toggleView() {
    if (!$appState.ready) return;
    $appState.viewMode = $appState.viewMode === 'split' ? 'unified' : 'split';
  }

  function toggleDrawer() {
    if (!$appState.ready) return;
    $appState.drawerOpen = !$appState.drawerOpen;
  }

  function toggleDarkMode() {
    isDark = !isDark;
    document.documentElement.setAttribute('data-theme', isDark ? 'dark' : 'light');
    localStorage.setItem('theme', isDark ? 'dark' : 'light');
  }

  async function focusContextDialog() {
    await tick();
    const preferred = contextDialog?.querySelector<HTMLElement>('#workspace-filter');
    (preferred ?? contextDialog?.querySelector<HTMLElement>('input, select, button:not([disabled])'))?.focus();
  }

  function closeContextPanels() {
    showWorkspace = false;
    submoduleDiff = null;
    contextTrigger?.focus();
  }

  function handleContextKeydown(event: KeyboardEvent) {
    if (!showWorkspace) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      closeContextPanels();
      return;
    }
    if (event.key !== 'Tab' || !contextDialog) return;
    const focusable = [...contextDialog.querySelectorAll<HTMLElement>('button, input, select, [tabindex]:not([tabindex="-1"])')]
      .filter(element => !element.hasAttribute('disabled'));
    if (focusable.length === 0) return;
    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  }

  async function canChangeContext(action: string): Promise<boolean> {
    const saveState = get(saveStateStore);
    if (saveState.pending || saveState.status === 'saving' || saveState.status === 'error') {
      await flushSave();
      const afterFlush = get(saveStateStore);
      if (afterFlush.pending || afterFlush.status === 'saving' || afterFlush.status === 'error') {
        addError({
          operation: action,
          message: 'Draft changes could not be saved. Retry the save before changing review context.',
          retry: () => flushSave(),
        });
        return false;
      }
    }
    const hasActiveWork = $appState.comments.length > 0 || !!$appState.summary?.trim() || !!$appState.verdict;
    return !hasActiveWork || window.confirm(
      `${action} will open a different review context. Your saved draft remains attached to the current context. Continue?`,
    );
  }

  async function changeBase(e: Event) {
    const select = e.target as HTMLSelectElement;
    const newBase = select.value;
    if (!newBase || newBase === baseBranch) return;

    if (!await canChangeContext('Switching the base branch')) {
      select.value = baseBranch;
      return;
    }

    try {
      await api.reloadBase(newBase, $appState.csrfToken);
      const info = await api.fetchInfo();
      $appState.info = info;
      applyInfo(info);
      await refreshFiles();
    } catch (e) {
      console.error('Failed to change base branch:', e);
      select.value = baseBranch;
      addError({ operation: `Change base branch to ${newBase}`, error: e });
    }
  }

  async function openRepositoryContext(selected: RepositoryInfo, key = selected.key): Promise<boolean> {
    if (selected.root === repoRoot) return true;
    if (!selected.initialized) return false;
    if (!await canChangeContext('Switching review context')) return false;
    try {

      $appState.ready = false;
      $appState.loading = true;
      $appState.selectedFile = null;
      $appState.currentDiff = null;
      const result = await api.switchRepository(selected.root, $appState.csrfToken, key);
      repoRoot = result.root;
      repoPath = pathBasename(repoRoot);
      currentBranch = result.branch === 'HEAD' ? 'detached HEAD' : result.branch;

      baseBranch = result.effectiveBase ?? (result.branch === 'HEAD' ? '' : result.branch);
      branches = await api.fetchBranches();
      invalidateWorkspaceCache();
      resetReviewContext(result.key);
      await refreshFiles();
      const discovery = await api.fetchRepositories({ refresh: true });
      repositories = discovery.contexts ?? [];
      discoveryReport = discovery.discovery;
      workspaceCache = {
        ...workspaceCache,
        contextKey: $appState.activeContextKey ?? result.key,
        repositories: { value: discovery, loadedAt: Date.now() },
      };
      showWorkspace = false;
      submoduleDiff = null;
      return true;
    } catch (e) {
      console.error('Failed to switch repository:', e);

      $appState.ready = true;
      $appState.loading = false;
      addError({ operation: `Switch review context to ${selected.root}`, error: e });
      return false;
    }
  }

  async function refreshFiles(): Promise<boolean> {
    const request = toolbarController.begin();
    const wasReady = $appState.ready;
    let refreshed = false;
    $appState.loading = true;
    $appState.ready = false;
    try {

      await api.reloadBase(baseBranch, $appState.csrfToken, { signal: request.signal });
      const context = await fetchInitialReviewContext({ signal: request.signal });
      if (!toolbarController.accepts(request.generation)) return false;

      resetReviewContext();
      applyReviewContext(context);
      applyInfo(context.info);
      if (context.staleDraft) {
        addError({
          operation: 'Restore saved draft',
          message: context.staleDraft === 'snapshot'
            ? 'The saved draft was not restored because the repository changed. The current files are loaded; start a new review for this state.'
            : 'The saved draft was not restored because the repository context changed. The current files are loaded; start a new review for this context.',
        });
      }
      toolbarController.succeed(request.generation);
      refreshed = true;
      $appState.ready = true;
      void loadTimelineAfterRefresh(context.session.draft);
      return true;
    } catch (e) {
      if (!toolbarController.fail(request.generation)) return false;
      addError({ operation: 'Refresh files', error: e, retry: () => { void refreshFiles(); } });
      return false;
    } finally {
      if (toolbarController.accepts(request.generation)) {
        $appState.loading = false;
        $appState.ready = refreshed || wasReady;
      }
    }
  }

  async function loadTimelineAfterRefresh(draft: api.ReviewSessionResponse['draft']) {
    const request = toolbarTimelineController.begin();
    $appState.timelineLoading = true;
    try {
      const timeline = await fetchReviewTimeline({ signal: request.signal });
      if (!toolbarTimelineController.accepts(request.generation)) return;
      if (timeline.snapshot?.id && $appState.comparisonSnapshotId && timeline.snapshot.id !== $appState.comparisonSnapshotId) {
        throw new Error('Review timeline belongs to a different review generation; refresh to continue');
      }
      applyReviewTimeline(timeline, draft);
      toolbarTimelineController.succeed(request.generation);
    } catch (e) {
      if (!toolbarTimelineController.fail(request.generation)) return;
      addError({ operation: 'Load review timeline', error: e, retry: () => { void loadTimelineAfterRefresh(draft); } });
    } finally {
      if (toolbarTimelineController.accepts(request.generation)) $appState.timelineLoading = false;
    }
  }

  async function loadWorkspaceData(tab: WorkspaceTab = workspaceTab, options: { force?: boolean } = {}) {
    syncWorkspaceCacheContext();
    applyWorkspaceCache(tab);
    const hasCachedData = workspaceHasCachedData(tab);
    const cacheIsFresh = isWorkspaceCacheFreshForTab(workspaceCache, tab);
    if (!options.force && cacheIsFresh) {
      workspaceLoading = false;
      workspaceRefreshing = false;
      if (showWorkspace && workspaceTab === tab) await focusContextDialog();
      return;
    }

    workspaceLoading = !hasCachedData;
    workspaceRefreshing = hasCachedData;
    const request = workspaceController.begin();
    try {
      const repositoryPromise = api.fetchRepositories({ signal: request.signal, refresh: true });
      const worktreePromise = tab === 'worktrees' ? api.fetchWorktrees({ signal: request.signal }) : null;
      const submodulePromise = tab === 'submodules' ? api.fetchSubmodules({ signal: request.signal }) : null;
      const [repositoryResult, worktreeResult, submoduleResult] = await Promise.all([
        repositoryPromise.then(value => ({ status: 'fulfilled' as const, value })).catch(reason => ({ status: 'rejected' as const, reason })),
        worktreePromise
          ? worktreePromise.then(value => ({ status: 'fulfilled' as const, value })).catch(reason => ({ status: 'rejected' as const, reason }))
          : Promise.resolve({ status: 'skipped' as const }),
        submodulePromise
          ? submodulePromise.then(value => ({ status: 'fulfilled' as const, value })).catch(reason => ({ status: 'rejected' as const, reason }))
          : Promise.resolve({ status: 'skipped' as const }),
      ]);
      if (!workspaceController.accepts(request.generation)) return;
      if (repositoryResult.status === 'fulfilled') {
        repositories = repositoryResult.value?.contexts ?? [];
        discoveryReport = repositoryResult.value?.discovery ?? null;
        workspaceCache = {
          ...workspaceCache,
          contextKey: activeWorkspaceCacheKey(),
          repositories: { value: repositoryResult.value, loadedAt: Date.now() },
        };
      }
      else addError({ operation: 'Load repositories', error: repositoryResult.reason, retry: () => loadWorkspaceData(tab) });
      if (worktreeResult.status === 'fulfilled') {
        worktrees = worktreeResult.value ?? [];
        workspaceCache = { ...workspaceCache, worktrees: { value: worktrees, loadedAt: Date.now() } };
      }
      else if (worktreeResult.status === 'rejected') addError({ operation: 'Load worktrees', error: worktreeResult.reason, retry: () => loadWorkspaceData('worktrees') });
      if (submoduleResult.status === 'fulfilled') {
        submodules = submoduleResult.value ?? [];
        workspaceCache = { ...workspaceCache, submodules: { value: submodules, loadedAt: Date.now() } };
      }
      else if (submoduleResult.status === 'rejected') addError({ operation: 'Load submodules', error: submoduleResult.reason, retry: () => loadWorkspaceData('submodules') });
      workspaceController.succeed(request.generation);
    } catch (e) {
      if (!workspaceController.fail(request.generation)) return;
      addError({ operation: 'Load workspace contexts', error: e, retry: () => loadWorkspaceData() });
    } finally {
      if (workspaceController.accepts(request.generation)) {
        workspaceLoading = false;
        workspaceRefreshing = false;

        if (showWorkspace && workspaceTab === tab) await focusContextDialog();
      }
    }
  }

  async function openWorkspace(event?: MouseEvent, tab: WorkspaceTab = 'repositories') {
    contextTrigger = event?.currentTarget as HTMLButtonElement | null ?? document.activeElement as HTMLButtonElement;
    workspaceTab = tab;
    workspaceFilter = '';
    showCreateForm = false;
    showWorkspace = true;
    await loadWorkspaceData(tab);
  }

  function setWorkspaceTab(tab: WorkspaceTab) {
    workspaceTab = tab;
    workspaceFilter = '';
    submoduleDiff = null;
    void loadWorkspaceData(tab);
  }

  async function openWorktreeReview(worktree: WorkspaceWorktreeRow) {
    if (worktree.context) {
      await openRepositoryContext(worktree.context);
      return;
    }
    const context = repositories.find(repository => repository.root === worktree.path);
    if (context) await openRepositoryContext(context);
  }

  async function viewSubmoduleDiff(path: string) {
    submoduleLoading = path;
    try {
      submoduleDiff = await api.fetchSubmoduleDiff(path, $appState.comparisonSnapshotId ?? '');
    } catch (e) {
      console.error('Failed to load submodule diff:', e);
      addError({ operation: `Load submodule diff for ${path}`, error: e, retry: () => viewSubmoduleDiff(path) });
    } finally {
      if (submoduleLoading === path) submoduleLoading = '';
    }
  }

  async function openSubmoduleReview(repoKey: string, filePath = '') {
    const repository = repositories.find(item => item.key === repoKey);
    if (!repository || !repository.initialized) return;
    if (!await openRepositoryContext(repository)) return;
    if (filePath && $appState.files.some(file => file.path === filePath)) {
      $appState.selectedFile = filePath;
      const selectedFile = $appState.files.find(file => file.path === filePath);
      markFileViewed(selectedFile?.fileKey ?? filePath);
      if ($appState.checkpointA && $appState.checkpointB) {
        const request = detailRequestController.begin();
        try {
          const diff = await api.fetchDiff(filePath, $appState.checkpointA, $appState.checkpointB, $appState.comparisonSnapshotId ?? '', undefined, { signal: request.signal });
          if (!detailRequestController.accepts(request.generation)) return;
          $appState.currentDiff = diff;
          detailRequestController.succeed(request.generation);
        } catch (e) {
          if (detailRequestController.accepts(request.generation)) {
            detailRequestController.fail(request.generation);
            addError({ operation: `Open submodule file ${filePath}`, error: e });
          }
        }
      }
    }
    submoduleDiff = null;
  }

  async function openSubmoduleFromFile(path: string) {
    const request = submoduleController.begin();
    const active = repositories.find(repository => repository.isActive || repository.root === repoRoot);
    let repository = repositories.find(item => item.type === 'submodule' && item.parentKey === active?.key && item.relativePath === path);
    repository ??= repositories.find(item => item.type === 'submodule' && (item.relativePath === path || item.repositoryPath === path));
    const discovering = !repository;
    if (discovering) $appState.loading = true;
    try {
      if (!repository) {
        const discovery = await api.fetchRepositories({ refresh: true, signal: request.signal });
        if (!submoduleController.accepts(request.generation)) return;
        repositories = discovery.contexts ?? [];
        discoveryReport = discovery.discovery;
        workspaceCache = { ...workspaceCache, repositories: { value: discovery, loadedAt: Date.now() } };
        const refreshedActive = repositories.find(item => item.isActive || item.root === repoRoot);
        repository = repositories.find(item => item.type === 'submodule' && item.parentKey === refreshedActive?.key && item.relativePath === path)
          ?? repositories.find(item => item.type === 'submodule' && (item.relativePath === path || item.repositoryPath === path));
      }
      if (!repository) throw new Error(`No initialized submodule context was found for ${path}`);
      if (!repository.initialized) throw new Error(`Submodule ${path} is not initialized`);
      if (!submoduleController.accepts(request.generation)) return;
      await openSubmoduleReview(repository.key);
      submoduleController.succeed(request.generation);
    } catch (e) {
      if (!submoduleController.fail(request.generation)) return;
      addError({ operation: `Open submodule review for ${path}`, error: e, retry: () => { void openSubmoduleFromFile(path); } });
    } finally {
      if (discovering && submoduleController.accepts(request.generation)) $appState.loading = false;
    }
  }

  async function handleCreateWorktree() {
    if (!newWorktreeBranch) return;
    try {
      worktreeLoading = true;
      worktreeError = '';
      worktrees = await api.createWorktree(newWorktreeBranch, newWorktreePath, $appState.csrfToken);
      workspaceCache = { ...workspaceCache, repositories: null, worktrees: { value: worktrees, loadedAt: Date.now() } };
      showCreateForm = false;
      newWorktreeBranch = '';
      newWorktreePath = '';
    } catch (e: any) {
      worktreeError = e.message || 'Failed to create worktree';
      addError({ operation: `Create worktree for ${newWorktreeBranch}`, error: e });
    } finally {
      worktreeLoading = false;
    }
  }

  async function handleRemoveWorktree(path: string, dirty: boolean) {
    const warning = dirty ? ' It has uncommitted changes, and Git will refuse removal until you resolve them.' : '';
    if (!confirm(`Remove worktree at ${path}?${warning}`)) return;
    try {
      worktreeLoading = true;
      worktreeError = '';
      worktrees = await api.removeWorktree(path, $appState.csrfToken);
      workspaceCache = { ...workspaceCache, repositories: null, worktrees: { value: worktrees, loadedAt: Date.now() } };
    } catch (e: any) {
      worktreeError = e.message || 'Failed to remove worktree';
      addError({ operation: `Remove worktree at ${path}`, error: e });
    } finally {
      worktreeLoading = false;
    }
  }
</script>

<svelte:window onkeydown={handleContextKeydown} />

<div class="toolbar-extra" role="toolbar" aria-label="Review controls">

  <div class="repo-info" title={repoRoot}>
    <Folder size={14} aria-hidden="true" />
    <span class="repo-name">{repoPath}</span>
    {#if isWorktree}
      <span class="badge worktree-badge">worktree</span>
    {/if}
  </div>

  <div class="workspace-actions" aria-label="Workspace administration">
    <button class="workspace-action" onclick={openWorkspace} aria-label="Open workspace" aria-expanded={showWorkspace}
      title="Choose repositories, worktrees, and submodules">
      <GitMerge size={13} aria-hidden="true" />
      <span>Workspace</span>
      {#if repositories.length > 1}<span class="workspace-count" aria-hidden="true">{repositories.length}</span>{/if}
    </button>
  </div>

  <div class="separator" aria-hidden="true"></div>

  <button class="files-toggle" type="button" onclick={() => { $appState.sidebarOpen = !$appState.sidebarOpen; }}
    aria-label={$appState.sidebarOpen ? 'Close file navigator' : 'Open file navigator'}
    aria-expanded={$appState.sidebarOpen}>
    <Folder size={14} aria-hidden="true" /> Files
  </button>

  <div class="branch-comparison">
    <GitBranch size={14} aria-hidden="true" />
    <span class="branch current" aria-label="Current branch: {currentBranch}">{currentBranch}</span>
    <GitCompare size={14} aria-hidden="true" />
    <label for="base-branch-select" class="sr-only">Base branch</label>
    <select id="base-branch-select" value={baseBranch} onchange={changeBase} aria-label="Select base branch to compare against" disabled={!$appState.ready}>
      {#each branches as branch (branch)}
        <option value={branch}>{branch}</option>
      {/each}
    </select>
    <button class="refresh-btn" onclick={refreshFiles} aria-label="Refresh files" title="Refresh files" disabled={!$appState.ready}>
      <RefreshCw size={14} />
    </button>
  </div>

  <div class="separator" aria-hidden="true"></div>

  <button class="view-toggle" onclick={toggleView} disabled={!$appState.ready}
    aria-label={$appState.viewMode === 'split' ? 'Switch to unified view' : 'Switch to split view'}
    title="Toggle view (Ctrl+Shift+S/U)">
    {#if $appState.viewMode === 'split'}
      <Columns size={14} /> Split
    {:else}
      <Rows size={14} /> Unified
    {/if}
  </button>
  <button class="drawer-toggle" onclick={toggleDrawer} disabled={!$appState.ready}
    aria-label="Open review drawer ({$appState.comments.length} comments)"
    aria-expanded={$appState.drawerOpen}
    title="Open review drawer">
    <MessageSquare size={14} /> Review ({$appState.comments.length})
  </button>

  <SaveStatus />

  <button class="help-toggle" onclick={() => { showShortcuts = true; }}
    aria-label="Keyboard shortcuts (?)"
    title="Keyboard shortcuts (?)">
    <HelpCircle size={14} />
  </button>

  <button class="theme-toggle" onclick={toggleDarkMode}
    aria-label={isDark ? 'Switch to light mode' : 'Switch to dark mode'}
    title="Toggle dark mode">
    {#if isDark}
      <Sun size={14} />
    {:else}
      <Moon size={14} />
    {/if}
  </button>
</div>

<ShortcutsHelp open={showShortcuts} onclose={() => { showShortcuts = false; }} />

{#if showWorkspace}
  <div class="context-layer">
    <button class="context-backdrop" type="button" aria-label="Close workspace" onclick={closeContextPanels}></button>
    <div class="context-dialog workspace-dialog" bind:this={contextDialog} role="dialog" tabindex="-1" aria-modal="true" aria-labelledby="workspace-title"
      aria-busy={workspaceLoading || workspaceRefreshing}
      onclick={(event) => event.stopPropagation()} onkeydown={handleContextKeydown}>
      <div class="panel-header workspace-header">
        <div>
          <span class="workspace-eyebrow">Review contexts</span>
          <h3 id="workspace-title">Workspace</h3>
        </div>
        <div class="workspace-header-actions">
          <span class="workspace-cache-status" role="status" aria-live="polite">
            {workspaceRefreshing ? 'Refreshing…' : workspaceUpdatedLabel(workspaceTab)}
          </span>
          <button class="panel-action-btn" type="button" onclick={() => void loadWorkspaceData(workspaceTab, { force: true })}
            disabled={workspaceLoading || workspaceRefreshing} aria-label="Refresh workspace contexts">Refresh</button>
          <button class="panel-action-btn" type="button" onclick={closeContextPanels}>Close</button>
        </div>
      </div>
      <p class="context-help">Choose where this review should happen. Inspect and manage repositories, worktrees, and submodules without mixing navigation with comparison settings.</p>

      <div class="active-context" aria-label="Active review context">
        <span class="active-context-label">Active context</span>
        <strong>{repoPath}</strong>
        <span>{currentBranch}{isWorktree ? ' · worktree' : ''}</span>
      </div>

      <div class="workspace-tabs" role="tablist" aria-label="Workspace sections">
        <button class="workspace-tab" role="tab" aria-selected={workspaceTab === 'repositories'} aria-controls="workspace-repositories" onclick={() => setWorkspaceTab('repositories')} disabled={workspaceLoading}>
          <Folder size={13} aria-hidden="true" /> Repositories <span>{repositories.filter(repository => repository.type === 'repository').length}</span>
        </button>
        <button class="workspace-tab" role="tab" aria-selected={workspaceTab === 'worktrees'} aria-controls="workspace-worktrees" onclick={() => setWorkspaceTab('worktrees')} disabled={workspaceLoading}>
          <GitMerge size={13} aria-hidden="true" /> Worktrees <span>{workspaceWorktrees.length}</span>
        </button>
        <button class="workspace-tab" role="tab" aria-selected={workspaceTab === 'submodules'} aria-controls="workspace-submodules" onclick={() => setWorkspaceTab('submodules')} disabled={workspaceLoading}>
          <Package size={13} aria-hidden="true" /> Submodules <span>{workspaceSubmodules.length}</span>
        </button>
      </div>

      {#if workspaceLoading && !workspaceHasCachedData(workspaceTab)}
        <div class="workspace-loading" role="status" aria-live="polite" data-testid="workspace-loading">
          <span class="workspace-loading-spinner" aria-hidden="true"></span>
          <span class="workspace-loading-copy">
            <strong>Discovering {workspaceTab === 'repositories' ? 'repositories' : workspaceTab === 'worktrees' ? 'repositories and worktrees' : 'repositories and submodules'}…</strong>
            <span>Large workspaces can take a moment.</span>
          </span>
        </div>
      {:else}
        {#if discoveryReport?.truncated}
          <div class="workspace-discovery-warning" role="status">
            <span>{discoveryReport.truncationReason === 'context_limit'
              ? `Discovery stopped after ${discoveryReport.discoveredContexts} contexts.`
              : `Nested submodule discovery stopped at depth ${discoveryReport.submoduleDepth}.`}</span>
            <button type="button" class="panel-action-btn" onclick={() => void loadWorkspaceData(workspaceTab, { force: true })}>Refresh</button>
          </div>
        {/if}

        <label class="worktree-search-label" for="workspace-filter">Filter {workspaceTab}</label>
        <input id="workspace-filter" class="worktree-search" type="search" bind:value={workspaceFilter}
          placeholder="Search path, branch, or revision" autocomplete="off" />

        {#if workspaceTab === 'repositories'}
          <div id="workspace-repositories" class="workspace-list" role="tabpanel" aria-label="Repositories">
          {#each filteredRepositories as repository (repository.key)}
            <div class="context-row" class:active={repository.isActive}>
              <div class="context-row-main">
                <strong>{repositoryLabel(repository)}</strong>
                <span>{repository.root}</span>
                <small>{repository.branch || repository.headSha?.slice(0, 8) || 'unavailable'} · repository</small>
              </div>
              {#if repository.isActive}
                <span class="badge active-badge">current</span>
              {:else if repository.initialized}
                <button class="context-open-btn" type="button" onclick={() => openRepositoryContext(repository)}>Open review</button>
              {:else}
                <span class="info-detail" title={repository.unavailableReason ?? 'Repository is unavailable'}>Unavailable</span>
              {/if}
            </div>
          {/each}
          {#if filteredRepositories.length === 0}
            <div class="info-empty">{repositories.some(repository => repository.type === 'repository') ? 'No repositories match this filter' : 'No repositories found'}</div>
          {/if}
          </div>
        {:else if workspaceTab === 'worktrees'}
          <div id="workspace-worktrees" class="workspace-list" role="tabpanel" aria-label="Worktrees">
          <div class="workspace-list-header">
            <span>Review contexts grouped by linked worktree</span>
            <button class="panel-action-btn" type="button" onclick={() => { showCreateForm = !showCreateForm; }} aria-label="Create new worktree">+ New</button>
          </div>
          {#if worktreeError}
            <div class="error-msg" role="alert">
              <span>{worktreeError}</span>
              <button type="button" class="dismiss-error-btn" onclick={() => { worktreeError = ''; }} aria-label="Dismiss error">×</button>
            </div>
          {/if}
          {#if showCreateForm}
            <div class="create-form">
              <label for="wt-branch">Branch</label>
              <select id="wt-branch" bind:value={newWorktreeBranch}>
                <option value="">Select branch...</option>
                {#each branches as branch (branch)}<option value={branch}>{branch}</option>{/each}
              </select>
              <label for="wt-path">Path (optional)</label>
              <input id="wt-path" type="text" bind:value={newWorktreePath} placeholder="Auto" />
              <div class="form-actions">
                <button class="btn-cancel" type="button" onclick={() => { showCreateForm = false; }}>Cancel</button>
                <button class="btn-create" type="button" onclick={handleCreateWorktree} disabled={!newWorktreeBranch || worktreeLoading}>{worktreeLoading ? 'Creating…' : 'Create'}</button>
              </div>
            </div>
          {/if}
          {#each filteredWorkspaceWorktrees as wt (wt.path)}
            <div class="context-row worktree-item" class:active={repoRoot === wt.path}>
              <div class="context-row-main" title={wt.path}>
                <strong>{pathBasename(wt.path)}</strong>
                <span>{wt.path}</span>
                <small>{wt.branch || 'detached'}{wt.context?.parentKey ? ` · ${repositoryParentLabel(wt.context)}` : ''}</small>
                <div class="context-badges">
                  {#if wt.isBare}<span class="badge">bare</span>{/if}
                  {#if wt.isDetached}<span class="badge">detached</span>{/if}
                  {#if wt.locked}<span class="badge">locked</span>{/if}
                  {#if wt.prunable}<span class="badge">missing</span>{/if}
                  {#if wt.dirty}<span class="badge dirty-badge">dirty ({wt.stagedCount + wt.unstagedCount + wt.untrackedCount})</span>{/if}
                </div>
              </div>
              <div class="context-actions">
                {#if repoRoot === wt.path}
                  <span class="badge active-badge">current</span>
                {:else if wt.context?.initialized && !wt.isBare && !wt.prunable}
                  <button class="context-open-btn" type="button" onclick={() => openWorktreeReview(wt)}>Open review</button>
                {:else}
                  <span class="info-detail" title="This worktree cannot be opened from the review server">Unavailable</span>
                {/if}
                {#if repoRoot !== wt.path && !wt.isBare && !wt.prunable && !wt.locked}
                  <button class="remove-btn" type="button" onclick={() => handleRemoveWorktree(wt.path, wt.dirty)} disabled={worktreeLoading} aria-label="Remove worktree at {wt.path}" title="Remove worktree">×</button>
                {/if}
              </div>
            </div>
          {/each}
          {#if filteredWorkspaceWorktrees.length === 0}
            <div class="info-empty">{workspaceWorktrees.length === 0 ? 'No worktrees found' : 'No worktrees match this filter'}</div>
          {/if}
          </div>
        {:else}
          <div id="workspace-submodules" class="workspace-list" role="tabpanel" aria-label="Submodules">
          {#each filteredWorkspaceSubmodules as repository (repository.key)}
            {@const detail = submoduleDetail(repository)}
            <div class="context-row" class:active={repository.isActive}>
              <div class="context-row-main">
                <strong>{repositoryLabel(repository)}</strong>
                <span>{repository.root}</span>
                <small>{repository.branch || repository.headSha?.slice(0, 8) || 'unavailable'} · {repositoryParentLabel(repository)}</small>
                <div class="context-badges">
                  <span class="info-status" class:initialized={repository.initialized}>{repository.initialized ? 'initialized' : 'not initialized'}</span>
                  {#if detail?.isDirty || repository.dirty}<span class="badge dirty-badge">dirty</span>{/if}
                </div>
              </div>
              <div class="context-actions">
                {#if repository.initialized}
                  {@const submodulePath = detail?.path ?? repository.relativePath}
                  <button class="submodule-diff-btn" type="button" onclick={() => viewSubmoduleDiff(submodulePath)} disabled={submoduleLoading === submodulePath || !$appState.ready || !$appState.comparisonSnapshotId} title={!$appState.ready ? 'Review context is still loading' : 'View submodule changes'}>{submoduleLoading === submodulePath ? 'Loading…' : 'View diff'}</button>
                  {#if repository.isActive}<span class="badge active-badge">current</span>{:else}<button class="context-open-btn" type="button" onclick={() => openSubmoduleReview(repository.key)}>Open review</button>{/if}
                {:else}
                  <span class="info-detail" title={repository.unavailableReason ?? 'Initialize this submodule before opening it'}>Unavailable</span>
                {/if}
              </div>
            </div>
          {/each}
          {#if filteredWorkspaceSubmodules.length === 0}
            <div class="info-empty">{workspaceSubmodules.length === 0 ? 'No submodules found' : 'No submodules match this filter'}</div>
          {/if}
          {#if submoduleDiff}
            <div class="submodule-diff">
              <div class="submodule-diff-header">
                <strong>{submoduleDiff.path}</strong>
                <button class="panel-action-btn" type="button" onclick={() => { submoduleDiff = null; }}>Close</button>
              </div>
              {#if !submoduleDiff.unavailableReason}
                <div class="info-detail">Parent records at base {(submoduleDiff.baseRecordedSha ?? submoduleDiff.recordedSha).slice(0, 12)}; current parent gitlink is {submoduleDiff.recordedSha.slice(0, 12)}; child HEAD is {submoduleDiff.headSha?.slice(0, 12) ?? 'unavailable'}{submoduleDiff.dirty ? ' with local changes' : ''}.</div>
				{#if submoduleDiff.listingTruncated}
				  <div class="info-detail" role="status">This submodule has more changes than the configured Git output limit; the list is partial.</div>
				{/if}
				{#if submoduleDiff.diffsDeferred}
				  <div class="info-detail" role="status">Large submodule: file diffs are loaded when you open each file.</div>
				{/if}
              {/if}
              {#if submoduleDiff.unavailableReason}
                <div class="info-empty">{submoduleDiff.unavailableReason}</div>
              {:else if submoduleDiff.files.length === 0}
                <div class="info-empty">No changes inside this submodule.</div>
              {:else}
                <div class="submodule-file-list">
                  {#each submoduleDiff.files as file (file.path)}
                    <button class="submodule-file" type="button" onclick={() => openSubmoduleReview(submoduleDiff?.repoKey ?? '', file.path)}><span>{file.path}</span><span>{file.isBinary ? 'Binary' : 'Open review'}</span></button>
                  {/each}
                </div>
              {/if}
            </div>
          {/if}
          </div>
        {/if}
      {/if}
    </div>
  </div>
{/if}

<style>
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }

  .toolbar-extra {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: nowrap;
    overflow: hidden;
  }

  .files-toggle { display: none; }

  .separator {
    width: 1px;
    height: 20px;
    background: rgba(255,255,255,0.2);
    flex-shrink: 0;
  }

  .repo-info {
    display: flex;
    align-items: center;
    gap: 6px;
    color: rgba(255,255,255,0.7);
    font-size: 12px;
    cursor: default;
    white-space: nowrap;
  }

  .repo-name {
    font-weight: 500;
    color: rgba(255,255,255,0.9);
  }

  .badge {
    font-size: 10px;
    padding: 1px 6px;
    border-radius: 3px;
    display: flex;
    align-items: center;
    gap: 3px;
  }

  .worktree-badge {
    background: rgba(255,255,255,0.15);
    color: rgba(255,255,255,0.6);
  }

  .workspace-actions {
    display: flex;
    align-items: center;
    flex-shrink: 0;
  }

  .workspace-action {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 4px 8px;
    border: 1px solid rgba(255,255,255,0.28);
    border-radius: var(--color-radius);
    background: rgba(255,255,255,0.08);
    color: rgba(255,255,255,0.88);
    font: inherit;
    font-size: 11px;
    cursor: pointer;
    white-space: nowrap;
  }

  .workspace-action:hover {
    background: rgba(255,255,255,0.18);
  }

  .workspace-count {
    min-width: 1.25em;
    padding: 1px 4px;
    border-radius: 999px;
    background: rgba(255,255,255,0.16);
    color: rgba(255,255,255,0.75);
    text-align: center;
    font-size: 10px;
  }

  .branch-comparison {
    display: flex;
    align-items: center;
    gap: 6px;
    color: rgba(255,255,255,0.8);
    font-size: 12px;
    white-space: nowrap;
  }

  .branch {
    font-weight: 600;
  }

  .branch.current {
    color: white;
  }

  .branch-comparison select {
    background: rgba(255,255,255,0.15);
    border: 1px solid rgba(255,255,255,0.3);
    border-radius: var(--color-radius);
    color: white;
    font-size: 12px;
    font-weight: 500;
    padding: 3px 8px;
    cursor: pointer;
    outline: none;
  }

  .branch-comparison select:focus-visible {
    border-color: rgba(255,255,255,0.8);
    box-shadow: 0 0 0 2px rgba(255,255,255,0.3);
  }

  .branch-comparison select option {
    background: var(--color-surface);
    color: var(--color-text);
  }

  .refresh-btn {
    display: flex;
    align-items: center;
    justify-content: center;
    background: none;
    border: 1px solid transparent;
    color: rgba(255,255,255,0.5);
    cursor: pointer;
    padding: 3px;
    border-radius: 3px;
    transition: color 0.15s;
  }

  .refresh-btn:hover,
  .refresh-btn:focus-visible {
    color: white;
    border-color: rgba(255,255,255,0.3);
  }

  .view-toggle, .drawer-toggle {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px;
    border: 1px solid rgba(255,255,255,0.3);
    border-radius: var(--color-radius);
    background: rgba(255,255,255,0.1);
    color: white;
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    transition: background 0.15s;
    white-space: nowrap;
  }

  .view-toggle:hover,
  .view-toggle:focus-visible,
  .drawer-toggle:hover,
  .drawer-toggle:focus-visible,
  .help-toggle:hover,
  .help-toggle:focus-visible,
  .theme-toggle:hover,
  .theme-toggle:focus-visible {
    background: rgba(255,255,255,0.2);
  }

  .help-toggle,
  .theme-toggle {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 32px;
    height: 32px;
    border: 1px solid rgba(255,255,255,0.3);
    border-radius: 50%;
    background: rgba(255,255,255,0.1);
    color: white;
    cursor: pointer;
    transition: background 0.15s;
  }

  .context-layer {
    position: fixed;
    inset: 0;
    z-index: 80;
    display: flex;
    align-items: flex-start;
    justify-content: center;
    padding: 72px 20px 20px;
  }

  .context-backdrop {
    position: absolute;
    inset: 0;
    border: 0;
    background: rgba(15, 23, 42, 0.48);
    cursor: default;
  }

  .context-dialog {
    position: relative;
    z-index: 1;
    width: min(720px, 100%);
    max-height: min(760px, calc(100vh - 92px));
    overflow: auto;
    overscroll-behavior: contain;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius-lg);
    padding: 16px;
    box-shadow: var(--shadow-lg);
  }

  .workspace-dialog {
    width: min(820px, 100%);
    height: min(760px, calc(100dvh - 92px));
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .workspace-header {
    align-items: flex-start;
  }

  .workspace-header-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }

  .workspace-cache-status {
    color: var(--color-text-muted);
    font-size: 10px;
    white-space: nowrap;
  }

  .workspace-header-actions .panel-action-btn:disabled {
    cursor: wait;
    opacity: 0.65;
  }

  .workspace-eyebrow {
    display: block;
    margin-bottom: 2px;
    color: var(--color-primary);
    font-size: 10px;
    font-weight: 700;
    letter-spacing: 0.08em;
    text-transform: uppercase;
  }

  .active-context {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: baseline;
    gap: 8px;
    margin: 12px 0;
    padding: 9px 10px;
    border: 1px solid var(--color-primary-light);
    border-radius: var(--color-radius);
    background: var(--color-primary-50);
    color: var(--color-text-muted);
    font-size: 11px;
  }

  .active-context strong {
    overflow: hidden;
    color: var(--color-text);
    font-size: 12px;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .active-context-label {
    color: var(--color-primary);
    font-weight: 700;
  }

  .workspace-tabs {
    display: flex;
    gap: 4px;
    margin: 4px 0 12px;
    border-bottom: 1px solid var(--color-border);
  }

  .workspace-tab {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 8px 10px;
    margin-bottom: -1px;
    border: 1px solid transparent;
    border-bottom-color: transparent;
    border-radius: var(--color-radius) var(--color-radius) 0 0;
    background: transparent;
    color: var(--color-text-muted);
    font: inherit;
    font-size: 11px;
    font-weight: 600;
    cursor: pointer;
  }

  .workspace-tab span {
    min-width: 1.5em;
    padding: 1px 4px;
    border-radius: 999px;
    background: var(--color-bg);
    font-size: 10px;
    text-align: center;
  }

  .workspace-tab:hover,
  .workspace-tab[aria-selected="true"] {
    border-color: var(--color-border);
    border-bottom-color: var(--color-surface);
    background: var(--color-surface);
    color: var(--color-text);
  }

  .workspace-tab[aria-selected="true"] {
    color: var(--color-primary);
  }

  .workspace-loading {
    display: flex;
    flex: 1 1 auto;
    min-height: 220px;
    align-items: center;
    justify-content: center;
    gap: 12px;
    margin: 0;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    background: var(--color-bg);
    color: var(--color-text-muted);
    font-size: 11px;
  }

  .workspace-loading-spinner {
    width: 22px;
    height: 22px;
    flex: 0 0 auto;
    border: 2px solid var(--color-primary-100);
    border-top-color: var(--color-primary);
    border-radius: 50%;
    animation: workspace-loading-spin 0.8s linear infinite;
  }

  .workspace-loading-copy {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .workspace-loading-copy strong {
    color: var(--color-text);
    font-size: 12px;
    font-weight: 600;
  }

  .workspace-loading-copy span {
    color: var(--color-text-muted);
  }

  @keyframes workspace-loading-spin {
    to { transform: rotate(360deg); }
  }

  .workspace-discovery-warning {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    margin: 6px 0;
    padding: 7px 9px;
    border: 1px solid color-mix(in srgb, var(--color-warning, #a16207) 35%, transparent);
    border-radius: 5px;
    background: color-mix(in srgb, var(--color-warning, #a16207) 12%, transparent);
    color: var(--color-text);
    font-size: 11px;
  }

  .workspace-list-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 8px;
    color: var(--color-text-muted);
    font-size: 11px;
  }

  .workspace-list {
    display: flex;
    flex: 1 1 auto;
    flex-direction: column;
    gap: 4px;
    min-height: 0;
    overflow: auto;
  }

  .context-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    min-width: 0;
    padding: 9px 10px;
    border: 1px solid transparent;
    border-radius: var(--color-radius);
    background: var(--color-bg);
  }

  .context-row.active {
    border-color: var(--color-primary-light);
    background: var(--color-primary-50);
  }

  .context-row-main {
    display: flex;
    flex: 1;
    min-width: 0;
    flex-direction: column;
    gap: 2px;
  }

  .context-row-main strong,
  .context-row-main span,
  .context-row-main small {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .context-row-main strong {
    color: var(--color-text);
    font-size: 12px;
  }

  .context-row-main span,
  .context-row-main small {
    color: var(--color-text-muted);
    font-family: var(--font-mono);
    font-size: 10px;
  }

  .context-actions,
  .context-badges {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 5px;
  }

  .context-open-btn {
    flex-shrink: 0;
    padding: 5px 8px;
    border: 1px solid var(--color-primary-light);
    border-radius: var(--color-radius);
    background: var(--color-surface);
    color: var(--color-primary);
    font: inherit;
    font-size: 11px;
    font-weight: 600;
    cursor: pointer;
  }

  .context-open-btn:hover,
  .context-open-btn:focus-visible {
    background: var(--color-primary-50);
  }

  .worktree-search-label { display: block; color: var(--color-text-muted); font-size: 11px; font-weight: 600; margin: 4px 0; }
  .worktree-search { width: 100%; padding: 8px 10px; margin-bottom: 10px; color: var(--color-text); background: var(--color-bg); border: 1px solid var(--color-border); border-radius: var(--color-radius); font: inherit; }

  .context-dialog h3 {
    font-size: 13px;
    font-weight: 600;
    margin-bottom: 8px;
    color: var(--color-text);
  }

  .context-help {
    margin: -2px 0 10px;
    color: var(--color-text-muted);
    font-size: 11px;
    line-height: 1.4;
  }

  .active-badge {
    background: var(--color-approved) !important;
    color: white !important;
  }

  .dirty-badge {
    background: var(--color-updated-bg);
    color: var(--color-updated);
    border: 1px solid var(--color-updated);
    font-size: 10px;
    padding: 1px 5px;
    border-radius: 3px;
    font-weight: 600;
  }

  .info-detail {
    color: var(--color-text-muted);
    font-family: var(--font-mono);
    font-size: 11px;
  }

  .submodule-diff-btn {
    margin-left: auto;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    background: var(--color-surface);
    color: var(--color-text-muted);
    cursor: pointer;
    font-size: 10px;
    padding: 3px 6px;
  }

  .submodule-diff-btn:disabled { cursor: wait; opacity: 0.7; }

  .submodule-diff { margin-top: 8px; border-top: 1px solid var(--color-border); padding-top: 8px; }
  .submodule-diff-header { display: flex; justify-content: space-between; align-items: center; font-size: 11px; }
  .submodule-file-list { display: flex; flex-direction: column; gap: 4px; margin-top: 8px; }
  .submodule-file { display: flex; justify-content: space-between; gap: 8px; width: 100%; padding: 5px 7px; border: 1px solid var(--color-border); border-radius: 3px; background: var(--color-bg); color: var(--color-text); font: 11px var(--font-mono); text-align: left; cursor: pointer; }
  .submodule-file:hover { background: var(--color-surface-hover); }

  .info-status {
    color: var(--color-text-muted);
  }

  .info-status.initialized {
    color: var(--color-approved);
  }

  .info-empty {
    color: var(--color-text-muted);
    font-size: 12px;
    font-style: italic;
  }

  .panel-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 8px;
  }

  .panel-header h3 {
    margin: 0;
  }

  .panel-action-btn {
    padding: 2px 8px;
    border: 1px solid var(--color-primary-light);
    border-radius: 3px;
    background: transparent;
    color: var(--color-primary);
    font-size: 11px;
    font-weight: 600;
    cursor: pointer;
  }

  .panel-action-btn:hover {
    background: var(--color-primary-50);
  }

  .create-form {
    padding: 8px;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    margin-bottom: 8px;
    background: var(--color-bg);
  }

  .create-form label {
    display: block;
    font-size: 11px;
    font-weight: 600;
    color: var(--color-text-muted);
    margin-bottom: 4px;
    margin-top: 6px;
  }

  .create-form label:first-child {
    margin-top: 0;
  }

  .create-form select,
  .create-form input {
    width: 100%;
    padding: 4px 8px;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    font-size: 12px;
    background: var(--color-surface);
    color: var(--color-text);
  }

  .form-actions {
    display: flex;
    gap: 6px;
    margin-top: 8px;
    justify-content: flex-end;
  }

  .btn-cancel {
    padding: 3px 10px;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    background: var(--color-surface);
    color: var(--color-text-muted);
    font-size: 11px;
    cursor: pointer;
  }

  .btn-create {
    padding: 3px 10px;
    border: 1px solid var(--color-primary);
    border-radius: 3px;
    background: var(--color-primary);
    color: white;
    font-size: 11px;
    font-weight: 600;
    cursor: pointer;
  }

  .btn-create:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .worktree-item {
    display: flex;
    align-items: center;
    gap: 4px;
  }

  .remove-btn {
    width: 20px;
    height: 20px;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    background: none;
    color: var(--color-text-muted);
    font-size: 14px;
    cursor: pointer;
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .remove-btn:hover:not(:disabled) {
    color: var(--color-needs-change);
    border-color: var(--color-needs-change);
    background: var(--color-removed-bg);
  }

  .error-msg {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 8px;
    background: var(--color-removed-bg);
    border: 1px solid var(--color-needs-change);
    border-radius: 3px;
    color: var(--color-needs-change);
    font-size: 11px;
    margin-bottom: 8px;
  }

  .dismiss-error-btn {
    background: none;
    border: none;
    color: inherit;
    font-size: 14px;
    line-height: 1;
    cursor: pointer;
    padding: 0 2px;
    opacity: 0.8;
  }

  .dismiss-error-btn:hover {
    opacity: 1;
  }

  @media (max-width: 900px) {
    .toolbar-extra {
      flex-wrap: wrap;
      justify-content: center;
      overflow: visible;
      gap: 6px;
    }

    .separator,
    .repo-info > .repo-name,
    .branch.current {
      display: none;
    }

    .files-toggle {
      display: flex;
      align-items: center;
      gap: 5px;
      padding: 4px 8px;
      border: 1px solid rgba(255,255,255,0.3);
      border-radius: var(--color-radius);
      background: rgba(255,255,255,0.1);
      color: white;
      font-size: 12px;
      white-space: nowrap;
    }

    .toolbar-extra { max-width: 100%; }
    .repo-info, .branch-comparison { min-width: 0; }
    .branch-comparison select { max-width: 145px; }
  }

  @media (max-width: 600px) {
    .toolbar-extra { justify-content: flex-end; gap: 5px; }
    .repo-info { max-width: 100%; }
    .branch-comparison { flex: 1 1 100%; justify-content: flex-end; }
    .branch-comparison select { flex: 1; min-width: 0; max-width: none; }
    .view-toggle, .drawer-toggle { padding-inline: 7px; }
        .context-layer { padding: 56px 8px 8px; min-height: 100dvh; }
        .context-dialog { max-height: calc(100vh - 64px); padding: 12px; }
        .workspace-dialog { height: calc(100dvh - 64px); }
    .active-context { grid-template-columns: 1fr auto; }
    .active-context-label { grid-column: 1 / -1; }
    .workspace-tabs { overflow-x: auto; }
    .workspace-tab { flex: 1 0 auto; justify-content: center; }
    .context-row { align-items: flex-start; flex-direction: column; }
        .context-actions { width: 100%; justify-content: flex-start; }
      }

  @media (prefers-reduced-motion: reduce) {
    .workspace-loading-spinner { animation-duration: 1.6s; }
  }
</style>
