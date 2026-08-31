<script lang="ts">
  import { get } from 'svelte/store';
  import { onDestroy, tick } from 'svelte';
  import { appState } from '$lib/state';
  import { diffRequestController } from '$lib/contextController';
  import * as api from '$lib/api';
  import { resolveComment, restoreComment, updateCommentText, deleteCommentById } from '$lib/comments';
  import { commentAnchorState } from '$lib/commentState';
  import { flushSave, saveStateStore, scheduleDraftSave } from '$lib/draft';
  import { reviewedFilesForViewedKeys } from '$lib/draftState';
  import { addError } from '$lib/errors';
  import { reviewMarkdown } from '$lib/reviewExport';
  import { X, Check, MessageSquare, Clipboard, ChevronUp, ChevronDown, CheckCircle2, Pencil, Trash2 } from 'lucide-svelte';

  let showComments = false;
  let drawerWidth = 360;
  let isResizing = false;
  let startX = 0;
  let startWidth = 0;
  let isSubmitting = false;
  let submitSuccess = false;
  let submitError = '';
  let editingCommentId: string | null = null;
  let editText = '';
  let closeDrawerTimer: ReturnType<typeof setTimeout> | undefined;
  let clearHighlightTimer: ReturnType<typeof setTimeout> | undefined;
  let deleteUndoTimer: ReturnType<typeof setTimeout> | undefined;
  let deletedComment: import('$lib/types').LineComment | null = null;
  let commentFilter: 'open' | 'resolved' | 'stale' | 'all' = 'open';
  let exportStatus = '';
  let expandedGroupKeys: string[] = [];
  let lastGroupSignature = '';
  let drawerElement: HTMLElement;
  let drawerWasOpen = false;
  let focusBeforeDrawer: HTMLElement | null = null;
  let previousBodyOverflow = '';
  let lastContextKey: string | null | undefined;

  type CommentGroup = {
    key: string;
    repository: string;
    filePath: string;
    comments: import('$lib/types').LineComment[];
  };

  function startResize(e: MouseEvent) {
    isResizing = true;
    startX = e.clientX;
    startWidth = drawerWidth;
    document.addEventListener('mousemove', onResize);
    document.addEventListener('mouseup', stopResize);
    document.body.style.cursor = 'col-resize';
    document.body.style.userSelect = 'none';
  }

  function onResize(e: MouseEvent) {
    if (!isResizing) return;
    const delta = startX - e.clientX;
    drawerWidth = Math.max(280, Math.min(600, startWidth + delta));
  }

  function stopResize() {
    isResizing = false;
    document.removeEventListener('mousemove', onResize);
    document.removeEventListener('mouseup', stopResize);
    document.body.style.cursor = '';
    document.body.style.userSelect = '';
  }

  onDestroy(() => {
    stopResize();
    if (closeDrawerTimer) clearTimeout(closeDrawerTimer);
    if (clearHighlightTimer) clearTimeout(clearHighlightTimer);
    if (deleteUndoTimer) clearTimeout(deleteUndoTimer);
    if (typeof document !== 'undefined') document.body.style.overflow = previousBodyOverflow;
  });

  async function focusDrawer() {
    await tick();
    const closeButton = drawerElement?.querySelector<HTMLElement>('.close-btn');
    (closeButton ?? drawerElement?.querySelector<HTMLElement>('button, textarea, input, select'))?.focus();
  }

  function drawerFocusableElements(): HTMLElement[] {
    if (!drawerElement) return [];
    return [...drawerElement.querySelectorAll<HTMLElement>('button, textarea, input, select, [href], [tabindex]:not([tabindex="-1"])')]
      .filter(element => !element.hasAttribute('disabled') && element.offsetParent !== null);
  }

  function handleDrawerKeydown(event: KeyboardEvent) {
    if (!$appState.drawerOpen) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      $appState.drawerOpen = false;
      return;
    }
    if (event.key !== 'Tab') return;
    const focusable = drawerFocusableElements();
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

  $: if (typeof document !== 'undefined' && $appState.drawerOpen && !drawerWasOpen) {
    drawerWasOpen = true;
    if (closeDrawerTimer) {
      clearTimeout(closeDrawerTimer);
      closeDrawerTimer = undefined;
    }
    submitSuccess = false;
    submitError = '';
    focusBeforeDrawer = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    previousBodyOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    void focusDrawer();
  } else if (typeof document !== 'undefined' && !$appState.drawerOpen && drawerWasOpen) {
    drawerWasOpen = false;
    document.body.style.overflow = previousBodyOverflow;
    const target = focusBeforeDrawer;
    focusBeforeDrawer = null;
    void tick().then(() => target?.isConnected && target.focus());
  }

  $: if ($appState.activeContextKey !== lastContextKey) {
    lastContextKey = $appState.activeContextKey;
    submitSuccess = false;
    submitError = '';
    editingCommentId = null;
    editText = '';
    if (closeDrawerTimer) {
      clearTimeout(closeDrawerTimer);
      closeDrawerTimer = undefined;
    }
  }

  async function handleSubmit() {
    if (!$appState.verdict || isSubmitting || !$appState.ready) return;
    isSubmitting = true;
    submitError = '';
    try {
      const expectedContextKey = $appState.activeContextKey;
      const expectedSnapshotId = $appState.comparisonSnapshotId;
      await flushSave();
      const saveState = get(saveStateStore);
      if (saveState.pending || saveState.status === 'saving' || saveState.status === 'error') {
        throw new Error('Draft changes are not durably saved yet. Retry the save before submitting.');
      }
      if ($appState.activeContextKey !== expectedContextKey || $appState.comparisonSnapshotId !== expectedSnapshotId || !$appState.ready) {
        throw new Error('Review context changed while preparing the submission. Reload the current context and retry.');
      }
      const reviewedFiles = reviewedFilesForViewedKeys($appState.files, $appState.viewedFileKeys, $appState.checkpointB);

      await api.submitReview(
        $appState.verdict,
        $appState.summary,
        $appState.comments,
        $appState.csrfToken,
        {
          contextKey: $appState.activeContextKey ?? undefined,
          snapshotId: $appState.comparisonSnapshotId ?? undefined,
          checkpointA: $appState.checkpointA ?? undefined,
          checkpointB: $appState.checkpointB ?? undefined,
          deletedCommentIds: Array.from($appState.deletedCommentIds),
          reviewedFiles,
          disableAutoResolve: $appState.disableAutoResolve,
        }
      );
      submitSuccess = true;
      if (closeDrawerTimer) clearTimeout(closeDrawerTimer);
      closeDrawerTimer = setTimeout(() => {
        $appState.drawerOpen = false;
      }, 1200);
    } catch (e) {
      console.error('Failed to submit review:', e);
      submitError = e instanceof Error ? e.message : 'Failed to submit review';
    } finally {
      isSubmitting = false;
    }
  }

  function handleStartEditComment(comment: { id: string; content: string }) {
    editingCommentId = comment.id;
    editText = comment.content;
  }

  function handleSaveEditComment(commentId: string) {
    if (editText.trim()) {
      updateCommentText(commentId, editText.trim());
      editingCommentId = null;
      editText = '';
    }
  }

  function handleCancelEditComment() {
    editingCommentId = null;
    editText = '';
  }

  function handleDeleteComment(id: string) {
    const comment = $appState.comments.find(item => item.id === id);
    if (!comment) return;
    deleteCommentById(id);
    deletedComment = comment;
    if (deleteUndoTimer) clearTimeout(deleteUndoTimer);
    deleteUndoTimer = setTimeout(() => { deletedComment = null; }, 5000);
    if (editingCommentId === id) {
      handleCancelEditComment();
    }
  }

  function undoDelete() {
    if (!deletedComment) return;
    restoreComment(deletedComment);
    deletedComment = null;
    if (deleteUndoTimer) clearTimeout(deleteUndoTimer);
  }

  function handleResolveComment(id: string) {
    resolveComment(id, 'manual');
  }

  function toggleGroup(key: string) {
    expandedGroupKeys = expandedGroupKeys.includes(key)
      ? expandedGroupKeys.filter(item => item !== key)
      : [...expandedGroupKeys, key];
  }

  function commentLocation(comment: import('$lib/types').LineComment): string {
    const side = comment.anchor?.side ?? comment.lineType;
    const label = side === 'old' ? 'old' : side === 'new' ? 'new' : 'block';
    return `${comment.filePath}:${label}:${comment.anchor?.lineNumber ?? comment.lineNumber}`;
  }

  function escapeSelectorValue(value: string): string {
    return value.replace(/\\/g, '\\\\').replace(/"/g, '\\"');
  }

  async function waitForCommentTarget(filePath: string, selector: string): Promise<HTMLElement[]> {
    const rootSelector = `[data-file-path="${escapeSelectorValue(filePath)}"]`;
    for (let frame = 0; frame < 30; frame++) {
      await tick();
      await new Promise<void>(resolve => requestAnimationFrame(() => resolve()));
      const root = document.querySelector<HTMLElement>(rootSelector);
      if (!root) continue;
      const targets = Array.from(root.querySelectorAll<HTMLElement>(selector));
      if (targets.length > 0) return targets;
    }
    return [];
  }

  async function jumpToComment(comment: import('$lib/types').LineComment) {

    $appState.selectedFile = comment.filePath;
    $appState.currentDiff = null;
    if ($appState.checkpointA && $appState.checkpointB) {
		const request = diffRequestController.begin();
      try {
        const diff = await api.fetchDiff(comment.filePath, $appState.checkpointA, $appState.checkpointB, $appState.comparisonSnapshotId ?? '', undefined, { signal: request.signal });
		if (diffRequestController.accepts(request.generation)) {
			$appState.currentDiff = diff;
			diffRequestController.succeed(request.generation);
		} else return;
      } catch (e) {
        console.error('Failed to load diff for jump:', e);
        addError({
          operation: `Load diff for ${comment.filePath}`,
          error: e,
          retry: () => jumpToComment(comment),
        });
      }
    }
    const side = comment.anchor?.side ?? comment.lineType;
    const anchorID = comment.anchor?.markdownBlockId;
    const sourceLine = comment.anchor?.lineNumber ?? comment.lineNumber;
    if (side === 'block' && !anchorID) {
      addError({
        operation: `Jump to comment on ${comment.filePath}`,
        message: 'This legacy Markdown comment has no source-line anchor. Open the rendered file and re-anchor it before jumping.',
      });
      return;
    }
    const renderedSelector = anchorID
      ? `[data-anchor-id="${escapeSelectorValue(anchorID)}"]`
      : '';
    const lineSelector = side === 'old'
      ? `[data-old-line="${sourceLine}"]`
      : side === 'new'
        ? `[data-new-line="${sourceLine}"]`
        : '';
    let targets = renderedSelector
      ? await waitForCommentTarget(comment.filePath, renderedSelector)
      : await waitForCommentTarget(comment.filePath, lineSelector);

    const rootSelector = `[data-file-path="${escapeSelectorValue(comment.filePath)}"]`;
    const currentRoot = document.querySelector<HTMLElement>(rootSelector);
    const isCodeView = currentRoot?.classList.contains('split-diff') || currentRoot?.classList.contains('unified-diff');
    if (targets.length === 0 && isCodeView && lineSelector) {
      const request = diffRequestController.begin();
      try {
        const fullDiff = await api.fetchDiff(
          comment.filePath,
          $appState.checkpointA ?? '',
          $appState.checkpointB ?? '',
          $appState.comparisonSnapshotId ?? '',
          10000,
          { signal: request.signal },
        );
        if (diffRequestController.accepts(request.generation)) {
          if (!fullDiff.truncated) {
            $appState.currentDiff = fullDiff;
            diffRequestController.succeed(request.generation);
            targets = await waitForCommentTarget(comment.filePath, lineSelector);
          } else {
            diffRequestController.fail(request.generation);
          }
        }
      } catch (e) {
        if (diffRequestController.accepts(request.generation)) diffRequestController.fail(request.generation);
        addError({ operation: `Load full diff for ${comment.filePath}`, error: e });
      }
    }
    if (targets.length !== 1) {
      addError({
        operation: `Jump to comment on ${comment.filePath}`,
        message: targets.length === 0
          ? 'This comment anchor is not present in the current diff. Reload or re-anchor the stale comment.'
          : 'This comment anchor is ambiguous in the current diff. Re-anchor the stale comment.',
      });
      return;
    }
    const targetEl = targets[0];
    targetEl.tabIndex = -1;
    targetEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
    targetEl.focus({ preventScroll: true });
    targetEl.classList.add('line-highlight');
    clearHighlightTimer = setTimeout(() => targetEl.classList.remove('line-highlight'), 2000);
  }

  async function exportMarkdown() {
    const md = reviewMarkdown({ verdict: $appState.verdict, summary: $appState.summary, comments: $appState.comments,
      contextKey: $appState.activeContextKey, checkpointA: $appState.checkpointA, checkpointB: $appState.checkpointB,
      agentMessage: $appState.agentMessage });
    try {
      await navigator.clipboard.writeText(md);
      exportStatus = 'Review copied to clipboard.';
    } catch {
      const blob = new globalThis.Blob([md], { type: 'text/markdown;charset=utf-8' });
      const link = document.createElement('a');
      link.href = globalThis.URL.createObjectURL(blob);
      link.download = 'code-review.md';
      link.click();
      globalThis.URL.revokeObjectURL(link.href);
      exportStatus = 'Clipboard access was denied; downloaded review Markdown instead.';
    }
  }

  $: unresolvedCount = $appState.comments.filter(c => !c.resolved).length;
  $: resolvedCount = $appState.comments.filter(c => c.resolved).length;
  $: reviewedCount = $appState.viewedFileKeys.size;
  $: saveState = $saveStateStore;
  $: visibleComments = $appState.comments.filter(comment => {
    const state = commentAnchorState(comment);
    return commentFilter === 'all' || (commentFilter === 'open' && state === 'open') ||
      (commentFilter === 'resolved' && state.startsWith('resolved')) ||
      (commentFilter === 'stale' && state === 'stale-anchor');
  });
  $: commentGroups = visibleComments.reduce<CommentGroup[]>((groups, comment) => {
    const repository = comment.repo || $appState.activeContextKey || 'Current repository';
    const key = `${repository}\u0000${comment.filePath}`;
    const group = groups.find(item => item.key === key);
    if (group) group.comments.push(comment);
    else groups.push({ key, repository, filePath: comment.filePath, comments: [comment] });
    return groups;
  }, []);
  $: {
    const signature = commentGroups.map(group => group.key).join('\u0001');
    if (signature !== lastGroupSignature) {
      expandedGroupKeys = [...new Set([...expandedGroupKeys, ...commentGroups.map(group => group.key)])];
      lastGroupSignature = signature;
    }
  }
</script>

<!-- svelte-ignore a11y-no-noninteractive-element-interactions -->
<svelte:window onkeydown={handleDrawerKeydown} />

<dialog open class="drawer" bind:this={drawerElement} style="width: {drawerWidth}px" aria-modal="true" aria-labelledby="review-panel-title" onmousedown={(e) => e.stopPropagation()}>

  <!-- svelte-ignore a11y-no-static-element-interactions -->
  <button
    type="button"
    class="resize-handle"
    onmousedown={startResize}
    onkeydown={(e) => {
      if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
        e.preventDefault();
        drawerWidth = Math.max(280, Math.min(600, drawerWidth + (e.key === 'ArrowLeft' ? 16 : -16)));
      }
    }}
    aria-label="Resize drawer"
  ></button>

  <div class="drawer-header">
    <h2 id="review-panel-title">Review</h2>
    <button class="close-btn" onclick={() => { $appState.drawerOpen = false; }} aria-label="Close review panel">
      <X size={18} />
    </button>
  </div>
  <div class="drawer-body">
    {#if $appState.agentMessage}
      <div class="agent-message" role="note">
        <span class="field-label">Agent context</span>
        <div>{ $appState.agentMessage }</div>
      </div>
    {/if}
    <div class="field">
      <span class="field-label" id="verdict-label">Verdict</span>
      <div class="verdict-buttons" role="radiogroup" aria-labelledby="verdict-label">
          <button class="verdict-btn approved"
          class:active={$appState.verdict === 'APPROVED'}
          onclick={() => { $appState.verdict = 'APPROVED'; scheduleDraftSave(); }}
          role="radio"
          aria-checked={$appState.verdict === 'APPROVED'}
          aria-label="Approve">
          <Check size={14} /> Approve
        </button>
        <button class="verdict-btn needs-change"
          class:active={$appState.verdict === 'NEEDS_CHANGES'}
          onclick={() => { $appState.verdict = 'NEEDS_CHANGES'; scheduleDraftSave(); }}
          role="radio"
          aria-checked={$appState.verdict === 'NEEDS_CHANGES'}
          aria-label="Needs changes">
          <X size={14} /> Needs Changes
        </button>
        <button class="verdict-btn comments"
          class:active={$appState.verdict === 'COMMENTS_ONLY'}
          onclick={() => { $appState.verdict = 'COMMENTS_ONLY'; scheduleDraftSave(); }}
          role="radio"
          aria-checked={$appState.verdict === 'COMMENTS_ONLY'}
          aria-label="Comments only">
          <MessageSquare size={14} /> Comments
        </button>
      </div>
    </div>
    <div class="field">
      <label for="review-summary">Summary</label>
      <textarea id="review-summary" bind:value={$appState.summary} oninput={() => scheduleDraftSave()} rows="3" maxlength="10000" placeholder="Overall review notes…"></textarea>
    </div>
    <div class="field">
      <button class="toggle-comments" onclick={() => { showComments = !showComments; }}
        aria-expanded={showComments}
        aria-controls="comment-list">
        <span>Comments ({unresolvedCount} unresolved, {resolvedCount} resolved)</span>
        {#if showComments}<ChevronUp size={14} aria-hidden="true" />{:else}<ChevronDown size={14} aria-hidden="true" />{/if}
      </button>
      {#if showComments}
        <label class="sr-only" for="comment-filter">Filter comments</label>
        <select id="comment-filter" bind:value={commentFilter} class="comment-filter">
          <option value="open">Open ({unresolvedCount})</option>
          <option value="resolved">Resolved ({resolvedCount})</option>
          <option value="stale">Stale anchors</option>
          <option value="all">All comments</option>
        </select>
      {/if}
      {#if showComments && $appState.comments.length > 0}
        <div id="comment-list" class="comment-list" role="list" aria-label="Review comments">
          {#each commentGroups as group (group.key)}
            <section class="comment-group" aria-label="Comments for {group.repository} {group.filePath}">
              <button class="comment-group-toggle" onclick={() => toggleGroup(group.key)} aria-expanded={expandedGroupKeys.includes(group.key)}>
                <span>{group.repository}</span>
                <code>{group.filePath}</code>
                <span>{group.comments.length}</span>
                {#if expandedGroupKeys.includes(group.key)}<ChevronUp size={14} aria-hidden="true" />{:else}<ChevronDown size={14} aria-hidden="true" />{/if}
              </button>
              {#if expandedGroupKeys.includes(group.key)}
                {#each group.comments as comment (comment.id)}
                  <div class="comment-item" class:resolved={comment.resolved} role="listitem">
                    <div class="comment-header">
                      <button class="comment-file jump-link" onclick={() => jumpToComment(comment)}
                        aria-label="Jump to {commentLocation(comment)}">
                        {commentLocation(comment)}
                      </button>
                      <div class="comment-actions">
                        {#if comment.resolved}
                          <span class="resolved-badge" aria-label="Resolved">
                            <CheckCircle2 size={12} /> {comment.resolvedBy === 'auto' ? 'Auto' : 'Resolved'}
                          </span>
                        {:else}
                          <button class="icon-btn" onclick={() => handleStartEditComment(comment)} aria-label="Edit comment on {commentLocation(comment)}" title="Edit comment">
                            <Pencil size={12} />
                          </button>
                          <button class="resolve-btn" onclick={() => handleResolveComment(comment.id)} aria-label="Resolve comment on {commentLocation(comment)}">
                            <Check size={12} /> Resolve
                          </button>
                        {/if}
                        <button class="icon-btn delete-btn" onclick={() => handleDeleteComment(comment.id)} aria-label="Delete comment on {commentLocation(comment)}" title="Delete comment">
                          <Trash2 size={12} />
                        </button>
                      </div>
                    </div>
                    {#if comment.codeSnippet}<div class="comment-snippet" aria-label="Code snippet"><code>{comment.codeSnippet}</code></div>{/if}
                    {#if editingCommentId === comment.id}
                      <div class="comment-edit-form">
                        <textarea bind:value={editText} rows="2" class="edit-textarea"></textarea>
                        <div class="edit-actions">
                          <button type="button" class="btn-cancel" onclick={handleCancelEditComment}>Cancel</button>
                          <button type="button" class="btn-save" onclick={() => handleSaveEditComment(comment.id)} disabled={!editText.trim()}>Save</button>
                        </div>
                      </div>
                    {:else}
                      <div class="comment-body">{comment.content}</div>
                    {/if}
                  </div>
                {/each}
              {/if}
            </section>
          {/each}
        </div>
      {:else if showComments}
        <div class="info-empty">No comments yet</div>
      {/if}
      {#if deletedComment}
        <div class="undo-delete" role="status">Comment deleted. <button type="button" onclick={undoDelete}>Undo</button></div>
      {/if}
    </div>
  </div>
  {#if submitSuccess}
    <div class="submit-feedback success" role="status">
      <CheckCircle2 size={14} /> Review submitted
    </div>
  {:else if submitError}
    <div class="submit-feedback error" role="alert">
      <span>{submitError}</span>
      <button type="button" class="retry-btn" onclick={handleSubmit}>Retry</button>
    </div>
  {/if}
  {#if exportStatus}
    <div class="submit-feedback success" role="status">{exportStatus}</div>
  {/if}
  <div class="drawer-options">
    <label class="auto-resolve-toggle">
      <input type="checkbox" bind:checked={$appState.disableAutoResolve} onchange={() => scheduleDraftSave()} />
      <span>Keep comments open when files change</span>
    </label>
  </div>
  <div class="submission-preview" role="note" aria-label="Submission summary">
    <div class="submission-summary-header">
      <strong>Submission summary</strong>
      <span class:summary-ready={$appState.verdict && $appState.ready}>
        {$appState.verdict && $appState.ready ? 'Ready to submit' : 'Action required'}
      </span>
    </div>
    <div class="submission-metrics" aria-label="Review totals">
      <div class="submission-metric open"><strong>{unresolvedCount}</strong><span>Open</span></div>
      <div class="submission-metric resolved"><strong>{resolvedCount}</strong><span>Resolved</span></div>
      <div class="submission-metric reviewed"><strong>{reviewedCount}</strong><span>Files reviewed</span></div>
    </div>
    <div class="submission-context">
      <span>Context</span><code>{$appState.activeContextKey ?? 'unavailable'}</code>
      <span>Range</span><code>{$appState.checkpointA ?? 'none'} → {$appState.checkpointB ?? 'none'}</code>
    </div>
  </div>
  <div class="drawer-footer">
    <button class="export-btn" onclick={exportMarkdown} aria-label="Export review as Markdown">
      <Clipboard size={14} /> Export
    </button>
    <button class="submit-btn" onclick={handleSubmit} disabled={!$appState.verdict || isSubmitting || !$appState.ready || saveState.pending || saveState.status === 'saving'}
      aria-label="Submit review{!$appState.verdict ? ' (select a verdict first)' : saveState.pending || saveState.status === 'saving' ? ' (waiting for draft save)' : !$appState.ready ? ' (review context unavailable)' : ''}">
      {#if isSubmitting}
        Submitting…
      {:else if submitSuccess}
        Submitted
      {:else}
        Submit Review
      {/if}
    </button>
  </div>
</dialog>

<style>
  .drawer {
    border-left: 1px solid var(--color-border);
    border-top: 0;
    border-right: 0;
    border-bottom: 0;
    margin: 0;
    background: var(--color-surface);
    display: flex;
    flex-direction: column;
    flex-shrink: 0;
    position: relative;
    height: 100%;
    max-height: 100%;
    box-sizing: border-box;
    overflow: hidden;
  }

  .resize-handle {
    position: absolute;
    top: 0;
    left: -3px;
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

  .drawer-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 16px;
    border-bottom: 1px solid var(--color-border);
    font-weight: 600;
  }

  .close-btn {
    background: none;
    border: 1px solid transparent;
    color: var(--color-text-muted);
    cursor: pointer;
    display: flex;
    align-items: center;
    padding: 2px;
    border-radius: 3px;
  }

  .close-btn:hover,
  .close-btn:focus-visible {
    color: var(--color-text);
    background: var(--color-surface-hover);
  }

  .drawer-body {
    flex: 1;
    padding: 16px;
    overflow-y: auto;
  }

  .field {
    margin-bottom: 20px;
  }

  .agent-message {
    margin-bottom: 20px;
    padding: 10px;
    border: 1px solid var(--color-primary-100);
    border-radius: var(--color-radius);
    background: var(--color-primary-50);
    color: var(--color-text);
    font-size: 12px;
    line-height: 1.4;
  }

  .field-label, .field label {
    display: block;
    font-size: 12px;
    font-weight: 600;
    color: var(--color-text-muted);
    text-transform: uppercase;
    letter-spacing: 0.5px;
    margin-bottom: 8px;
  }

  .verdict-buttons {
    display: flex;
    gap: 6px;
  }

  .verdict-btn {
    flex: 1;
    padding: 8px;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    background: var(--color-surface);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    transition: background-color 0.15s, border-color 0.15s, color 0.15s;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
  }

  .verdict-btn.active.approved {
    background: var(--color-added-bg);
    border-color: var(--color-approved);
    color: var(--color-approved);
  }

  .verdict-btn.active.needs-change {
    background: var(--color-removed-bg);
    border-color: var(--color-needs-change);
    color: var(--color-needs-change);
  }

  .verdict-btn.active.comments {
    background: var(--color-primary-50);
    border-color: var(--color-primary);
    color: var(--color-primary);
  }

  textarea {
    width: 100%;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    padding: 8px;
    font-family: var(--font-sans);
    font-size: 13px;
    resize: vertical;
  }

  .toggle-comments {
    display: flex;
    align-items: center;
    justify-content: space-between;
    width: 100%;
    padding: 8px 12px;
    background: var(--color-primary-50);
    border: 1px solid var(--color-primary-100);
    border-radius: var(--color-radius);
    font-size: 12px;
    font-weight: 500;
    color: var(--color-primary);
    cursor: pointer;
  }

  .comment-list {
    margin-top: 8px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .comment-group {
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    overflow: hidden;
  }

  .comment-group-toggle {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto auto;
    align-items: center;
    width: 100%;
    gap: 6px;
    padding: 7px 9px;
    border: 0;
    background: var(--color-bg);
    color: var(--color-text-muted);
    cursor: pointer;
    text-align: left;
    font-size: 11px;
  }

  .comment-group-toggle code {
    min-width: 0;
    max-width: 130px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .comment-group .comment-item {
    margin: 8px;
  }

  .comment-item {
    padding: 10px;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    font-size: 12px;
  }

  .comment-item.resolved { opacity: 0.6; }

  .comment-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 4px;
  }

  .comment-actions {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  .icon-btn {
    background: none;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    color: var(--color-text-muted);
    padding: 3px 6px;
    cursor: pointer;
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .icon-btn:hover {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }

  .icon-btn.delete-btn:hover {
    border-color: var(--color-needs-change);
    color: var(--color-needs-change);
    background: var(--color-removed-bg);
  }

  .comment-edit-form {
    margin-top: 6px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .edit-textarea {
    width: 100%;
    box-sizing: border-box;
    padding: 6px;
    font-family: inherit;
    font-size: 12px;
    background: var(--color-bg);
    border: 1px solid var(--color-border);
    border-radius: 3px;
    color: var(--color-text);
    resize: vertical;
  }

  .edit-textarea:focus {
    outline: none;
    border-color: var(--color-primary);
  }

  .edit-actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }

  .btn-cancel {
    padding: 3px 8px;
    font-size: 11px;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    background: var(--color-surface);
    color: var(--color-text-muted);
    cursor: pointer;
  }

  .btn-save {
    padding: 3px 8px;
    font-size: 11px;
    border: 1px solid var(--color-primary);
    border-radius: 3px;
    background: var(--color-primary);
    color: white;
    font-weight: 500;
    cursor: pointer;
  }

  .btn-save:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .comment-file {
    font-family: var(--font-mono);
    font-size: 11px;
    color: var(--color-primary-light);
  }

  .resolved-badge {
    font-size: 11px;
    color: var(--color-approved);
    font-weight: 500;
    display: flex;
    align-items: center;
    gap: 4px;
  }

  .resolve-btn {
    font-size: 11px;
    padding: 3px 10px;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    background: var(--color-surface);
    color: var(--color-text-muted);
    cursor: pointer;
    display: flex;
    align-items: center;
    gap: 4px;
  }

  .resolve-btn:hover,
  .resolve-btn:focus-visible {
    border-color: var(--color-approved);
    color: var(--color-approved);
  }

  .comment-snippet {
    font-family: var(--font-mono);
    font-size: 11px;
    background: var(--color-bg);
    padding: 4px 8px;
    border-radius: 3px;
    margin-bottom: 4px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .comment-body {
    color: var(--color-text);
    line-height: 1.4;
  }

  .drawer-options {
    padding: 8px 16px;
    border-top: 1px solid var(--color-border);
    background: var(--color-bg);
  }

  .submission-preview {
    padding: 10px 16px 12px;
    border-top: 1px solid var(--color-border);
    background: var(--color-bg);
  }

  .submission-summary-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 9px;
    color: var(--color-text);
    font-size: 12px;
  }

  .submission-summary-header > span {
    color: var(--color-needs-change);
    font-size: 10px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.35px;
  }

  .submission-summary-header > span.summary-ready { color: var(--color-approved); }

  .submission-metrics {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 6px;
  }

  .submission-metric {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
    padding: 7px 8px;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    background: var(--color-surface);
  }

  .submission-metric strong { font-size: 16px; line-height: 1; color: var(--color-text); }
  .submission-metric span { overflow: hidden; color: var(--color-text-muted); font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }
  .submission-metric.open strong { color: var(--color-needs-change); }
  .submission-metric.resolved strong { color: var(--color-approved); }
  .submission-metric.reviewed strong { color: var(--color-primary); }

  .submission-context {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 3px 8px;
    margin-top: 9px;
    color: var(--color-text-muted);
    font-size: 10px;
  }

  .submission-context code {
    overflow: hidden;
    color: var(--color-text);
    font-family: var(--font-mono);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .auto-resolve-toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 11px;
    color: var(--color-text-muted);
    cursor: pointer;
    user-select: none;
  }

  .auto-resolve-toggle input {
    cursor: pointer;
    margin: 0;
  }

  .drawer-footer {
    padding: 12px 16px;
    border-top: 1px solid var(--color-border);
    display: flex;
    gap: 8px;
  }

  .export-btn {
    flex: 1;
    padding: 10px;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    font-size: 13px;
    font-weight: 500;
    color: var(--color-text);
    cursor: pointer;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
  }

  .export-btn:hover,
  .export-btn:focus-visible {
    background: var(--color-surface-hover);
  }

  .submit-btn {
    flex: 1;
    padding: 10px;
    background: var(--color-primary);
    color: white;
    border: none;
    border-radius: var(--color-radius);
    font-size: 14px;
    font-weight: 600;
    cursor: pointer;
  }

  .submit-btn:hover:not(:disabled),
  .submit-btn:focus-visible:not(:disabled) {
    background: var(--color-primary-dark);
  }

  .submit-btn:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .submit-feedback {
    margin: 0 16px 8px;
    padding: 8px 12px;
    border-radius: var(--color-radius);
    font-size: 12px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .submit-feedback.success {
    background: var(--color-added-bg);
    color: var(--color-approved);
    border: 1px solid var(--color-approved);
  }

  .submit-feedback.error {
    background: var(--color-removed-bg);
    color: var(--color-needs-change);
    border: 1px solid var(--color-needs-change);
  }

  .retry-btn {
    background: none;
    border: 1px solid currentColor;
    color: inherit;
    border-radius: 3px;
    padding: 2px 8px;
    font-size: 11px;
    cursor: pointer;
    font-weight: 500;
  }

  .info-empty {
    padding: 12px;
    text-align: center;
    color: var(--color-text-muted);
    font-size: 12px;
    font-style: italic;
  }
</style>
