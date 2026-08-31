<script lang="ts">
  import { appState } from '$lib/state';
  import { diffRequestController } from '$lib/contextController';
  import * as api from '$lib/api';
  import { scheduleDraftSave } from '$lib/draft';
  import { addError } from '$lib/errors';

  let hoveredCheckpoint: string | null = null;
  let tooltipPos = { x: 0, y: 0 };
  let trackEl: HTMLElement;
  let canScrollLeft = false;
  let canScrollRight = false;

  function checkScroll() {
    if (!trackEl) return;
    canScrollLeft = trackEl.scrollLeft > 0;
    canScrollRight = trackEl.scrollLeft < trackEl.scrollWidth - trackEl.clientWidth;
  }

  function scrollBy(amount: number) {
    if (trackEl) {
      trackEl.scrollBy({ left: amount, behavior: 'smooth' });
    }
  }

  function handleWheel(e: WheelEvent) {
    if (!trackEl) return;
    if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
      e.preventDefault();
      trackEl.scrollLeft += e.deltaY;
      checkScroll();
    }
  }

  async function selectCheckpoint(sha: string) {
    if (!$appState.checkpointA || ($appState.checkpointA && $appState.checkpointB)) {

      $appState.checkpointA = sha;
      $appState.checkpointB = null;
      $appState.currentDiff = null;
    } else if (!$appState.checkpointB && sha !== $appState.checkpointA) {

      const cpList = $appState.checkpoints.map(c => c.sha);
      const idxA = cpList.indexOf($appState.checkpointA);
      const idxB = cpList.indexOf(sha);

      if (idxB < idxA) {

        $appState.checkpointB = $appState.checkpointA;
        $appState.checkpointA = sha;
      } else {
        $appState.checkpointB = sha;
      }

      if ($appState.selectedFile) {
        await loadDiff();
      }
    }
    scheduleDraftSave();
  }

  async function loadDiff() {
    if (!$appState.selectedFile || !$appState.checkpointA || !$appState.checkpointB) return;
    const request = diffRequestController.begin();
    $appState.loading = true;
    try {
      const diff = await api.fetchDiff(
        $appState.selectedFile,
        $appState.checkpointA,
        $appState.checkpointB,
        $appState.comparisonSnapshotId ?? '',
        undefined,
        { signal: request.signal }
      );

      if (diffRequestController.accepts(request.generation)) {
        $appState.currentDiff = diff;
        diffRequestController.succeed(request.generation);
      }
    } catch (e) {
      console.error('Failed to load diff:', e);
      addError({
        operation: `Load diff for ${$appState.selectedFile}`,
        error: e,
        retry: () => loadDiff(),
      });
    } finally {
      if (diffRequestController.accepts(request.generation)) {
        $appState.loading = false;
      }
    }
  }

  function isPointA(sha: string): boolean {
    return sha === $appState.checkpointA;
  }

  function isPointB(sha: string): boolean {
    return sha === $appState.checkpointB;
  }

  function isPointAB(sha: string): boolean {
    return sha === $appState.checkpointA && sha === $appState.checkpointB;
  }

  function isInActiveRange(sha: string): boolean {
    if (!$appState.checkpointA || !$appState.checkpointB) return false;
    const cpList = $appState.checkpoints.map(c => c.sha);
    const idxA = cpList.indexOf($appState.checkpointA);
    const idxB = cpList.indexOf($appState.checkpointB);
    const idx = cpList.indexOf(sha);
    if (idxA === -1 || idxB === -1 || idx === -1) return false;
    return idx >= Math.min(idxA, idxB) && idx <= Math.max(idxA, idxB);
  }

  function fileTouchesCheckpoint(sha: string): boolean {
    if (!$appState.selectedFile || !$appState.fileTouchMap[sha]) return false;
    return !!$appState.fileTouchMap[sha][$appState.selectedFile];
  }

  function showTooltip(e: MouseEvent, cp: any) {
    hoveredCheckpoint = cp.sha;
    tooltipPos = { x: e.clientX, y: e.clientY - 10 };
  }

  function hideTooltip() {
    hoveredCheckpoint = null;
  }

  function formatTime(dateStr: string): string {
    if (!dateStr || dateStr === '0001-01-01T00:00:00Z') return '';
    try { return new Date(dateStr).toLocaleString(); } catch { return ''; }
  }

  function getCheckpointLabel(cp: any): string {
    let label = `${cp.shortSha}: ${cp.message}`;
    if (isPointA(cp.sha)) label += ' (Point A)';
    if (isPointB(cp.sha)) label += ' (Point B)';
    if (isPointAB(cp.sha)) label += ' (Points A and B)';
    if (fileTouchesCheckpoint(cp.sha)) label += ' - file modified';
    return label;
  }
