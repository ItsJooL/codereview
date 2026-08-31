<script lang="ts">
  import { saveStateStore, flushSave } from '$lib/draft';
  import { Check, Loader2, AlertCircle, RotateCcw } from 'lucide-svelte';

  function formatTime(date: Date): string {
    const hours = date.getHours().toString().padStart(2, '0');
    const minutes = date.getMinutes().toString().padStart(2, '0');
    return `${hours}:${minutes}`;
  }
</script>

<div class="save-status" role="status" aria-live="polite">
  {#if $saveStateStore.status === 'saving' || $saveStateStore.pending}
    <span class="status saving">
      <Loader2 size={12} class="spinner" /> Saving…
    </span>
  {:else if $saveStateStore.status === 'saved' && $saveStateStore.lastSavedAt}
    <span class="status saved" title="Saved at {formatTime($saveStateStore.lastSavedAt)}">
      <Check size={12} /> Saved {formatTime($saveStateStore.lastSavedAt)}
    </span>
  {:else if $saveStateStore.status === 'error'}
    <span class="status error" title={$saveStateStore.error ?? 'Save failed'}>
      <AlertCircle size={12} /> Save failed
      <button type="button" class="retry-save-btn" onclick={() => flushSave()} title="Retry save">
        <RotateCcw size={11} />
      </button>
    </span>
  {/if}
</div>

<style>
  .save-status {
    display: flex;
    align-items: center;
    font-size: 11px;
    padding: 0 4px;
  }
  .status {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px;
    border-radius: var(--color-radius);
    font-size: 11px;
    font-weight: 500;
  }
  .status.saving {
    color: var(--color-primary-light);
    opacity: 0.8;
  }
  .status.saved {
    color: var(--color-approved);
    opacity: 0.9;
  }
  .status.error {
    color: var(--color-needs-change);
    background: var(--color-removed-bg);
  }
  .retry-save-btn {
    background: none;
    border: none;
    color: inherit;
    cursor: pointer;
    padding: 1px 2px;
    display: flex;
    align-items: center;
  }
  :global(.spinner) {
    animation: spin 1s linear infinite;
  }
  @keyframes spin {
    from { transform: rotate(0deg); }
    to { transform: rotate(360deg); }
  }
</style>
