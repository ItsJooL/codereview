import assert from 'node:assert/strict';
import test from 'node:test';
// @ts-expect-error
import { addError, dismissError, clearErrors, errorStore } from './errors.ts';

test('addError records errors and dismissError removes them', () => {
  clearErrors();
  let errors: any[] = [];
  const unsubscribe = errorStore.subscribe(val => { errors = val; });

  const id = addError({ operation: 'Fetch diff', message: 'Network failure' });
  assert.equal(errors.length, 1);
  assert.equal(errors[0].id, id);
  assert.equal(errors[0].operation, 'Fetch diff');
  assert.equal(errors[0].message, 'Network failure');

  dismissError(id);
  assert.equal(errors.length, 0);

  unsubscribe();
});
