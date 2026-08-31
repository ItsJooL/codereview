<script lang="ts">
import { onDestroy, tick } from 'svelte';
import { SvelteSet } from 'svelte/reactivity';
import { appState, markFileViewed, unmarkFileViewed } from '$lib/state';
import { diffRequestController } from '$lib/contextController';
import * as api from '$lib/api';
import { scheduleDraftSave } from '$lib/draft';
import { addError } from '$lib/errors';
import { Check, ChevronRight, Folder, PanelLeftClose, PanelLeftOpen } from 'lucide-svelte';
import type { FileEntry } from '$lib/types';
import {
  buildFileTree,
  filterFileEntries,
  flattenFileTree,
  getFolderPaths,
  type FileTreeFilter,
} from '$lib/fileTree';

  let sidebarWidth = 224;
  let fileFilter = '';
  let activeFilter: FileTreeFilter = 'all';
  let expandedFolders = new SvelteSet<string>();
  let sidebarCollapsed = false;
  let compactSidebar = false;
  let treeInitialized = false;
  let lastTreeSignature = '';
  let lastContextKey: string | null = null;
  let isResizing = false;
  let startX = 0;
  let startWidth = 0;
  let sidebarElement: HTMLElement;
  let sidebarWasOpen = false;
  let focusBeforeSidebar: HTMLElement | null = null;
  let directoryLoading = '';

  const filterOptions: { id: FileTreeFilter; label: string }[] = [
    { id: 'all', label: 'All' },
    { id: 'files', label: 'Files' },
    { id: 'unreviewed', label: 'Unreviewed' },
    { id: 'updated', label: 'Updated' },
    { id: 'submodules', label: 'Submodules' },
  ];

  function startResize(e: MouseEvent) {
    isResizing = true;
    startX = e.clientX;
    startWidth = sidebarWidth;
    document.addEventListener('mousemove', onResize);
    document.addEventListener('mouseup', stopResize);
    document.body.style.cursor = 'col-resize';
    document.body.style.userSelect = 'none';
  }

  function onResize(e: MouseEvent) {
    if (!isResizing) return;
    const delta = e.clientX - startX;
    sidebarWidth = Math.max(196, Math.min(360, startWidth + delta));
  }

  function stopResize() {
    isResizing = false;
    document.removeEventListener('mousemove', onResize);
    document.removeEventListener('mouseup', stopResize);
    document.body.style.cursor = '';
    document.body.style.userSelect = '';
  }

  onDestroy(stopResize);

  $: compactSidebar = sidebarWidth < 216;

  function toggleSidebar() {
    sidebarCollapsed = !sidebarCollapsed;
  }

  async function focusSidebar() {
    await tick();
    const preferred = sidebarElement?.querySelector<HTMLElement>('#file-filter');
    (preferred ?? sidebarElement?.querySelector<HTMLElement>('input, button'))?.focus();
  }

  function sidebarFocusableElements(): HTMLElement[] {
    if (!sidebarElement) return [];
    return [...sidebarElement.querySelectorAll<HTMLElement>('button, input, [href], [tabindex]:not([tabindex="-1"])')]
      .filter(element => !element.hasAttribute('disabled') && element.offsetParent !== null);
  }

  function handleSidebarKeydown(event: KeyboardEvent) {
    if (!$appState.sidebarOpen || !window.matchMedia('(max-width: 1100px)').matches) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      $appState.sidebarOpen = false;
      return;
    }
    if (event.key !== 'Tab') return;
    const focusable = sidebarFocusableElements();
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

  $: if (typeof window !== 'undefined' && $appState.sidebarOpen && window.matchMedia('(max-width: 1100px)').matches && !sidebarWasOpen) {
    sidebarWasOpen = true;
    focusBeforeSidebar = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    void focusSidebar();
  } else if (typeof window !== 'undefined' && (!$appState.sidebarOpen || !window.matchMedia('(max-width: 1100px)').matches) && sidebarWasOpen) {
    sidebarWasOpen = false;
    const target = focusBeforeSidebar;
    focusBeforeSidebar = null;
    void tick().then(() => target?.isConnected && target.focus());
  }

  async function expandDirectory(directory: string) {
    if (directoryLoading === directory) return;
    directoryLoading = directory;
    try {
      const result = await api.fetchUntrackedDirectory(directory, $appState.comparisonSnapshotId ?? '');
	  appState.update(state => {
        const index = state.files.findIndex(file => file.path === directory && file.isDirectory);
        if (index < 0) return state;
        const files = [...state.files];
        files.splice(index, 1, ...result.files);
        return {
          ...state,
          files,
          untrackedDirectories: state.untrackedDirectories.filter(path => path !== directory),
          listingTruncated: state.listingTruncated || Boolean(result.listingTruncated),
        };
      });
    } catch (e) {
      if (e instanceof api.APIError && (e.code === 'stale_snapshot' || e.code === 'stale_context')) {
        window.dispatchEvent(new window.CustomEvent('review-context-reload'));
        return;
      }
      addError({ operation: `Expand untracked directory ${directory}`, error: e, retry: () => expandDirectory(directory) });
    } finally {
      if (directoryLoading === directory) directoryLoading = '';
    }
  }

  async function selectFile(path: string) {
    const selected = $appState.files.find(file => file.path === path);
    if (selected?.isSubmodule) {

      window.dispatchEvent(new window.CustomEvent('review-submodule-open', { detail: { path: selected.path } }));
      return;
    }
    if (selected?.isDirectory) {
      await expandDirectory(path);
      return;
    }
    $appState.selectedFile = path;
    if (window.matchMedia('(max-width: 1100px)').matches) {
      $appState.sidebarOpen = false;
    }

    $appState.currentDiff = null;
    const request = diffRequestController.begin();

    const file = $appState.files.find(f => f.path === path);
    if (file?.isUpdated && $appState.checkpoints.length >= 2) {
      $appState.checkpointB = $appState.checkpoints[$appState.checkpoints.length - 1].sha;
      if (file.lastReviewedSha && file.lastReviewedSha !== 'working-tree' && file.lastReviewedSha !== 'working') {
        $appState.checkpointA = file.lastReviewedSha;
      } else {
        $appState.checkpointA = $appState.checkpoints[0].sha;
      }
    }

    if ($appState.checkpointA && $appState.checkpointB) {
      $appState.loading = true;
      try {
        const diff = await api.fetchDiff(path, $appState.checkpointA, $appState.checkpointB, $appState.comparisonSnapshotId ?? '', undefined, { signal: request.signal });

        if (diffRequestController.accepts(request.generation)) {
          $appState.currentDiff = diff;
          diffRequestController.succeed(request.generation);
        }
      } catch (e) {
        if (!diffRequestController.accepts(request.generation)) return;
        if (e instanceof api.APIError && (e.code === 'stale_snapshot' || e.code === 'stale_context')) {
          window.dispatchEvent(new window.CustomEvent('review-context-reload', { detail: { fileIdentity: file?.fileKey ?? path } }));
          return;
        }
        console.error('Failed to load diff:', e);
        addError({
          operation: `Load diff for ${path}`,
          error: e,
          retry: () => {
            if (e instanceof api.APIError && e.code === 'request_timeout') {
              window.dispatchEvent(new window.CustomEvent('review-context-reload', { detail: { fileIdentity: file?.fileKey ?? path } }));
              return;
            }
            return selectFile(path);
          },
        });
      } finally {
        if (diffRequestController.accepts(request.generation)) {
          $appState.loading = false;
        }
      }
    }
  }

  function statusIcon(status: number): string {
    switch (status) {
      case 1: return 'A';
      case 2: return 'D';
      case 3: return 'R';
      default: return 'M';
    }
  }

  function statusLabel(status: number): string {
    switch (status) {
      case 1: return 'Added';
      case 2: return 'Deleted';
      case 3: return 'Renamed';
      default: return 'Modified';
    }
  }

  function statusClass(status: number): string {
    switch (status) {
      case 1: return 'added';
      case 2: return 'deleted';
      case 3: return 'renamed';
      default: return 'modified';
    }
  }

  function formatBytes(bytes: number): string {
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  }

  function isFileReviewed(file: { fileKey?: string; path: string }): boolean {
    const key = file.fileKey ?? file.path;
    return $appState.viewedFileKeys.has(key) || $appState.viewedFileKeys.has(file.path);
  }

  function toggleReviewed(file: { fileKey?: string; path: string }) {
    const key = file.fileKey ?? file.path;
    if (isFileReviewed(file)) {
      unmarkFileViewed(key);
    } else {
      markFileViewed(key);
    }
    scheduleDraftSave();
  }

  function setFilter(filter: FileTreeFilter) {
    activeFilter = filter;
  }

  function toggleFolder(path: string) {
    const next = new SvelteSet(expandedFolders);
    if (next.has(path)) next.delete(path);
    else next.add(path);
    expandedFolders = next;
  }

  function expandAllFolders() {
    expandedFolders = new SvelteSet(folderPaths);
  }

  function collapseAllFolders() {
    expandedFolders = new SvelteSet();
  }

  function isFolderExpanded(path: string): boolean {
    return expandedFolders.has(path);
  }

  function entryFromNode(node: import('$lib/fileTree').FileTreeNode): FileEntry {
    if (node.kind !== 'entry') throw new Error('Expected a file tree entry');
    return node.entry;
  }

  $: reviewedCount = $appState.files.filter(f => isFileReviewed(f)).length;

  $: if ($appState.activeContextKey !== lastContextKey) {
    lastContextKey = $appState.activeContextKey;
    fileFilter = '';
    activeFilter = 'all';
    expandedFolders = new SvelteSet();
    treeInitialized = false;
    lastTreeSignature = '';
  }

  $: searchedFiles = $appState.files.filter(file => {
    const query = fileFilter.trim().toLowerCase();
    return !query || file.path.toLowerCase().includes(query);
  });
  $: filterCounts = Object.fromEntries(filterOptions.map(option => [
    option.id,
    filterFileEntries(searchedFiles, option.id, $appState.viewedFileKeys).length,
  ])) as Record<FileTreeFilter, number>;
  $: visibleFiles = filterFileEntries(searchedFiles, activeFilter, $appState.viewedFileKeys);
  $: fileTree = buildFileTree(visibleFiles);
  $: folderPaths = getFolderPaths(fileTree);
  $: {
    const signature = [...folderPaths].sort().join('\u0001');
    if (signature !== lastTreeSignature) {
      if (!treeInitialized) {
        expandedFolders = new SvelteSet(folderPaths);
        treeInitialized = true;
      } else {
        expandedFolders = new SvelteSet([...expandedFolders].filter(path => folderPaths.has(path)));
      }
      lastTreeSignature = signature;
    }
  }
  $: visibleTreeNodes = flattenFileTree(fileTree, expandedFolders);
