<script lang="ts">
  import { onDestroy } from 'svelte';
  import * as api from '$lib/api';
  import { appState } from '$lib/state';

  interface Props {
    filePath?: string;
    size?: number;
  }

  let { filePath = '', size = 0 }: Props = $props();

  let preview = $state<api.BinaryPreview | null>(null);
  let error = $state('');
  let loading = $state(false);
  let request = 0;
  let abortController: AbortController | null = null;
  let sanitizedSvg = $state('');
  let loadedPath = $state('');
  let loadedSnapshot = $state('');

  const svgConfig = {
    USE_PROFILES: { svg: true, svgFilters: true },
    ALLOWED_TAGS: ['svg', 'g', 'path', 'line', 'polyline', 'polygon', 'rect', 'circle', 'ellipse', 'text', 'tspan', 'defs', 'marker', 'use', 'clippath', 'mask', 'pattern', 'lineargradient', 'radialgradient', 'stop', 'title', 'desc'],
    ALLOWED_ATTR: ['viewBox', 'xmlns', 'fill', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin', 'd', 'x', 'y', 'x1', 'x2', 'y1', 'y2', 'cx', 'cy', 'r', 'rx', 'ry', 'width', 'height', 'points', 'transform', 'marker-end'],
  };

  function formatBytes(bytes: number): string {
    if (!bytes) return '0 B';
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  }

  async function load(path: string, snapshotId = $appState.comparisonSnapshotId ?? '') {
    const current = ++request;
    abortController?.abort();
    abortController = new AbortController();
    loading = true;
    preview = null;
    sanitizedSvg = '';
    error = '';
    if (!path) {
      loading = false;
      return;
    }
    try {
      const loaded = await api.fetchBinaryPreview(path, snapshotId, { signal: abortController.signal });
      if (current !== request) return;
      preview = loaded;
      if (loaded.mime === 'image/svg+xml') {
        const purifier = (await import('dompurify')).default;
        const decoded = globalThis.atob(loaded.data);
        sanitizedSvg = purifier.sanitize(decoded, svgConfig) as string;
      }
    } catch (e) {
      if (current === request) {
        error = e instanceof Error ? e.message : 'Preview unavailable';
      }
    } finally {
      if (current === request) {
        loading = false;
      }
    }
  }

  $effect(() => {
    const snapshotId = $appState.comparisonSnapshotId ?? '';
    if (!filePath) {
      loadedPath = '';
      loadedSnapshot = '';
      void load('', snapshotId);
    } else if (filePath !== loadedPath || snapshotId !== loadedSnapshot) {
      loadedPath = filePath;
      loadedSnapshot = snapshotId;
      void load(filePath, snapshotId);
    }
  });

  onDestroy(() => abortController?.abort());
</script>

<div class="binary-preview" aria-label="Binary file preview">
  {#if preview && preview.mime !== 'image/svg+xml'}
    <img src={`data:${preview.mime};base64,${preview.data}`} alt={`Preview of ${filePath}`} />
  {:else if preview && sanitizedSvg}
    <div class="svg-preview">{@html sanitizedSvg}</div>
  {:else if loading}
    <div class="binary-text">Loading preview…</div>
  {:else if error}
    <div class="binary-text">Binary file preview unavailable</div>
    <div class="binary-detail">{error}</div>
    <button type="button" class="retry-btn" onclick={() => load(filePath, $appState.comparisonSnapshotId ?? '')}>Retry</button>
  {:else}
    <div class="binary-text">Binary file preview</div>
  {/if}
  <div class="binary-path">{filePath}</div>
  <div class="binary-size">{size ? `${formatBytes(size)} (${size.toLocaleString()} bytes)` : 'Binary file'}</div>
</div>

<style>
  .binary-preview {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    padding: 40px 20px;
    color: var(--color-text-muted);
    min-height: 240px;
  }

  .binary-preview img {
    max-width: min(90%, 900px);
    max-height: 65vh;
    object-fit: contain;
    border: 1px solid var(--color-border);
    border-radius: 4px;
    background: var(--color-preview-bg);
    box-shadow: 0 2px 8px rgba(0, 0, 0, 0.08);
  }

  .svg-preview {
    max-width: min(90%, 900px);
    max-height: 65vh;
    overflow: auto;
    border: 1px solid var(--color-border);
    border-radius: 4px;
    padding: 12px;
    background: var(--color-preview-bg);
    box-shadow: 0 2px 8px rgba(0, 0, 0, 0.08);
  }

  .svg-preview :global(svg) {
    max-width: 100%;
    height: auto;
  }

  .binary-text {
    color: var(--color-text);
    font-weight: 600;
    font-size: 14px;
  }

  .binary-detail {
    font: 12px var(--font-mono);
    color: var(--color-text-muted);
    word-break: break-all;
    max-width: 480px;
    text-align: center;
  }

  .retry-btn {
    padding: 4px 12px;
    font-size: 12px;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    background: var(--color-surface);
    color: var(--color-text);
    cursor: pointer;
  }

  .retry-btn:hover {
    background: var(--color-surface-hover);
  }

  .binary-path {
    font: 12px var(--font-mono);
    color: var(--color-text-muted);
    word-break: break-all;
  }

  .binary-size {
    font: 11px var(--font-mono);
    color: var(--color-text-muted);
  }
</style>
