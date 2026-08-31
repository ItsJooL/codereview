<script lang="ts">
  import { get } from 'svelte/store';
  import { onMount } from 'svelte';
  import { appState } from '$lib/state';
  import * as api from '$lib/api';
  import Sidebar from '$lib/components/Sidebar.svelte';
  import CheckpointBar from '$lib/components/CheckpointBar.svelte';
  import SplitDiff from '$lib/components/SplitDiff.svelte';
  import UnifiedDiff from '$lib/components/UnifiedDiff.svelte';
  import ReviewDrawer from '$lib/components/ReviewDrawer.svelte';
  import ShortcutsHelp from '$lib/components/ShortcutsHelp.svelte';
  import { FileText, AlertTriangle } from 'lucide-svelte';
  import { scheduleDraftSave, saveStateStore } from '$lib/draft';
  import { addError } from '$lib/errors';
  import { readReviewURL, writeReviewURL } from '$lib/urlState';
  import { ContextController, diffRequestController } from '$lib/contextController';
  import { applyReviewContext, applyReviewTimeline, fetchInitialReviewContext, fetchReviewTimeline } from '$lib/reviewContext';

  let pageError = '';
  let pageLoading = true;
  let showHelp = false;
  let serverLost = false;
  let serverLostTimer: ReturnType<typeof setTimeout> | undefined;
  let destroyed = false;
  const contextController = new ContextController();
  const timelineController = new ContextController();

  async function restoreSelectedFile(fileIdentity: string | null) {
    if (!fileIdentity || !$appState.checkpointA || !$appState.checkpointB) return;
    const file = $appState.files.find(item => item.fileKey === fileIdentity || item.path === fileIdentity);
    if (!file) return;
    const request = diffRequestController.begin();
    try {
      const diff = await api.fetchDiff(file.path, $appState.checkpointA, $appState.checkpointB, $appState.comparisonSnapshotId ?? '', undefined, { signal: request.signal });
      if (!diffRequestController.accepts(request.generation)) return;
      $appState.selectedFile = file.path;
      $appState.currentDiff = diff;
      diffRequestController.succeed(request.generation);
    } catch (e) {
      if (!diffRequestController.fail(request.generation)) return;
      addError({ operation: `Restore diff for ${file.path}`, error: e, retry: () => restoreSelectedFile(fileIdentity) });
    }
  }

  async function loadTimeline(contextGeneration: number, draft: api.ReviewSessionResponse['draft'], url: ReturnType<typeof readReviewURL>, fileIdentity: string | null) {
    const request = timelineController.begin();
    $appState.timelineLoading = true;
    try {
      const timeline = await fetchReviewTimeline({ signal: request.signal });
      if (!timelineController.accepts(request.generation) || !contextController.accepts(contextGeneration)) return;
      const activeSnapshot = $appState.comparisonSnapshotId;
      if (timeline.snapshot?.id && activeSnapshot && timeline.snapshot.id !== activeSnapshot) {
        throw new Error('Review timeline belongs to a different review generation; refresh to continue');
      }
      applyReviewTimeline(timeline, draft);
      const valid = new Set((timeline.checkpoints ?? []).map(checkpoint => checkpoint.sha));
      if (url.a && url.b && valid.has(url.a) && valid.has(url.b)) {
        $appState.checkpointA = url.a;
        $appState.checkpointB = url.b;
      }
      timelineController.succeed(request.generation);
      await restoreSelectedFile(fileIdentity ?? $appState.selectedFile);
    } catch (e) {
      if (!timelineController.fail(request.generation)) return;
      if (e instanceof api.APIError && (e.code === 'stale_snapshot' || e.code === 'stale_context')) {
        addError({ operation: 'Load review timeline', message: 'The repository changed while the timeline was loading. Refresh to start a new review generation.' });
      } else {
        addError({ operation: 'Load review timeline', error: e, retry: () => { void loadTimeline(contextGeneration, draft, url, fileIdentity); } });
      }
    } finally {
      if (timelineController.accepts(request.generation)) $appState.timelineLoading = false;
    }
  }

  async function loadData(restoreFileIdentity: string | null = null, recoverStaleSnapshot = true) {
    const request = contextController.begin();
    timelineController.begin();
    $appState.timelineLoading = false;
    try {
      const context = await fetchInitialReviewContext({ signal: request.signal });
      if (!contextController.accepts(request.generation)) return;
      applyReviewContext(context);
      if (context.staleDraft) {
        addError({
          operation: 'Restore saved draft',
          message: context.staleDraft === 'snapshot'
            ? 'The saved draft was not restored because the repository changed. The current files are loaded; start a new review for this state.'
            : 'The saved draft was not restored because the repository context changed. The current files are loaded; start a new review for this context.',
        });
      }
      const url = readReviewURL(window.location.search);
      if (url.view) $appState.viewMode = url.view;
      $appState.drawerOpen = url.drawer;
      if (!contextController.accepts(request.generation)) return;
      $appState.ready = true;
      contextController.succeed(request.generation);
      void loadTimeline(request.generation, context.session.draft, url, restoreFileIdentity ?? url.file);
    } catch (e: unknown) {
      if (!contextController.fail(request.generation)) return;
      let loadError: unknown = e;
      if (recoverStaleSnapshot && e instanceof api.APIError && e.code === 'stale_snapshot') {
        try {

          const info = await api.fetchInfo({ signal: request.signal });
          await api.reloadBase(info.effectiveBase ?? info.branch ?? '', info.csrfToken, { signal: request.signal });
          if (!destroyed) {
            pageError = '';
            pageLoading = true;
            void loadData(restoreFileIdentity, false);
          }
          return;
        } catch (recoveryError) {
          loadError = recoveryError;
        }
      }
      $appState.ready = false;
      console.error('Load error:', loadError);
      pageError = loadError instanceof Error ? loadError.message : String(loadError);
    } finally {
      if (contextController.accepts(request.generation)) pageLoading = false;
    }
  }

  onMount(() => {
      let unsubscribeURL: (() => void) | undefined;
      const handleContextReload = (event: Event) => {
        const detail = (event as Event & { detail?: { fileIdentity?: string } }).detail;
        pageError = '';
        pageLoading = true;
        void loadData(detail?.fileIdentity ?? null);
      };
      window.addEventListener('review-context-reload', handleContextReload);
      void loadData().finally(() => {
        if (destroyed) return;
        unsubscribeURL = appState.subscribe(state => {
        const search = writeReviewURL(window.location.search, {
          file: state.files.find(file => file.path === state.selectedFile)?.fileKey ?? state.selectedFile,
          a: state.checkpointA, b: state.checkpointB,
          view: state.viewMode, drawer: state.drawerOpen,
        });
        if (search !== window.location.search) {
          window.history.replaceState(null, '', `${window.location.pathname}${search}`);
        }
        });
      });
      const evtSource = api.connectKeepalive();
      evtSource.onopen = () => {
        if (serverLostTimer) {
          clearTimeout(serverLostTimer);
          serverLostTimer = undefined;
        }
        serverLost = false;
      };
      evtSource.onerror = () => {

        if (serverLostTimer) return;
        serverLostTimer = setTimeout(() => {
          serverLostTimer = undefined;
          if (evtSource.readyState !== EventSource.OPEN) serverLost = true;
        }, 5000);
      };
      function handleKeydown(e: KeyboardEvent) {
        const inInput = e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement || e.target instanceof HTMLSelectElement;
        if ((e.metaKey || e.ctrlKey) && e.shiftKey && (e.key === 'S' || e.key === 's')) { e.preventDefault(); $appState.viewMode = 'split'; }
        if ((e.metaKey || e.ctrlKey) && e.shiftKey && (e.key === 'U' || e.key === 'u')) { e.preventDefault(); $appState.viewMode = 'unified'; }
        if ((e.metaKey || e.ctrlKey) && e.shiftKey && (e.key === 'R' || e.key === 'r')) { e.preventDefault(); $appState.drawerOpen = !$appState.drawerOpen; }
        if (e.key === 'Escape') {
          $appState.activeCommentLine = null;
          $appState.drawerOpen = false;
          showHelp = false;
        }
        if (!inInput && (e.key === '?' || (e.shiftKey && e.key === '/'))) {
          e.preventDefault();
          showHelp = !showHelp;
        }
      }
      window.addEventListener('keydown', handleKeydown);

      function handleBeforeUnload(e: BeforeUnloadEvent) {
        const state = get(saveStateStore);
        if (state.status === 'saving' || state.pending || state.status === 'error') {
          e.preventDefault();
          e.returnValue = '';
        }
      }
      window.addEventListener('beforeunload', handleBeforeUnload);
      return () => {
        destroyed = true;
        evtSource.close();
		if (serverLostTimer) clearTimeout(serverLostTimer);
		contextController.dispose();
		timelineController.dispose();
        unsubscribeURL?.();
        window.removeEventListener('keydown', handleKeydown);
        window.removeEventListener('beforeunload', handleBeforeUnload);
        window.removeEventListener('review-context-reload', handleContextReload);
      };
  });
