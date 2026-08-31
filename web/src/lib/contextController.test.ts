import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { ContextController } from './contextController.ts';

test('context controller aborts and rejects stale loads', () => {
  const controller = new ContextController();
  const first = controller.begin();
  const second = controller.begin();
  assert.equal(first.signal.aborted, true);
  assert.equal(controller.succeed(first.generation), false);
  assert.equal(controller.succeed(second.generation), true);
  assert.equal(controller.state, 'ready');
});
