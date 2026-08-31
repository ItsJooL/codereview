<script lang="ts">
  import type { FileDiff } from '$lib/types';
  import { appState } from '$lib/state';
  import { detailRequestController } from '$lib/contextController';
  import * as api from '$lib/api';
  import { deleteCommentById, getCommentsForLine, saveNewComment, updateCommentText } from '$lib/comments';
  import { commentAnchorState } from '$lib/commentState';
  import InlineComment from './InlineComment.svelte';
  import { ChevronDown, ChevronUp, Maximize2 } from 'lucide-svelte';
  import BinaryPreview from './BinaryPreview.svelte';
  import { addError } from '$lib/errors';

  export let diff: FileDiff;

  let expandedHunks: Record<number, boolean> = {};
  let expandedDiffs: Record<number, FileDiff> = {};
  let showFullFile = false;
  let fullFileDiff: FileDiff | null = null;
	let loadingFullFile = false;
	let fullFileError = '';
  let lastDiffPath = '';
  const MAX_LINES_PER_HUNK = 500;

  $: if (diff?.path && diff.path !== lastDiffPath) {
    lastDiffPath = diff.path;
    expandedHunks = {};
    expandedDiffs = {};
    showFullFile = false;
    fullFileDiff = null;
		loadingFullFile = false;
		fullFileError = '';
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

  function lineTypeForLine(line: any): 'old' | 'new' {
    return line.type === 'removed' ? 'old' : 'new';
  }

  function commentsForLine(lineNum: number | undefined, lineType: 'old' | 'new') {
    return getCommentsForLine($appState.comments, $appState.selectedFile ?? '', lineNum, lineType);
  }

  async function expandHunk(hunkIndex: number) {
    if (expandedHunks[hunkIndex]) {

      expandedHunks[hunkIndex] = false;
      delete expandedDiffs[hunkIndex];
      expandedHunks = expandedHunks;
      expandedDiffs = expandedDiffs;
    } else {

      if (!$appState.selectedFile || !$appState.checkpointA || !$appState.checkpointB) return;
		const request = detailRequestController.begin();
      try {
        const expandedDiff = await api.fetchDiff(
          $appState.selectedFile,
          $appState.checkpointA,
          $appState.checkpointB,
          $appState.comparisonSnapshotId ?? '',
          50,
          { signal: request.signal }
        );
		if (detailRequestController.accepts(request.generation)) {
          expandedHunks[hunkIndex] = true;
          expandedDiffs[hunkIndex] = expandedDiff;
          expandedHunks = expandedHunks;
          expandedDiffs = expandedDiffs;
			detailRequestController.succeed(request.generation);
        }
      } catch (e) {
        console.error('Failed to expand hunk:', e);
        addError({
          operation: `Expand diff context for ${diff.path}`,
          error: e,
        });
      }
    }
  }

  async function loadFullFile() {
    if (!$appState.selectedFile || !$appState.checkpointA || !$appState.checkpointB) return;
		loadingFullFile = true;
		fullFileError = '';
		const request = detailRequestController.begin();
    try {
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
				fullFileError = 'The full-file request reached the review limit. The bounded diff remains available below.';
			} else {
				fullFileDiff = loaded;
				showFullFile = true;
			}
			detailRequestController.succeed(request.generation);
		}
    } catch (e) {
		if (detailRequestController.accepts(request.generation)) fullFileError = 'Could not load the full file. The diff is still available below.';
      console.error('Failed to load full file:', e);
      addError({
        operation: `Load full file for ${diff.path}`,
        error: e,
        retry: () => loadFullFile(),
      });
		} finally {
			if (detailRequestController.accepts(request.generation)) loadingFullFile = false;
    }
  }

  function collapseFullFile() {
    showFullFile = false;
    fullFileDiff = null;
  }

  function getHunkLines(hunkIndex: number) {
    if (showFullFile && fullFileDiff) {

      return fullFileDiff.hunks.flatMap(h => h.lines);
    }
    if (expandedHunks[hunkIndex] && expandedDiffs[hunkIndex]) {

      const sourceHunk = diff.hunks[hunkIndex];
      const expandedHunk = expandedDiffs[hunkIndex].hunks.find(h => h.id === sourceHunk.id);
      if (expandedHunk) {
        return expandedHunk.lines;
      }
    }
    return diff.hunks[hunkIndex].lines;
  }

  function visibleHunkLines(hunkIndex: number) {
    const lines = getHunkLines(hunkIndex);
    return lines.length > MAX_LINES_PER_HUNK && !expandedHunks[hunkIndex]
      ? lines.slice(0, MAX_LINES_PER_HUNK)
      : lines;
  }

  function isHunkTruncated(hunkIndex: number): boolean {
    return !showFullFile && getHunkLines(hunkIndex).length > MAX_LINES_PER_HUNK && !expandedHunks[hunkIndex];
  }

  function showRemaining(hunkIndex: number) {
    expandedHunks[hunkIndex] = true;
    expandedHunks = expandedHunks;
  }