</script>

<div class="review-content">
{#if pageLoading || $appState.loading || $appState.timelineLoading}
  <div class="review-loading-indicator" role="status" aria-live="polite"
    aria-label={pageLoading ? 'Loading review context' : 'Loading review data'} data-testid="review-loading-indicator">
    <span class="review-loading-bar" aria-hidden="true"><span></span></span>
  </div>
{/if}

<div class="review-layout" class:sidebar-open={$appState.sidebarOpen}>
  <Sidebar />
  {#if $appState.sidebarOpen}
    <button class="sidebar-backdrop" type="button" aria-label="Close file navigator"
      onclick={() => { $appState.sidebarOpen = false; }}></button>
  {/if}
  <div class="diff-area">
    {#if serverLost}
      <div class="error"><div class="error-box" role="alert">
        <div class="error-title"><AlertTriangle size={18} /> Local review server disconnected</div>
        <div class="error-msg">Your review remains in this page. Reconnect to retry the current context.</div>
        <button class="error-retry-btn" onclick={() => { serverLost = false; pageError = ''; pageLoading = true; loadData(); }}>Reconnect</button>
      </div></div>
    {:else if pageLoading}
      <div class="loading">Loading…</div>
    {:else if pageError}
      <div class="error"><div class="error-box">
        <div class="error-title"><AlertTriangle size={18} /> Error</div>
        <div class="error-msg">{pageError}</div>
        <button class="error-retry-btn" onclick={() => { pageError = ''; pageLoading = true; loadData(); }}>
          Retry
        </button>
      </div></div>
    {:else}
      <CheckpointBar />
      {#if $appState.currentDiff}
        {#if $appState.viewMode === 'split'}
          <SplitDiff diff={$appState.currentDiff} />
        {:else}
          <UnifiedDiff diff={$appState.currentDiff} />
        {/if}
      {:else}
        <div class="empty-state">
          <FileText size={48} strokeWidth={1} />
          <p>Select a file from the sidebar to view its diff.</p>
        </div>
      {/if}
    {/if}
  </div>
  <div class="drawer-host" class:drawer-visible={$appState.drawerOpen} class:drawer-hidden={!$appState.drawerOpen}
    role="presentation" onclick={(event) => { if (event.target === event.currentTarget) $appState.drawerOpen = false; }}
    onkeydown={(event) => { if (event.key === 'Escape') $appState.drawerOpen = false; }}>
    <ReviewDrawer />
  </div>
</div>

</div>

<ShortcutsHelp open={showHelp} onclose={() => { showHelp = false; }} />

<style>
  .review-content { display: flex; flex-direction: column; height: 100%; min-height: 0; }
  .review-loading-indicator {
    position: relative;
    z-index: 2;
    flex: 0 0 3px;
    height: 3px;
    overflow: hidden;
    background: var(--color-primary-100);
  }
  .review-loading-bar {
    position: relative;
    display: block;
    width: 100%;
    height: 100%;
    overflow: hidden;
  }
  .review-loading-bar > span {
    position: absolute;
    inset: 0 auto 0 -25%;
    width: 25%;
    background: var(--color-primary-light);
    animation: review-loading-progress 1.2s ease-in-out infinite;
  }
  @keyframes review-loading-progress {
    from { transform: translateX(0); }
    to { transform: translateX(500%); }
  }
  .review-layout { display: flex; flex: 1; min-height: 0; overflow: hidden; position: relative; }
  .diff-area { flex: 1 1 auto; min-width: 0; min-height: 0; display: flex; flex-direction: column; overflow: hidden; }
  :global(.sidebar) { min-width: 0; min-height: 0; }
  .loading, .empty-state { display: flex; flex-direction: column; align-items: center; justify-content: center; height: 100%; color: var(--color-text-muted); font-size: 15px; gap: 12px; }
  .error { display: flex; align-items: center; justify-content: center; height: 100%; padding: 20px; }
  .error-box { background: var(--color-removed-bg); border: 1px solid var(--color-needs-change); border-radius: var(--color-radius); padding: 16px 24px; color: var(--color-needs-change); font-size: 14px; max-width: 500px; text-align: center; display: flex; flex-direction: column; align-items: center; gap: 10px; }
  .error-title { font-weight: 600; font-size: 16px; display: flex; align-items: center; justify-content: center; gap: 8px; }
  .error-msg { font-family: var(--font-mono); font-size: 13px; word-break: break-all; }
  .error-retry-btn { margin-top: 4px; padding: 6px 16px; background: var(--color-surface); border: 1px solid var(--color-needs-change); color: var(--color-needs-change); border-radius: var(--color-radius); cursor: pointer; font-size: 13px; font-weight: 500; }
  .error-retry-btn:hover { background: var(--color-surface-hover); }
  .drawer-host { flex: 0 0 auto; min-width: 0; height: 100%; }
  .drawer-visible { display: block; }
  .drawer-hidden { display: none; }
  @media (prefers-reduced-motion: reduce) {
    .review-loading-bar > span { animation-duration: 2.4s; }
  }
  .sidebar-backdrop { display: none; }

  @media (max-width: 1100px) {
    .review-layout { display: flex; }
    :global(.sidebar) {
      position: fixed;
      inset: 0 auto 0 0;
      z-index: 50;
      width: min(360px, 90vw) !important;
      max-width: none;
      height: 100%;
      transform: translateX(-105%);
      transition: transform 180ms ease;
      box-shadow: var(--shadow-lg);
    }
    :global(.sidebar.mobile-open) { transform: translateX(0); }
    .sidebar-backdrop {
      display: block;
      position: fixed;
      inset: 0;
      z-index: 40;
      border: 0;
      background: rgba(15, 23, 42, 0.48);
    }
    .drawer-host.drawer-visible {
      display: block;
      position: fixed;
      inset: 0;
      z-index: 60;
      background: rgba(15, 23, 42, 0.48);
      overscroll-behavior: contain;
    }
    .drawer-host.drawer-visible :global(.drawer) {
      width: min(460px, calc(100vw - 24px)) !important;
      max-width: none;
      height: 100%;
      margin-left: auto;
      box-shadow: var(--shadow-lg);
    }
  }

  @media (max-width: 600px) {
    .drawer-host.drawer-visible :global(.drawer) { width: 100% !important; }
  }
</style>
