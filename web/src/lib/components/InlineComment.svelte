<script lang="ts">
  import { Check, X, Edit3, Trash2 } from 'lucide-svelte';

  export let onSave: (text: string) => void;
  export let onCancel: () => void;
  export let onDelete: (() => void) | null = null;
  export let initialText: string = '';
  export let mode: 'new' | 'display' | 'edit' = initialText ? 'display' : 'new';
  export let status: 'open' | 'resolved-manual' | 'resolved-auto' | 'stale-anchor' = 'open';

  let text = initialText;
  let editText = initialText;

  $: editText = initialText;

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      handleSave();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      handleCancel();
    }
  }

  function handleSave() {
    const trimmed = (mode === 'edit' ? editText : text).trim();
    if (trimmed) {
      onSave(trimmed);
      if (mode === 'new') {
        text = '';
      }

      mode = 'display';
    }
  }

  function handleCancel() {
    if (mode === 'new') {
      text = '';
      onCancel();
    } else {

      editText = initialText;
      mode = 'display';
    }
  }

  function startEdit() {
    editText = initialText;
    mode = 'edit';
  }

  function handleDelete() {
    if (onDelete) onDelete();
  }
</script>

<div class="inline-comment" class:saved={mode === 'display'} role="note" aria-label={mode === 'display' ? 'Comment' : 'Add comment'}>
  {#if mode === 'new'}
    <label for="comment-textarea-new" class="sr-only">Add a comment</label>
    <textarea
      id="comment-textarea-new"
      bind:value={text}
      on:keydown={handleKeydown}
      placeholder="Add a comment… (⌘+Enter to save)"
      rows="2"
    ></textarea>
    <div class="actions">
      <button class="btn-cancel" on:click={handleCancel}>
        <X size={12} /> Cancel
      </button>
      <button class="btn-save" on:click={handleSave} disabled={!text.trim()}>
        <Check size={12} /> Save
      </button>
    </div>
  {:else if mode === 'edit'}
    <label for="comment-textarea-edit" class="sr-only">Edit comment</label>
    <textarea
      id="comment-textarea-edit"
      bind:value={editText}
      on:keydown={handleKeydown}
      placeholder="Edit comment… (⌘+Enter to save)"
      rows="2"
    ></textarea>
    <div class="actions">
      <button class="btn-cancel" on:click={handleCancel}>
        <X size={12} /> Cancel
      </button>
      <button class="btn-save" on:click={handleSave} disabled={!editText.trim()}>
        <Check size={12} /> Save
      </button>
    </div>
  {:else}
    <div class="comment-display">
      <div class="comment-content">
        {#if status !== 'open'}
          <span class:stale={status === 'stale-anchor'} class="comment-status">
            {status === 'stale-anchor' ? 'Stale anchor' : status === 'resolved-auto' ? 'Auto-resolved' : 'Resolved'}
          </span>
        {/if}
        <div class="comment-text">{initialText}</div>
      </div>
      <div class="comment-actions">
        <button class="btn-icon" on:click={startEdit} aria-label="Edit comment" title="Edit comment">
          <Edit3 size={12} />
        </button>
        {#if onDelete}
          <button class="btn-icon btn-danger" on:click={handleDelete} aria-label="Delete comment" title="Delete comment">
            <Trash2 size={12} />
          </button>
        {/if}
      </div>
    </div>
  {/if}
</div>

<style>
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }

  .inline-comment {
    padding: 8px 12px;
    background: var(--color-surface);
    border: 1px solid var(--color-primary-light);
    border-radius: var(--color-radius);
    margin: 2px 0;
    box-shadow: var(--shadow-sm);
  }

  .inline-comment.saved {
    background: var(--color-primary-50);
    border-color: var(--color-primary-100);
  }

  textarea {
    width: 100%;
    border: 1px solid var(--color-border);
    border-radius: var(--color-radius);
    padding: 6px 8px;
    font-family: var(--font-sans);
    font-size: 13px;
    resize: vertical;
    min-height: 40px;
  }

  textarea:focus {
    outline: none;
    border-color: var(--color-primary-light);
    box-shadow: 0 0 0 2px var(--color-primary-100);
  }

  .actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
    margin-top: 6px;
  }

  .btn-cancel, .btn-save {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 4px 12px;
    border-radius: var(--color-radius);
    font-size: 12px;
    font-weight: 500;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
    color: var(--color-text);
    cursor: pointer;
  }

  .btn-cancel:hover,
  .btn-cancel:focus-visible {
    background: var(--color-surface-hover);
  }

  .btn-save {
    background: var(--color-primary);
    color: white;
    border-color: var(--color-primary);
  }

  .btn-save:hover,
  .btn-save:focus-visible {
    background: var(--color-primary-dark);
  }

  .btn-save:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .comment-display {
    display: flex;
    align-items: flex-start;
    gap: 8px;
  }

  .comment-text {
    font-size: 13px;
    line-height: 1.4;
    color: var(--color-text);
    white-space: pre-wrap;
  }

  .comment-content {
    flex: 1;
    min-width: 0;
  }

  .comment-status {
    display: inline-block;
    margin-bottom: 4px;
    padding: 1px 5px;
    border-radius: 3px;
    background: var(--color-added-bg);
    color: var(--color-approved);
    font-size: 11px;
    font-weight: 600;
  }

  .comment-status.stale {
    background: var(--color-removed-bg);
    color: var(--color-needs-change);
  }

  .comment-actions {
    display: flex;
    gap: 2px;
    flex-shrink: 0;
    opacity: 0;
    transition: opacity 0.15s;
  }

  .inline-comment:hover .comment-actions,
  .inline-comment:focus-within .comment-actions {
    opacity: 1;
  }

  @media (hover: none) {
    .comment-actions { opacity: 1; }
  }

  .btn-icon {
    padding: 4px;
    border: 1px solid transparent;
    background: none;
    color: var(--color-text-muted);
    cursor: pointer;
    border-radius: 3px;
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .btn-icon:hover,
  .btn-icon:focus-visible {
    color: var(--color-primary);
    background: var(--color-primary-50);
    border-color: var(--color-primary-100);
  }

  .btn-icon.btn-danger:hover,
  .btn-icon.btn-danger:focus-visible {
    color: var(--color-needs-change);
    background: var(--color-removed-bg);
    border-color: var(--color-removed-line);
  }
</style>
