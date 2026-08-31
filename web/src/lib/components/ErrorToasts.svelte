<script lang="ts">
  import { errorStore, dismissError } from '$lib/errors';
  import { AlertCircle, X, RotateCcw } from 'lucide-svelte';

  async function handleRetry(err: { id: string; retry?: () => Promise<void> | void }) {
    if (!err.retry) return;
    const retryFn = err.retry;
    dismissError(err.id);
    await Promise.resolve(retryFn()).catch(() => undefined);
  }
</script>

{#if $errorStore.length > 0}
  <div class="toast-container" role="region" aria-label="Error notifications">
    {#each $errorStore as err (err.id)}
      <div class="toast error-toast" role="alert">
        <div class="toast-icon">
          <AlertCircle size={16} />
        </div>
        <div class="toast-content">
          <div class="toast-op">{err.operation}</div>
          <div class="toast-msg">{err.message}</div>
        </div>
        <div class="toast-actions">
          {#if err.retry}
            <button class="toast-btn retry-btn" onclick={() => handleRetry(err)} aria-label="Retry {err.operation}">
              <RotateCcw size={12} /> Retry
            </button>
          {/if}
          <button class="toast-btn dismiss-btn" onclick={() => dismissError(err.id)} aria-label="Dismiss error">
            <X size={14} />
          </button>
        </div>
      </div>
    {/each}
  </div>
{/if}

<style>
  .toast-container {
    position: fixed;
    bottom: 20px;
    right: 20px;
    z-index: 1000;
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 420px;
    pointer-events: none;
  }
  .toast {
    pointer-events: auto;
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 12px 14px;
    border-radius: var(--color-radius);
    background: var(--color-surface);
    border: 1px solid var(--color-needs-change);
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.15);
    font-size: 13px;
    animation: slideIn 0.2s ease-out;
  }
  @keyframes slideIn {
    from { transform: translateY(10px); opacity: 0; }
    to { transform: translateY(0); opacity: 1; }
  }
  .toast-icon {
    color: var(--color-needs-change);
    flex-shrink: 0;
    margin-top: 1px;
  }
  .toast-content {
    flex: 1;
    min-width: 0;
  }
  .toast-op {
    font-weight: 600;
    color: var(--color-text);
    margin-bottom: 2px;
  }
  .toast-msg {
    color: var(--color-text-muted);
    font-size: 12px;
    word-break: break-word;
    font-family: var(--font-mono);
  }
  .toast-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }
  .toast-btn {
    background: none;
    border: 1px solid var(--color-border);
    border-radius: 3px;
    cursor: pointer;
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 3px 6px;
    color: var(--color-text-muted);
    font-size: 11px;
  }
  .toast-btn:hover, .toast-btn:focus-visible {
    color: var(--color-text);
    background: var(--color-surface-hover);
  }
  .retry-btn {
    border-color: var(--color-needs-change);
    color: var(--color-needs-change);
    font-weight: 500;
  }
  .retry-btn:hover {
    background: var(--color-removed-bg);
  }
</style>