</script>

<div class="checkpoint-bar" role="toolbar" aria-label="Commit checkpoints">
  {#if $appState.timelineLoading && $appState.checkpoints.length === 0}
    <div class="timeline-loading" role="status">Loading timeline…</div>
  {:else}
  {#if canScrollLeft}
    <button class="scroll-btn left" onclick={() => scrollBy(-200)} aria-label="Scroll left">‹</button>
  {/if}

  <div class="track-container" bind:this={trackEl} onscroll={checkScroll} onwheel={handleWheel} role="group" aria-label="Commit timeline">
    <div class="track-line" aria-hidden="true"></div>
    <div class="track">
      {#each $appState.checkpoints as cp, i (cp.sha)}
        <button
          class="checkpoint-node"
          class:point-a={isPointA(cp.sha)}
          class:point-b={isPointB(cp.sha)}
          class:point-ab={isPointAB(cp.sha)}
          class:in-range={isInActiveRange(cp.sha) && !isPointA(cp.sha) && !isPointB(cp.sha) && !isPointAB(cp.sha)}
          class:latest={cp.isLatest}
          class:has-touch={fileTouchesCheckpoint(cp.sha)}
          onclick={() => selectCheckpoint(cp.sha)}
          onmouseenter={(e) => showTooltip(e, cp)}
          onmouseleave={hideTooltip}
          aria-label={getCheckpointLabel(cp)}
          aria-pressed={isPointA(cp.sha) || isPointB(cp.sha) || isPointAB(cp.sha)}
        >
          <span class="node-dot" aria-hidden="true">
            {#if fileTouchesCheckpoint(cp.sha) && !cp.isLatest}
              <span class="touch-indicator"></span>
            {/if}
          </span>
          <span class="node-label">{cp.shortSha}</span>
          {#if isPointAB(cp.sha)}
            <span class="point-label ab-label">A·B</span>
          {:else if isPointA(cp.sha)}
            <span class="point-label a-label">A</span>
          {:else if isPointB(cp.sha)}
            <span class="point-label b-label">B</span>
          {/if}
        </button>
      {/each}
    </div>
  </div>

  {#if canScrollRight}
    <button class="scroll-btn right" onclick={() => scrollBy(200)} aria-label="Scroll right">›</button>
  {/if}

  {#if $appState.checkpointA && !$appState.checkpointB}
    <div class="selection-hint" role="status">Click another checkpoint to set point B</div>
  {/if}
  {/if}
</div>

{#if hoveredCheckpoint}
  {@const cp = $appState.checkpoints.find(c => c.sha === hoveredCheckpoint)}
  {#if cp}
    <div class="tooltip" role="tooltip" style="left: {tooltipPos.x}px; top: {tooltipPos.y}px;">
      <div class="tooltip-sha">{cp.shortSha}</div>
      <div class="tooltip-message">{cp.message}</div>
      {#if cp.author}<div class="tooltip-author">{cp.author}</div>{/if}
      {#if cp.date && cp.date !== '0001-01-01T00:00:00Z'}
        <div class="tooltip-date">{formatTime(cp.date)}</div>
      {/if}
    </div>
  {/if}
{/if}

<style>
  .checkpoint-bar {
    padding: 10px 0;
    border-bottom: 1px solid var(--color-border);
    background: var(--color-surface);
    position: relative;
    display: flex;
    align-items: center;
  }

  .timeline-loading {
    width: 100%;
    padding: 4px 16px;
    color: var(--color-text-muted);
    font-size: 12px;
  }

  .scroll-btn {
    flex-shrink: 0;
    width: 28px;
    height: 28px;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
    color: var(--color-text-muted);
    font-size: 16px;
    cursor: pointer;
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 2;
    border-radius: 50%;
  }

  .scroll-btn:hover,
  .scroll-btn:focus-visible {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }

  .scroll-btn.left { margin-left: 4px; }
  .scroll-btn.right { margin-right: 4px; }

  .track-container {
    flex: 1;
    overflow-x: auto;
    overflow-y: hidden;
    position: relative;
    padding: 8px 16px;
    scrollbar-width: none;
    -ms-overflow-style: none;
  }

  .track-container::-webkit-scrollbar {
    display: none;
  }

  .track-line {
    position: absolute;
    top: 50%;
    left: 16px;
    right: 16px;
    height: 2px;
    background: var(--color-border-strong);
    transform: translateY(-50%);
    z-index: 0;
    margin-top: -8px;
  }

  .track {
    display: flex;
    align-items: center;
    position: relative;
    z-index: 1;
    gap: 0;
    min-width: min-content;
  }

  .checkpoint-node {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    background: none;
    border: none;
    cursor: pointer;
    padding: 4px 6px;
    position: relative;
    flex-shrink: 0;
  }

  .node-dot {
    width: 14px;
    height: 14px;
    border-radius: 50%;
    background: var(--color-surface);
    border: 2px solid var(--color-border-strong);
    transition: background-color 0.15s, border-color 0.15s, box-shadow 0.15s, transform 0.15s;
    position: relative;
    z-index: 1;
  }

  .checkpoint-node:hover .node-dot,
  .checkpoint-node:focus-visible .node-dot {
    border-color: var(--color-primary-light);
    transform: scale(1.1);
  }

  .checkpoint-node.point-a .node-dot {
    background: var(--color-primary);
    border-color: var(--color-primary);
    box-shadow: 0 0 0 2px var(--color-primary-100);
  }

  .checkpoint-node.point-b .node-dot {
    background: var(--color-approved);
    border-color: var(--color-approved);
    box-shadow: 0 0 0 2px rgba(22, 163, 74, 0.2);
  }

  .checkpoint-node.point-ab .node-dot {
    background: linear-gradient(135deg, var(--color-primary) 50%, var(--color-approved) 50%);
    border-color: var(--color-primary);
    box-shadow: 0 0 0 2px var(--color-primary-100);
  }

  .checkpoint-node.in-range .node-dot {
    background: var(--color-primary-100);
    border-color: var(--color-primary-light);
  }

  .checkpoint-node.latest .node-dot {
    width: 16px;
    height: 16px;
    border-radius: 4px;
  }

  .checkpoint-node.has-touch .node-dot {
    border-color: var(--color-updated);
  }

  .touch-indicator {
    position: absolute;
    top: -4px;
    right: -4px;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--color-updated);
    border: 2px solid var(--color-surface);
    z-index: 2;
  }

  .node-label {
    font-size: 12px;
    font-family: var(--font-mono);
    color: var(--color-text-light);
    white-space: nowrap;
  }

  .checkpoint-node.point-a .node-label,
  .checkpoint-node.point-b .node-label,
  .checkpoint-node.point-ab .node-label {
    color: var(--color-primary);
    font-weight: 600;
  }

  .point-label {
    font-size: 11px;
    font-weight: 700;
    padding: 0 3px;
    border-radius: 2px;
    position: absolute;
    top: -4px;
    right: -4px;
    line-height: 1.2;
  }

  .a-label { background: var(--color-primary); color: white; }
  .b-label { background: var(--color-approved); color: white; }
  .ab-label { background: var(--color-primary); color: white; }

  .selection-hint {
    font-size: 13px;
    color: var(--color-text-muted);
    padding: 0 12px;
    white-space: nowrap;
  }

  .tooltip {
    position: fixed;
    transform: translate(-50%, -100%);
    background: var(--color-text);
    color: white;
    padding: 8px 12px;
    border-radius: var(--color-radius);
    font-size: 12px;
    z-index: 1000;
    pointer-events: none;
    box-shadow: var(--shadow-lg);
    max-width: 300px;
  }

  .tooltip-sha {
    font-family: var(--font-mono);
    font-weight: 600;
    margin-bottom: 2px;
  }

  .tooltip-message {
    opacity: 0.9;
    word-break: break-word;
  }

  .tooltip-author, .tooltip-date {
    opacity: 0.7;
    font-size: 11px;
    margin-top: 2px;
  }
</style>