</script>

<div class="unified-diff" data-file-path={diff.path}>
	{#if diff.truncated}
		<div class="truncated-notice" role="status">This diff is limited to 5,000 lines. Use a narrower range or inspect the file locally for the remaining content.</div>
	{/if}
  <div class="diff-toolbar">
    {#if showFullFile}
      <button class="expand-btn" onclick={collapseFullFile}>
        <ChevronUp size={14} /> Collapse to diff
      </button>
    {:else}
      <button class="expand-btn" onclick={loadFullFile} disabled={loadingFullFile}>
			{#if loadingFullFile}Loading full file…{:else}<Maximize2 size={14} /> Show full file{/if}
      </button>
    {/if}
  </div>
	{#if fullFileError}
		<div class="truncated-notice" role="alert">{fullFileError} <button class="show-more-btn" onclick={loadFullFile}>Retry</button></div>
	{/if}

  {#if diff.isBinary}
    <BinaryPreview filePath={diff.path} size={diff.binarySize ?? 0} />
  {:else if showFullFile && fullFileDiff}

    {#each fullFileDiff.hunks as hunk, hunkIdx (hunkIdx)}
      {#each hunk.lines as line, lineIdx (lineIdx)}
        <div class="diff-line line-{line.type}" data-old-line={line.oldNum ?? ''} data-new-line={line.newNum ?? ''}>
          <button class="add-comment-btn"
            onclick={() => startComment(line.oldNum ?? line.newNum, lineTypeForLine(line), line.content)}
            title="Add comment">+</button>
          <span class="line-num">{line.oldNum ?? ''}</span>
          <span class="line-num">{line.newNum ?? ''}</span>
          <span class="line-prefix">{line.type === 'added' ? '+' : line.type === 'removed' ? '-' : ' '}</span>
          <span class="line-content">{line.content}</span>
        </div>
        {#if $appState.activeCommentLine &&
          $appState.activeCommentLine.lineNum === (line.oldNum ?? line.newNum) &&
          $appState.activeCommentLine.lineType === lineTypeForLine(line)}
          <InlineComment onSave={handleSaveComment} onCancel={cancelComment} />
        {/if}
        {#each commentsForLine(line.oldNum, 'old') as comment (comment.id)}
          <InlineComment initialText={comment.content} mode="display"
            onSave={(text) => updateCommentText(comment.id, text)} onCancel={() => {}}
            onDelete={() => deleteCommentById(comment.id)} status={commentAnchorState(comment)} />
        {/each}
        {#each commentsForLine(line.newNum, 'new') as comment (comment.id)}
          <InlineComment initialText={comment.content} mode="display"
            onSave={(text) => updateCommentText(comment.id, text)} onCancel={() => {}}
            onDelete={() => deleteCommentById(comment.id)} status={commentAnchorState(comment)} />
        {/each}
      {/each}
    {/each}
  {:else}

    {#each diff.hunks as hunk, hunkIndex (hunkIndex)}
      <div class="hunk-header">
        <span>{hunk.header}</span>
        <button class="hunk-expand" onclick={() => expandHunk(hunkIndex)} title="Expand context">
          {#if expandedHunks[hunkIndex]}
            <ChevronUp size={12} /> Collapse
          {:else}
            <ChevronDown size={12} /> Expand
          {/if}
        </button>
      </div>
      {#each visibleHunkLines(hunkIndex) as line, lineIdx (lineIdx)}
        <div class="diff-line line-{line.type}" data-old-line={line.oldNum ?? ''} data-new-line={line.newNum ?? ''}>
          <button class="add-comment-btn"
            onclick={() => startComment(line.oldNum ?? line.newNum, lineTypeForLine(line), line.content)}
            title="Add comment">+</button>
          <span class="line-num">{line.oldNum ?? ''}</span>
          <span class="line-num">{line.newNum ?? ''}</span>
          <span class="line-prefix">{line.type === 'added' ? '+' : line.type === 'removed' ? '-' : ' '}</span>
          <span class="line-content">{line.content}</span>
        </div>
        {#if $appState.activeCommentLine &&
          $appState.activeCommentLine.lineNum === (line.oldNum ?? line.newNum) &&
          $appState.activeCommentLine.lineType === lineTypeForLine(line)}
          <InlineComment onSave={handleSaveComment} onCancel={cancelComment} />
        {/if}
        {#each commentsForLine(line.oldNum, 'old') as comment (comment.id)}
          <InlineComment initialText={comment.content} mode="display"
            onSave={(text) => updateCommentText(comment.id, text)} onCancel={() => {}}
            onDelete={() => deleteCommentById(comment.id)} status={commentAnchorState(comment)} />
        {/each}
        {#each commentsForLine(line.newNum, 'new') as comment (comment.id)}
          <InlineComment initialText={comment.content} mode="display"
            onSave={(text) => updateCommentText(comment.id, text)} onCancel={() => {}}
            onDelete={() => deleteCommentById(comment.id)} status={commentAnchorState(comment)} />
        {/each}
      {/each}
      {#if isHunkTruncated(hunkIndex)}
        <div class="truncated-notice">
          <button class="show-more-btn" onclick={() => showRemaining(hunkIndex)}>
            Show remaining lines ({getHunkLines(hunkIndex).length - MAX_LINES_PER_HUNK})
          </button>
        </div>
      {/if}
    {/each}
  {/if}
</div>

<style>
  .unified-diff {
    flex: 1;
    overflow: auto;
    font-family: var(--font-mono);
    font-size: 13px;
    line-height: 1.6;
  }

  .binary-placeholder { display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 48px 20px; color: var(--color-text-muted); }
  .binary-icon { font-size: 36px; }
  .binary-text { color: var(--color-text); font-weight: 600; }
  .binary-path, .binary-size { font: 12px var(--font-mono); }

  .diff-toolbar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 12px;
    background: var(--color-bg);
    border-bottom: 1px solid var(--color-border);
  }

  .expand-btn {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 3px 8px;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    background: var(--color-surface);
    color: var(--color-text-muted);
    font-size: 11px;
    font-weight: 500;
    cursor: pointer;
  }

  .expand-btn:hover {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }

  .hunk-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 12px;
    background: var(--color-primary-50);
    color: var(--color-primary);
    font-size: 12px;
    font-weight: 500;
    border-bottom: 1px solid var(--color-border);
    position: sticky;
    top: 0;
    z-index: 1;
  }

  .hunk-expand {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px;
    border: 1px solid var(--color-primary-light);
    border-radius: 3px;
    background: transparent;
    color: var(--color-primary);
    font-size: 10px;
    font-weight: 500;
    cursor: pointer;
  }

  .hunk-expand:hover {
    background: var(--color-primary-50);
  }

  .diff-line {
    display: flex;
    white-space: pre;
  }

  .add-comment-btn {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
    color: var(--color-text-muted);
    font-size: 12px;
    font-weight: 700;
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    opacity: 0;
    transition: opacity 0.15s;
    flex-shrink: 0;
    margin: 2px 0;
  }

  .diff-line:hover .add-comment-btn { opacity: 1; }

  .line-num {
    width: 50px;
    padding: 0 8px;
    text-align: right;
    color: var(--color-text-light);
    user-select: none;
    flex-shrink: 0;
    border-right: 1px solid var(--color-border);
  }

  .line-prefix {
    width: 20px;
    text-align: center;
    flex-shrink: 0;
    user-select: none;
  }

  .line-content {
    flex: 1;
    padding: 0 8px;
    white-space: pre;
  }

  .line-context { background: var(--color-surface); }
  .line-added { background: var(--color-added-bg); }
  .line-added .line-content, .line-added .line-prefix { color: var(--color-added-text); }
  .line-removed { background: var(--color-removed-bg); }
  .line-removed .line-content, .line-removed .line-prefix { color: var(--color-removed-text); }
</style>
