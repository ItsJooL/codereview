<script lang="ts">
  import type { FileDiff, LineComment, DiffLine } from '$lib/types';
  import { appState } from '$lib/state';
  import { detailRequestController } from '$lib/contextController';
  import * as api from '$lib/api';
  import { saveNewComment, getCommentsForLine, updateCommentText, deleteCommentById } from '$lib/comments';
  import { commentAnchorState } from '$lib/commentState';
  import { computeTokenDiff, renderTokenDiffs } from '$lib/tokenDiff';
  import InlineComment from './InlineComment.svelte';
  import RenderedDiff from './RenderedDiff.svelte';
  import HighlightedCode from './HighlightedCode.svelte';
  import { Maximize2, Minimize2, Eye, Code } from 'lucide-svelte';
  import BinaryPreview from './BinaryPreview.svelte';
  import { addError } from '$lib/errors';

  export let diff: FileDiff;

  let showFullFile = false;
  let showRendered = false;
  let oldContent = '';
  let newContent = '';
  let oldLineNumbers: number[] = [];
  let newLineNumbers: number[] = [];
  let fullFileDiff: FileDiff | null = null;
  let loadingFullFile = false;
  let lastDiffPath = '';

  const MAX_LINES_PER_HUNK = 500;
  let expandedHunks: Record<number, boolean> = {};

  let oldSideEl: HTMLElement;
  let newSideEl: HTMLElement;
  let syncing = false;

  function syncScroll(source: HTMLElement, target: HTMLElement | null) {
    if (!target) return;
    if (syncing) return;
    syncing = true;
    target.scrollTop = source.scrollTop;
    target.scrollLeft = source.scrollLeft;
    requestAnimationFrame(() => { syncing = false; });
  }

  $: if (diff?.path && diff.path !== lastDiffPath) {
    lastDiffPath = diff.path;
    showRendered = false;
    showFullFile = false;
    loadingFullFile = false;
    oldContent = '';
    newContent = '';
    oldLineNumbers = [];
    newLineNumbers = [];
    fullFileDiff = null;
  }

  async function toggleFullFile() {
    if (showFullFile) {

      showFullFile = false;
      fullFileDiff = null;
    } else {

      loadingFullFile = true;
		const request = detailRequestController.begin();
      try {
        if ($appState.selectedFile && $appState.checkpointA && $appState.checkpointB) {
          const loaded = await api.fetchDiff(
            $appState.selectedFile,
            $appState.checkpointA,
            $appState.checkpointB,
            $appState.comparisonSnapshotId ?? '',
            10000,
            { signal: request.signal }
          );
			if (detailRequestController.accepts(request.generation)) {
				if (loaded.truncated) {
					addError({ operation: `Load full file for ${diff.path}`, message: 'The full-file request reached the review limit. The bounded diff remains available.' });
				} else {
					fullFileDiff = loaded;
					showFullFile = true;
				}
				detailRequestController.succeed(request.generation);
			}
        }
      } catch (e) {
        console.error('Failed to load full file:', e);
		if (detailRequestController.accepts(request.generation)) showFullFile = false;
        addError({
          operation: `Load full file for ${diff.path}`,
          error: e,
          retry: () => toggleFullFile(),
        });
      }
		if (detailRequestController.accepts(request.generation)) loadingFullFile = false;
    }
  }

  function startComment(lineNum: number | undefined, lineType: 'old' | 'new', content: string) {
    if (lineNum === undefined) return;
    $appState.activeCommentLine = { lineNum, lineType, content };
  }

  function cancelComment() { $appState.activeCommentLine = null; }

  function handleSaveComment(text: string) {
    if (!$appState.activeCommentLine || !$appState.selectedFile) return;
    saveNewComment($appState.activeCommentLine, $appState.selectedFile, text);
    $appState.activeCommentLine = null;
  }

  function handleUpdateComment(commentId: string, newText: string) {
    updateCommentText(commentId, newText);
  }

  function handleDeleteComment(commentId: string) {
    deleteCommentById(commentId);
  }

  function commentsForLine(lineNum: number | undefined, lineType: 'old' | 'new'): LineComment[] {
    return getCommentsForLine($appState.comments, $appState.selectedFile || '', lineNum, lineType);
  }

  function isNewCommentActive(lineNum: number | undefined, lineType: 'old' | 'new'): boolean {
    return !!$appState.activeCommentLine &&
      $appState.activeCommentLine.lineNum === lineNum &&
      $appState.activeCommentLine.lineType === lineType;
  }

  interface AlignedPair {
    left: DiffLine | null;
    right: DiffLine | null;
    tokenDiff?: { leftHtml: string; rightHtml: string };
  }

  function alignLines(hunk: { lines: DiffLine[] }): AlignedPair[] {
    const pairs: AlignedPair[] = [];
    const removed: DiffLine[] = [];
    const added: DiffLine[] = [];

    for (const line of hunk.lines) {
      if (line.type === 'context') {

        while (removed.length > 0 || added.length > 0) {
          const r = removed.shift() || null;
          const a = added.shift() || null;
          const pair: AlignedPair = { left: r, right: a };
          if (r && a) {
            const td = computeTokenDiff(r.content, a.content);
            pair.tokenDiff = { leftHtml: renderTokenDiffs(td.oldTokens), rightHtml: renderTokenDiffs(td.newTokens) };
          }
          pairs.push(pair);
        }
        pairs.push({ left: line, right: line });
      } else if (line.type === 'removed') {
        removed.push(line);
      } else if (line.type === 'added') {
        added.push(line);
      }
    }

    while (removed.length > 0 || added.length > 0) {
      const r = removed.shift() || null;
      const a = added.shift() || null;
      const pair: AlignedPair = { left: r, right: a };
      if (r && a) {
        const td = computeTokenDiff(r.content, a.content);
        pair.tokenDiff = { leftHtml: renderTokenDiffs(td.oldTokens), rightHtml: renderTokenDiffs(td.newTokens) };
      }
      pairs.push(pair);
    }

    return pairs;
  }

  function isMarkdown(path: string): boolean {
    return path.endsWith('.md') || path.endsWith('.mdx') || path.endsWith('.markdown');
  }

  async function toggleRendered() {
    showRendered = !showRendered;
    if (showRendered && !oldContent && !newContent) {
      await loadRenderedContent(false);
    }
  }

  async function loadRenderedContent(fullFile: boolean) {
    if ($appState.selectedFile && $appState.checkpointA && $appState.checkpointB) {
      try {
        const contextSize = fullFile ? 10000 : 3;
		const request = detailRequestController.begin();
        const diffData = await api.fetchDiff(
          $appState.selectedFile,
          $appState.checkpointA,
          $appState.checkpointB,
          $appState.comparisonSnapshotId ?? '',
          contextSize,
          { signal: request.signal }
        );
		if (detailRequestController.accepts(request.generation)) {
			const old = extractContent(diffData, 'old');
			const current = extractContent(diffData, 'new');
          oldContent = old.content;
          oldLineNumbers = old.sourceLines;
          newContent = current.content;
          newLineNumbers = current.sourceLines;
			detailRequestController.succeed(request.generation);
        }
      } catch (e) {
        console.error('Failed to load content:', e);
      }
    }
  }

  interface ExtractedContent {
    content: string;
    sourceLines: number[];
  }

  function extractContent(diff: any, side: 'old' | 'new'): ExtractedContent {
    if (!diff || !diff.hunks) return { content: '', sourceLines: [] };
    const lines: string[] = [];
    const sourceLines: number[] = [];
    for (const hunk of diff.hunks) {
      for (const line of (hunk.lines || [])) {
        if (side === 'old' && line.type !== 'added') {
          lines.push(line.content);
          sourceLines.push(line.oldNum ?? sourceLines.length + 1);
        } else if (side === 'new' && line.type !== 'removed') {
          lines.push(line.content);
          sourceLines.push(line.newNum ?? sourceLines.length + 1);
        }
      }
    }
    return { content: lines.join('\n'), sourceLines };
  }

  $: displayDiff = showFullFile && fullFileDiff ? fullFileDiff : diff;
