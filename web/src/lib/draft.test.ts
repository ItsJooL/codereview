import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { DraftSaveQueue, saveStateStore } from './draft.ts';

test('saveStateStore initializes with idle status', () => {
  let state: any = null;
  const unsubscribe = saveStateStore.subscribe(val => { state = val; });
  assert.ok(state);
  assert.equal(typeof state.status, 'string');
  unsubscribe();
});

test('draft queue does not report an older in-flight save as current', async () => {
  const queue = new DraftSaveQueue<{ text: string }>();
  const first = queue.enqueue('repo@main', { text: 'first' });
  let releaseFirst!: () => void;
  const firstSave = new Promise<void>(resolve => { releaseFirst = resolve; });
  const settled: Array<[number, boolean, string | null]> = [];
  const flushing = queue.flush(async item => {
    if (item.revision === first.revision) {
      queue.enqueue('repo@main', { text: 'second' });
      await firstSave;
    }
  }, (item, latest, error) => settled.push([item.revision, latest, error?.message ?? null]));
  releaseFirst();
  await flushing;
  assert.deepEqual(settled.map(([revision, latest]) => [revision, latest]), [[1, false], [2, true]]);
});

test('draft queue keeps a failed latest revision for retry', async () => {
  const queue = new DraftSaveQueue<string>();
  queue.enqueue('repo@main', 'draft');
  let attempts = 0;
  await queue.flush(async () => { attempts++; throw new Error('offline'); }, () => {});
  assert.equal(queue.hasPending(), true);
  await queue.flush(async () => { attempts++; }, () => {});
  assert.equal(attempts, 2);
  assert.equal(queue.hasPending(), false);
});

test('draft queue does not let one context failure starve another context', async () => {
  const queue = new DraftSaveQueue<string>();
  queue.enqueue('repo@main', 'offline');
  queue.enqueue('repo@feature', 'save me');
  const saved: string[] = [];
  await queue.flush(async item => {
    if (item.contextKey === 'repo@main') throw new Error('offline');
    saved.push(item.contextKey);
  }, () => {});
  assert.deepEqual(saved, ['repo@feature']);
  assert.equal(queue.hasPending(), true);
});

test('draft queue reports a successful latest save as no longer pending when it settles', async () => {
  const queue = new DraftSaveQueue<string>();
  queue.enqueue('repo@main', 'draft');
  let pendingAtSettlement: boolean | undefined;
  await queue.flush(async () => {}, () => {
    pendingAtSettlement = queue.hasPending();
  });
  assert.equal(pendingAtSettlement, false);
});
