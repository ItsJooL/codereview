import { get, writable } from 'svelte/store';
// @ts-expect-error
import { appState } from './state.ts';
// @ts-expect-error
import * as api from './api.ts';
// @ts-expect-error
import { reviewedFilesForViewedKeys } from './draftState.ts';
import type { ReviewDraft } from './types';

export type SaveStatus = 'idle' | 'saving' | 'saved' | 'error';

export interface SaveState {
  status: SaveStatus;
  lastSavedAt: Date | null;
  error: string | null;
  pending: boolean;
  contextKey: string | null;
  revision: number;
}

export interface QueuedDraft<T> { contextKey: string; revision: number; snapshot: T; }

export class DraftSaveQueue<T> {
  private nextRevision = 0;
  private queued = new Map<string, QueuedDraft<T>>();
  private current: QueuedDraft<T> | null = null;
  private draining: Promise<void> | null = null;

  enqueue(contextKey: string, snapshot: T): QueuedDraft<T> {
    const item = { contextKey, revision: ++this.nextRevision, snapshot };
    this.queued.set(contextKey, item);
    return item;
  }
  hasPending(): boolean { return this.current !== null || this.queued.size > 0; }
  async flush(save: (item: QueuedDraft<T>) => Promise<void>, onSettled: (item: QueuedDraft<T>, latest: boolean, error: Error | null) => void): Promise<void> {
    if (this.draining) return this.draining;
    this.draining = (async () => {
      const failedRevisions = new Set<number>();
      while (this.queued.size > 0) {
        const item = [...this.queued.values()]
          .filter(candidate => !failedRevisions.has(candidate.revision))
          .sort((a, b) => a.revision - b.revision)[0];

        if (!item) break;
        this.queued.delete(item.contextKey);
        this.current = item;
        try {
          await save(item);
          this.current = null;
          onSettled(item, !this.queued.has(item.contextKey), null);
        } catch (cause) {
          const error = cause instanceof Error ? cause : new Error(String(cause));
          const latest = !this.queued.has(item.contextKey);
          if (latest) this.queued.set(item.contextKey, item);
          failedRevisions.add(item.revision);
          this.current = null;
          onSettled(item, latest, error);
        } finally { this.current = null; }
      }
    })().finally(() => { this.draining = null; });
    return this.draining;
  }
}

export const saveStateStore = writable<SaveState>({
  status: 'idle', lastSavedAt: null, error: null, pending: false, contextKey: null, revision: 0,
});

const draftQueue = new DraftSaveQueue<{ draft: ReviewDraft; csrfToken: string }>();
let debounceTimer: ReturnType<typeof setTimeout> | undefined;

function snapshotDraft(): { contextKey: string; snapshot: { draft: ReviewDraft; csrfToken: string } } | null {
  const state = get(appState);
  if (!state.activeContextKey) return null;
  return { contextKey: state.activeContextKey, snapshot: { csrfToken: state.csrfToken, draft: {
		contextKey: state.activeContextKey, snapshotId: state.comparisonSnapshotId ?? undefined,
		verdict: state.verdict ?? undefined, summary: state.summary,
    checkpointA: state.checkpointA ?? undefined, checkpointB: state.checkpointB ?? undefined,
    reviewed: reviewedFilesForViewedKeys(state.files, state.viewedFileKeys, state.checkpointB), comments: state.comments,
    disableAutoResolve: state.disableAutoResolve,
  } } };
}

export async function flushSave(): Promise<void> {
  if (debounceTimer) { clearTimeout(debounceTimer); debounceTimer = undefined; }
  await draftQueue.flush(async (item) => {
    saveStateStore.update(s => ({ ...s, status: 'saving', pending: true, error: null, contextKey: item.contextKey, revision: item.revision }));
    await api.saveDraft({ ...item.snapshot.draft, revision: item.revision }, item.snapshot.csrfToken);
  }, (item, latest, error) => {
    if (!latest) return;
    if (error) {
      const currentContext = get(appState).activeContextKey;
      const staleContext = error instanceof api.APIError && (error.code === 'stale_context' || error.code === 'stale_snapshot');

      if (staleContext && currentContext !== item.contextKey) {
        saveStateStore.update(s => ({ ...s, status: draftQueue.hasPending() ? 'saving' : 'idle', error: null, pending: draftQueue.hasPending(), contextKey: currentContext, revision: item.revision }));
      } else {
        saveStateStore.update(s => ({ ...s, status: 'error', error: error.message, pending: draftQueue.hasPending(), contextKey: item.contextKey, revision: item.revision }));
      }
      return;
    }
    saveStateStore.set({ status: 'saved', lastSavedAt: new Date(), error: null, pending: draftQueue.hasPending(), contextKey: item.contextKey, revision: item.revision });
  });
}

export function scheduleDraftSave(immediate = false): void {
  if (typeof window === 'undefined') return;
  const snapshot = snapshotDraft();
  if (!snapshot) return;
  const item = draftQueue.enqueue(snapshot.contextKey, snapshot.snapshot);
  saveStateStore.update(s => ({ ...s, pending: true, contextKey: item.contextKey, revision: item.revision }));
  if (debounceTimer) clearTimeout(debounceTimer);
  if (immediate) {
    debounceTimer = undefined;
    void flushSave();
    return;
  }
  debounceTimer = setTimeout(() => { void flushSave(); }, 350);
}
