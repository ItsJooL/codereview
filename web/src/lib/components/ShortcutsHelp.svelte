<script lang="ts">
  import { tick } from 'svelte';
  import { X, Keyboard } from 'lucide-svelte';

  interface Props {
    open?: boolean;
    onclose?: () => void;
  }

  let { open = false, onclose }: Props = $props();
  let dialog = $state<HTMLElement | null>(null);
  let returnFocus = $state<HTMLElement | null>(null);

  const shortcuts = [
    { key: '?', description: 'Toggle this keyboard shortcuts dialog' },
    { key: 'Cmd/Ctrl + Shift + S', description: 'Switch to Split diff view' },
    { key: 'Cmd/Ctrl + Shift + U', description: 'Switch to Unified diff view' },
    { key: 'Cmd/Ctrl + Shift + R', description: 'Toggle review drawer' },
    { key: 'Escape', description: 'Close dialogs, comments, or drawer' },
  ];

  function handleDialogKeydown(event: KeyboardEvent) {
    if (event.key === 'Escape') {
      event.preventDefault();
      onclose?.();
      return;
    }
    if (event.key !== 'Tab' || !dialog) return;
    const focusable = [...dialog.querySelectorAll<HTMLElement>('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])')]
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

  $effect(() => {
    if (open) {
      returnFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      void tick().then(() => dialog?.querySelector<HTMLElement>('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])')?.focus());
    } else if (returnFocus) {
      const target = returnFocus;
      returnFocus = null;
      void tick().then(() => target.focus());
    }
  });
</script>

{#if open}
  <div class="modal-backdrop" onclick={onclose} onkeydown={(e) => { if (e.key === 'Escape') onclose?.(); }} role="presentation">
    <div class="shortcuts-modal" bind:this={dialog} role="dialog" tabindex="-1" aria-modal="true" aria-label="Keyboard shortcuts" onclick={(e) => e.stopPropagation()} onkeydown={handleDialogKeydown}>
      <div class="modal-header">
        <div class="modal-title">
          <Keyboard size={18} />
          <span>Keyboard Shortcuts</span>
        </div>
        <button type="button" class="close-btn" onclick={onclose} aria-label="Close shortcuts dialog">
          <X size={16} />
        </button>
      </div>
      <div class="modal-body">
        <table class="shortcuts-table">
          <thead>
            <tr>
              <th>Shortcut</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {#each shortcuts as s (s.key)}
              <tr>
                <td><kbd>{s.key}</kbd></td>
                <td>{s.description}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  </div>
{/if}

<style>
  .modal-backdrop {
    position: fixed;
    top: 0;
    left: 0;
    right: 0;
    bottom: 0;
    background: rgba(0, 0, 0, 0.5);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 1000;
  }

  .shortcuts-modal {
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: 8px;
    box-shadow: 0 8px 30px rgba(0, 0, 0, 0.2);
    width: 480px;
    max-width: 90vw;
    overflow: hidden;
  }

  .modal-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 14px 18px;
    border-bottom: 1px solid var(--color-border);
  }

  .modal-title {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 600;
    font-size: 15px;
    color: var(--color-text);
  }

  .close-btn {
    background: none;
    border: none;
    color: var(--color-text-muted);
    cursor: pointer;
    padding: 4px;
    border-radius: 4px;
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .close-btn:hover {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }

  .modal-body {
    padding: 16px 18px;
  }

  .shortcuts-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 13px;
  }

  .shortcuts-table th {
    text-align: left;
    padding: 6px 8px;
    color: var(--color-text-muted);
    font-size: 11px;
    text-transform: uppercase;
    border-bottom: 1px solid var(--color-border);
  }

  .shortcuts-table td {
    padding: 8px;
    border-bottom: 1px solid var(--color-border);
    color: var(--color-text);
  }

  .shortcuts-table tr:last-child td {
    border-bottom: none;
  }

  kbd {
    display: inline-block;
    padding: 2px 6px;
    font-family: var(--font-mono);
    font-size: 11px;
    font-weight: 500;
    background: var(--color-bg);
    border: 1px solid var(--color-border);
    border-radius: 4px;
    box-shadow: 0 1px 1px rgba(0, 0, 0, 0.05);
  }
</style>