</script>

<div class="diff-container">

  {#if isMarkdown($appState.selectedFile || '')}
    <div class="view-toggle-bar">
      <button class="toggle-btn" class:active={!showRendered} onclick={() => { showRendered = false; }}>
        <Code size={14} /> Code
      </button>
      <button class="toggle-btn" class:active={showRendered} onclick={toggleRendered}>
        <Eye size={14} /> Rendered
      </button>
    </div>
  {/if}

{#if displayDiff.isBinary}
  <BinaryPreview filePath={displayDiff.path} size={displayDiff.binarySize ?? 0} />
{:else if !showRendered}
<div class="split-diff" role="region" aria-label="Diff viewer" data-file-path={diff.path}>
	{#if displayDiff.truncated}
		<div class="truncated-notice" role="status">This diff is limited to 5,000 lines. Use a narrower range or inspect the file locally for the remaining content.</div>
	{/if}
  <div class="diff-toolbar">
    <button class="toolbar-btn" onclick={toggleFullFile}
      aria-label={showFullFile ? 'Collapse to diff' : 'Show full file'}
      aria-pressed={showFullFile}
      disabled={loadingFullFile}>
      {#if loadingFullFile}
        Loading…
      {:else if showFullFile}
        <Minimize2 size={14} /> Collapse
      {:else}
        <Maximize2 size={14} /> Full file
      {/if}
    </button>
  </div>

  <div class="split-container" role="table" aria-label="Side-by-side diff">
    <div class="split-side old-side" role="rowgroup" aria-label="Old version"
      bind:this={oldSideEl}
      onscroll={() => { if (newSideEl) syncScroll(oldSideEl, newSideEl); }}>
      {#each displayDiff.hunks as hunk, hunkIdx (hunkIdx)}
        {@const aligned = alignLines(hunk)}
        {@const isTruncated = aligned.length > MAX_LINES_PER_HUNK && !expandedHunks[hunkIdx]}
        {@const displayPairs = isTruncated ? aligned.slice(0, MAX_LINES_PER_HUNK) : aligned}
        <div class="hunk-header" role="heading" aria-level="3">{hunk.header}</div>
        {#each displayPairs as pair, pairIdx (pairIdx)}
          {@const line = pair.left}
          <div class="diff-line {line ? `line-${line.type}` : 'line-empty'}" role="row"
            data-old-line={line?.oldNum ?? ''}>
            {#if line}
              <button class="add-comment-btn"
                onclick={() => startComment(line.oldNum, 'old', line.content)}
                aria-label="Add comment on old line {line.oldNum}"
                title="Add comment">+</button>
              <span class="line-num" aria-hidden="true">{line.oldNum ?? ''}</span>
              {#if pair.tokenDiff}
                <span class="line-content">{@html pair.tokenDiff.leftHtml}</span>
              {:else}
                <span class="line-content"><HighlightedCode code={line.content} filePath={$appState.selectedFile || ''} /></span>
              {/if}
            {:else}
              <span class="line-num" aria-hidden="true"></span>
              <span class="line-content empty"></span>
            {/if}
          </div>
          {#if line}
            {#each commentsForLine(line.oldNum, 'old') as comment (comment.id)}
              <div class="comment-wrapper" role="note">
                <InlineComment
                  initialText={comment.content}
                  mode="display"
                  onSave={(text) => handleUpdateComment(comment.id, text)}
                  onCancel={() => {}}
                  onDelete={() => handleDeleteComment(comment.id)}
                  status={commentAnchorState(comment)}
                />
              </div>
            {/each}
            {#if isNewCommentActive(line.oldNum, 'old')}
              <div class="comment-wrapper">
                <InlineComment onSave={handleSaveComment} onCancel={cancelComment} />
              </div>
            {/if}
          {/if}
        {/each}
        {#if isTruncated}
          <div class="truncated-notice">
            <button class="show-more-btn" onclick={() => { expandedHunks[hunkIdx] = true; expandedHunks = expandedHunks; }}>
              Show remaining lines ({aligned.length - MAX_LINES_PER_HUNK})
            </button>
          </div>
        {/if}
      {/each}
    </div>
    <div class="split-side new-side" role="rowgroup" aria-label="New version"
      bind:this={newSideEl}
      onscroll={() => { if (oldSideEl) syncScroll(newSideEl, oldSideEl); }}>
      {#each displayDiff.hunks as hunk, hunkIdx (hunkIdx)}
        {@const aligned = alignLines(hunk)}
        {@const isTruncated = aligned.length > MAX_LINES_PER_HUNK && !expandedHunks[hunkIdx]}
        {@const displayPairs = isTruncated ? aligned.slice(0, MAX_LINES_PER_HUNK) : aligned}
        <div class="hunk-header" role="heading" aria-level="3">{hunk.header}</div>
        {#each displayPairs as pair, pairIdx (pairIdx)}
          {@const line = pair.right}
          <div class="diff-line {line ? `line-${line.type}` : 'line-empty'}" role="row"
            data-new-line={line?.newNum ?? ''}>
            {#if line}
              <button class="add-comment-btn"
                onclick={() => startComment(line.newNum, 'new', line.content)}
                aria-label="Add comment on new line {line.newNum}"
                title="Add comment">+</button>
              <span class="line-num" aria-hidden="true">{line.newNum ?? ''}</span>
              {#if pair.tokenDiff}
                <span class="line-content">{@html pair.tokenDiff.rightHtml}</span>
              {:else}
                <span class="line-content"><HighlightedCode code={line.content} filePath={$appState.selectedFile || ''} /></span>
              {/if}
            {:else}
              <span class="line-num" aria-hidden="true"></span>
              <span class="line-content empty"></span>
            {/if}
          </div>
          {#if line}
            {#each commentsForLine(line.newNum, 'new') as comment (comment.id)}
              <div class="comment-wrapper" role="note">
                <InlineComment
                  initialText={comment.content}
                  mode="display"
                  onSave={(text) => handleUpdateComment(comment.id, text)}
                  onCancel={() => {}}
                  onDelete={() => handleDeleteComment(comment.id)}
                  status={commentAnchorState(comment)}
                />
              </div>
            {/each}
            {#if isNewCommentActive(line.newNum, 'new')}
              <div class="comment-wrapper">
                <InlineComment onSave={handleSaveComment} onCancel={cancelComment} />
              </div>
            {/if}
          {/if}
        {/each}
      {/each}
    </div>
  </div>
</div>
{/if}

{#if showRendered}
  <div class="rendered-controls">
    <button class="toolbar-btn" onclick={() => loadRenderedContent(true)}>
      Load full file
    </button>
    <button class="toolbar-btn" onclick={() => loadRenderedContent(false)}>
      Show diff only
    </button>
  </div>
  <RenderedDiff {oldContent} {newContent} {oldLineNumbers} {newLineNumbers} filePath={$appState.selectedFile || ''} />
{/if}
</div>

<style>
  .diff-container {
    flex: 1;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .binary-placeholder {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    height: 300px;
    color: var(--color-text-muted);
    gap: 8px;
  }

  .binary-icon {
    font-size: 48px;
    opacity: 0.5;
  }

  .binary-text {
    font-size: 16px;
    font-weight: 600;
  }

  .binary-path {
    font-family: var(--font-mono);
    font-size: 12px;
    opacity: 0.7;
  }

  .binary-size { font: 12px var(--font-mono); color: var(--color-text-muted); }

  .view-toggle-bar {
    display: flex;
    gap: 0;
    border-bottom: 1px solid var(--color-border);
    background: var(--color-bg);
    padding: 0 8px;
  }

  .toggle-btn {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 6px 12px;
    border: none;
    background: transparent;
    color: var(--color-text-muted);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    border-bottom: 2px solid transparent;
    transition: background-color 0.15s, border-color 0.15s, color 0.15s;
  }

  .toggle-btn:hover {
    color: var(--color-text);
  }

  .toggle-btn.active {
    color: var(--color-primary);
    border-bottom-color: var(--color-primary);
  }

  .split-diff {
    flex: 1;
    overflow: auto;
    font-family: var(--font-mono);
    font-size: 13px;
    line-height: 1.6;
  }

  .diff-toolbar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 12px;
    background: var(--color-bg);
    border-bottom: 1px solid var(--color-border);
    position: sticky;
    top: 0;
    z-index: 2;
  }

  .toolbar-btn {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 4px 10px;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    background: var(--color-surface);
    color: var(--color-text-muted);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
  }

  .toolbar-btn:hover:not(:disabled),
  .toolbar-btn:focus-visible:not(:disabled) {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }

  .toolbar-btn:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .hunk-header {
    padding: 4px 12px;
    background: var(--color-primary-50);
    color: var(--color-primary);
    font-size: 12px;
    font-weight: 500;
    border-bottom: 1px solid var(--color-border);
    position: sticky;
    top: 34px;
    z-index: 1;
  }

  .split-container {
    display: grid;
    grid-template-columns: 1fr 1fr;
    flex: 1;
    overflow: hidden;
  }

  .split-side {
    overflow: auto;
  }

  .split-side.old-side {
    border-right: 1px solid var(--color-border);
  }

  .diff-line {
    display: flex;
    white-space: pre;
    min-height: 1.6em;
  }

  .add-comment-btn {
    width: 24px;
    min-width: 24px;
    height: 100%;
    border: none;
    background: transparent;
    color: var(--color-text-light);
    font-size: 14px;
    font-weight: 700;
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    opacity: 0;
    transition: opacity 0.15s, color 0.15s;
    flex-shrink: 0;
  }

  .diff-line:hover .add-comment-btn,
  .diff-line:focus-within .add-comment-btn {
    opacity: 1;
  }

  .add-comment-btn:hover,
  .add-comment-btn:focus-visible {
    color: var(--color-primary);
    background: var(--color-primary-50);
  }

  .line-num {
    width: 45px;
    padding: 0 8px;
    text-align: right;
    color: var(--color-text-light);
    user-select: none;
    flex-shrink: 0;
    border-right: 1px solid var(--color-border);
    font-size: 12px;
  }

  .line-content {
    flex: 1;
    padding: 0 8px;
    white-space: pre;
  }

  .line-content.empty {
    background: var(--color-bg);
  }

  .line-context { background: var(--color-surface); }
  .line-added { background: var(--color-added-bg); }
  .line-added .line-content { color: var(--color-added-text); }
  .line-removed { background: var(--color-removed-bg); }
  .line-removed .line-content { color: var(--color-removed-text); }
  .line-empty { background: var(--color-bg); }

  .comment-wrapper {
    padding: 0 12px 4px 32px;
  }

  .truncated-notice {
    padding: 8px 12px;
    text-align: center;
    border-bottom: 1px solid var(--color-border);
  }

  .show-more-btn {
    padding: 4px 12px;
    border: 1px solid var(--color-primary-light);
    border-radius: var(--color-radius);
    background: var(--color-primary-50);
    color: var(--color-primary);
    font-size: 12px;
    cursor: pointer;
  }

  .show-more-btn:hover {
    background: var(--color-primary-100);
  }

  .rendered-controls {
    display: flex;
    gap: 8px;
    padding: 6px 12px;
    background: var(--color-bg);
    border-bottom: 1px solid var(--color-border);
  }

  :global(.token-added) {
    background: var(--color-added-line);
    border-radius: 2px;
    padding: 0 1px;
  }

  :global(.token-removed) {
    background: var(--color-removed-line);
    border-radius: 2px;
    padding: 0 1px;
    text-decoration: line-through;
    opacity: 0.7;
  }
</style>