</script>

<svelte:window onkeydown={handleSidebarKeydown} />

<aside
  class="sidebar"
  bind:this={sidebarElement}
  class:mobile-open={$appState.sidebarOpen}
  class:compact={compactSidebar}
  class:collapsed={sidebarCollapsed}
  style="width: {sidebarCollapsed ? 44 : sidebarWidth}px"
  aria-label="File navigator"
>
  <div class="sidebar-header">
    <h2>Files</h2>
    <span class="file-count" aria-label="{reviewedCount} of {$appState.files.length} reviewed">
      {reviewedCount} / {$appState.files.length} reviewed
    </span>
    <button
      type="button"
      class="sidebar-toggle"
      onclick={toggleSidebar}
      aria-label={sidebarCollapsed ? 'Expand file navigator' : 'Collapse file navigator'}
      title={sidebarCollapsed ? 'Expand file navigator' : 'Collapse file navigator'}
    >
      {#if sidebarCollapsed}
        <PanelLeftOpen size={16} aria-hidden="true" />
      {:else}
        <PanelLeftClose size={16} aria-hidden="true" />
      {/if}
    </button>
  </div>

  <div class="file-filter">
    <label for="file-filter">Filter files</label>
    <input id="file-filter" type="search" bind:value={fileFilter} placeholder="Search paths…" />
    <div class="filter-toolbar">
      <div class="filter-pills" role="group" aria-label="File filters">
        {#each filterOptions as option (option.id)}
          <button
            type="button"
            class="filter-pill"
            class:active={activeFilter === option.id}
            aria-pressed={activeFilter === option.id}
            onclick={() => setFilter(option.id)}
          >
            {option.label}
            <span class="filter-count">{filterCounts[option.id]}</span>
          </button>
        {/each}
      </div>
      <div class="tree-actions">
        <button type="button" onclick={expandAllFolders} disabled={folderPaths.size === 0}>Expand all</button>
        <button type="button" onclick={collapseAllFolders} disabled={folderPaths.size === 0}>Collapse all</button>
      </div>
    </div>
  </div>

  {#if $appState.listingTruncated || $appState.untrackedDirectories.length > 0}
    <div class="file-list-notice" role="status">
      <strong>Large repository</strong>
      {#if $appState.untrackedDirectories.length > 0}
        <span>{ $appState.untrackedDirectories.length } untracked { $appState.untrackedDirectories.length === 1 ? 'directory' : 'directories' } collapsed by Git.</span>
      {/if}
      {#if $appState.listingTruncated}<span>Some entries could not be listed within the configured Git output limit.</span>{/if}
    </div>
  {/if}

  <div class="file-list" role="listbox" aria-label="Changed files">
    {#each visibleTreeNodes as row (row.node.path)}
      {#if row.node.kind === 'folder'}
        <button
          type="button"
          class="folder-item"
          style="padding-left: {12 + row.depth * (compactSidebar ? 12 : 16)}px"
          onclick={() => toggleFolder(row.node.path)}
          aria-expanded={isFolderExpanded(row.node.path)}
          aria-label={`${isFolderExpanded(row.node.path) ? 'Collapse' : 'Expand'} folder ${row.node.path}`}
          title={row.node.path}
        >
          <ChevronRight class={`folder-chevron${isFolderExpanded(row.node.path) ? ' folder-expanded' : ''}`} size={14} aria-hidden="true" />
          <Folder size={14} aria-hidden="true" />
          <span class="folder-path">{row.node.name}</span>
          <span class="folder-count">{row.node.fileCount}</span>
        </button>
      {:else}
        {@const file = entryFromNode(row.node)}
        <div class="file-row">
          <button
            class="file-item"
            class:selected={$appState.selectedFile === file.path}
            class:reviewed={isFileReviewed(file)}
            onclick={() => selectFile(file.path)}
            disabled={file.isDirectory && directoryLoading === file.path}
            role="option"
            aria-selected={$appState.selectedFile === file.path}
            aria-label="{statusLabel(file.status)}: {file.path}{file.isSubmodule ? ' (submodule — open review)' : ''}{file.isUpdated ? ' (updated since last review)' : ''}{isFileReviewed(file) ? ' (reviewed)' : ''}"
            style="padding-left: {12 + row.depth * (compactSidebar ? 12 : 16)}px"
            title={file.path}
          >
            <span class="status-badge status-{statusClass(file.status)}" aria-hidden="true">{statusIcon(file.status)}</span>
            <span class="file-path">{row.node.name}</span>
            {#if file.isBinary}
              <span class="binary-badge" aria-label="Binary file">Binary{file.binarySize ? ` · ${formatBytes(file.binarySize)}` : ''}</span>
            {/if}
            {#if file.isSubmodule}
              <span class="submodule-badge" aria-label="Submodule; click to open review">Open review</span>
            {/if}
            {#if file.isDirectory}
              <span class="directory-badge" aria-label="Untracked directory">{directoryLoading === file.path ? 'Loading…' : 'Expand'}</span>
            {/if}
            {#if file.isUpdated}
              <span class="updated-badge" aria-label="Updated since last review" title="Changed since last review">Updated</span>
            {/if}
            {#if isFileReviewed(file)}
              <span class="reviewed-badge" aria-label="Reviewed" title="Reviewed">
                <Check size={13} />
              </span>
            {/if}
          </button>
          {#if !file.isDirectory && !file.isSubmodule}
            <button class="review-toggle" type="button" onclick={() => toggleReviewed(file)}
              aria-label={isFileReviewed(file) ? `Mark ${file.path} unreviewed` : `Mark ${file.path} reviewed`}
              title={isFileReviewed(file) ? `Mark ${file.path} unreviewed` : `Mark ${file.path} reviewed`}>
              <Check size={13} aria-hidden="true" />
            </button>
          {/if}
        </div>
      {/if}
    {/each}
    {#if visibleFiles.length === 0}
      <div class="empty-filter">No matching files</div>
    {/if}
  </div>

  <button
    type="button"
    class="resize-handle"
    onmousedown={startResize}
    onkeydown={(e) => {
      if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
        e.preventDefault();
        sidebarWidth = Math.max(196, Math.min(360, sidebarWidth + (e.key === 'ArrowRight' ? 16 : -16)));
      }
    }}
    aria-label="Resize sidebar"
  ></button>
</aside>

<style>
  .sidebar {
    min-width: 196px;
    max-width: 360px;
    border-right: 1px solid var(--color-border);
    background: var(--color-surface);
    display: flex;
    flex-direction: column;
    flex-shrink: 0;
    position: relative;
  }

  .sidebar-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 16px;
    border-bottom: 1px solid var(--color-border);
    font-weight: 600;
    font-size: 13px;
  }

  .sidebar-header h2 {
    min-width: 0;
    margin: 0;
  }

  .sidebar-toggle {
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    width: 28px;
    height: 28px;
    margin-left: 6px;
    padding: 0;
    border: 1px solid transparent;
    border-radius: 4px;
    background: transparent;
    color: var(--color-text-muted);
    cursor: pointer;
  }

  .sidebar-toggle:hover,
  .sidebar-toggle:focus-visible {
    border-color: var(--color-border);
    background: var(--color-surface-hover);
    color: var(--color-primary);
  }

  .sidebar.compact .sidebar-header {
    padding-right: 10px;
    padding-left: 12px;
  }

  .sidebar.compact .file-item {
    gap: 6px;
    padding-right: 8px;
  }

  .sidebar.compact .file-path {
    font-size: 11px;
  }

  .sidebar.compact .review-toggle {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 28px;
    height: 28px;
    padding: 0;
  }

  .sidebar.collapsed {
    min-width: 44px;
    max-width: 44px;
  }

  .sidebar.collapsed .sidebar-header {
    justify-content: center;
    padding: 12px 8px;
  }

  .sidebar.collapsed .sidebar-header h2,
  .sidebar.collapsed .file-count,
  .sidebar.collapsed .file-filter,
  .sidebar.collapsed .file-list-notice,
  .sidebar.collapsed .file-list,
  .sidebar.collapsed .resize-handle {
    display: none;
  }

  .sidebar.collapsed .sidebar-toggle {
    margin-left: 0;
  }

  .file-count {
    background: var(--color-primary-100);
    color: var(--color-primary);
    padding: 1px 8px;
    border-radius: 10px;
    font-size: 12px;
  }

  .file-filter {
    padding: 8px 12px;
    border-bottom: 1px solid var(--color-border);
  }

  .file-filter label {
    display: block;
    margin-bottom: 4px;
    color: var(--color-text-muted);
    font-size: 10px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.4px;
  }

  .file-filter input[type="search"] {
    width: 100%;
    box-sizing: border-box;
    padding: 6px 8px;
    border: 1px solid var(--color-border);
    border-radius: 4px;
    background: var(--color-bg);
    color: var(--color-text);
    font: 12px var(--font-sans);
  }

  .filter-toolbar {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 8px;
  }

  .filter-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }

  .filter-pill,
  .tree-actions button {
    border: 1px solid var(--color-border);
    border-radius: 999px;
    padding: 4px 7px;
    background: var(--color-surface);
    color: var(--color-text-muted);
    font: inherit;
    font-size: 10px;
    cursor: pointer;
  }

  .filter-pill:hover,
  .filter-pill:focus-visible,
  .tree-actions button:hover,
  .tree-actions button:focus-visible {
    border-color: var(--color-primary);
    color: var(--color-primary);
  }

  .filter-pill.active {
    border-color: var(--color-primary);
    background: var(--color-primary-100);
    color: var(--color-primary);
  }

  .filter-count {
    margin-left: 2px;
    font-variant-numeric: tabular-nums;
    opacity: 0.75;
  }

  .tree-actions {
    display: flex;
    gap: 6px;
  }

  .tree-actions button {
    flex: 1;
    border-radius: 4px;
  }

  .tree-actions button:disabled {
    cursor: default;
    opacity: 0.45;
  }

  .empty-filter {
    padding: 18px 12px;
    color: var(--color-text-muted);
    font-size: 12px;
    text-align: center;
  }

  .file-list-notice {
    display: flex;
    flex-direction: column;
    gap: 2px;
    margin: 8px 12px 4px;
    padding: 7px 8px;
    border: 1px solid var(--color-warning-border, var(--color-border));
    border-radius: 4px;
    background: var(--color-warning-bg, var(--color-bg));
    color: var(--color-text-muted);
    font-size: 10px;
    line-height: 1.35;
  }

  .file-list-notice strong { color: var(--color-text); font-size: 11px; }

  .file-list {
    flex: 1;
    overflow-y: auto;
    padding: 4px 0;
  }

  .file-row { display: flex; align-items: center; gap: 4px; padding-right: 6px; }
  .file-row .file-item { flex: 1; min-width: 0; }

  .folder-item {
    display: flex;
    align-items: center;
    gap: 6px;
    width: 100%;
    min-height: 34px;
    padding-top: 5px;
    padding-right: 12px;
    padding-bottom: 5px;
    border: 0;
    background: transparent;
    color: var(--color-text-muted);
    cursor: pointer;
    text-align: left;
    font: inherit;
    font-size: 12px;
    font-weight: 600;
  }

  .folder-item:hover,
  .folder-item:focus-visible {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }

  .folder-chevron {
    flex-shrink: 0;
    transition: transform 150ms ease;
  }

  .folder-chevron.folder-expanded { transform: rotate(90deg); }

  .folder-path {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .folder-count {
    margin-left: auto;
    color: var(--color-text-muted);
    font-size: 10px;
    font-variant-numeric: tabular-nums;
  }

  .review-toggle {
	display: flex;
	align-items: center;
	justify-content: center;
	width: 28px;
	height: 28px;
	margin-left: auto;
	flex-shrink: 0;
    border: 1px solid var(--color-border);
    border-radius: 3px;
	padding: 0;
    background: var(--color-surface);
    color: var(--color-text-muted);
    font: inherit;
	font-size: 10px;
	cursor: pointer;
	}

  .review-toggle:hover,
  .review-toggle:focus-visible { border-color: var(--color-primary); color: var(--color-primary); }

  .file-item {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    padding: 6px 10px;
    background: none;
    border: none;
    text-align: left;
    font-size: 13px;
    color: var(--color-text);
    cursor: pointer;
  }

  .file-item:hover,
  .file-item:focus-visible {
    background: var(--color-surface-hover);
  }

  .file-item.selected {
    background: var(--color-primary-50);
    color: var(--color-primary);
  }

  .status-badge {
    font-size: 12px;
    font-weight: 700;
    width: 20px;
    height: 20px;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 3px;
    flex-shrink: 0;
  }

  .status-modified { background: var(--color-updated-bg); color: var(--color-updated-text); }
  .status-added { background: var(--color-added-bg); color: var(--color-added-text); }
  .status-deleted { background: var(--color-removed-bg); color: var(--color-removed-text); }
  .status-renamed { background: var(--color-renamed-bg); color: var(--color-renamed-text); }

  .file-path {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-family: var(--font-mono);
    font-size: 12px;
  }

  .updated-badge {
    font-size: 11px;
    font-weight: 600;
    color: var(--color-updated);
    background: var(--color-updated-bg);
    padding: 1px 6px;
    border-radius: 4px;
    flex-shrink: 0;
  }

  .binary-badge {
    flex-shrink: 0;
    font-size: 10px;
    color: var(--color-text-muted);
    background: var(--color-bg);
    border: 1px solid var(--color-border);
    border-radius: 3px;
    padding: 1px 4px;
  }

  .submodule-badge {
    font-size: 10px;
    font-weight: 600;
    color: var(--color-submodule);
    background: var(--color-submodule-bg);
    border: 1px solid var(--color-submodule-border);
    padding: 1px 5px;
    border-radius: 3px;
    flex-shrink: 0;
  }

  .directory-badge {
    flex-shrink: 0;
    font-size: 10px;
    color: var(--color-text-muted);
    background: var(--color-bg);
    border: 1px solid var(--color-border);
    border-radius: 3px;
    padding: 1px 4px;
  }

  .file-item:disabled { cursor: default; opacity: 0.8; }
  .file-item:disabled:hover { background: none; }

  .reviewed-badge {
    color: var(--color-approved);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .resize-handle {
    position: absolute;
    top: 0;
    right: -3px;
    width: 6px;
    height: 100%;
    cursor: col-resize;
    z-index: 10;
    background: transparent;
    transition: background 0.15s;
    padding: 0;
    border: 0;
  }

  .resize-handle:hover {
    background: var(--color-primary-light);
  }
</style>
