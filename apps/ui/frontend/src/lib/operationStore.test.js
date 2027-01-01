import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  activeOperation,
  createOperationStore,
  isOtherOperationActive,
} from './operationStore.js';

describe('isOtherOperationActive', () => {
  it('returns false when idle or owned by the same operation', () => {
    assert.equal(isOtherOperationActive(null, 'parse'), false);
    assert.equal(isOtherOperationActive('parse', 'parse'), false);
  });

  it('returns true when a different operation holds the lock', () => {
    assert.equal(isOtherOperationActive('backup', 'parse'), true);
    assert.equal(isOtherOperationActive('parse', 'restore'), true);
  });
});

describe('createOperationStore', () => {
  it('starts idle and notifies subscribers immediately and on transitions', () => {
    const store = createOperationStore();
    const seenA = [];
    const seenB = [];
    const unsubA = store.subscribe((value) => seenA.push(value));
    const unsubB = store.subscribe((value) => seenB.push(value));

    assert.deepEqual(seenA, [null]);
    assert.deepEqual(seenB, [null]);

    assert.equal(store.tryStart('parse'), true);
    assert.deepEqual(seenA, [null, 'parse']);
    assert.deepEqual(seenB, [null, 'parse']);

    unsubA();
    assert.equal(store.finish('parse'), true);
    assert.deepEqual(seenA, [null, 'parse']);
    assert.deepEqual(seenB, [null, 'parse', null]);

    unsubB();
  });

  it('synchronously rejects concurrent, duplicate, or invalid tryStart calls', () => {
    const store = createOperationStore();
    const seen = [];
    const unsub = store.subscribe((value) => seen.push(value));

    assert.equal(store.tryStart(''), false);
    assert.equal(store.tryStart('   '), false);
    assert.equal(store.tryStart(null), false);
    assert.deepEqual(seen, [null]);

    assert.equal(store.tryStart('parse'), true);
    assert.equal(store.tryStart('backup'), false);
    assert.equal(store.tryStart('parse'), false);
    assert.deepEqual(seen, [null, 'parse']);

    unsub();
  });

  it('only releases the lock when finish is called by the current owner', () => {
    const store = createOperationStore();
    const seen = [];
    const unsub = store.subscribe((value) => seen.push(value));

    assert.equal(store.finish('parse'), false);
    assert.equal(store.tryStart('parse'), true);
    assert.equal(store.finish('backup'), false);
    assert.deepEqual(seen, [null, 'parse']);

    assert.equal(store.finish('parse'), true);
    assert.equal(store.finish('parse'), false);
    assert.deepEqual(seen, [null, 'parse', null]);

    assert.equal(store.tryStart('restore'), true);
    assert.deepEqual(seen, [null, 'parse', null, 'restore']);
    unsub();
  });

  it('exports a singleton activeOperation store', () => {
    let observed = 'unset';
    const unsub = activeOperation.subscribe((v) => {
      observed = v;
    });
    assert.equal(observed, null);
    unsub();
  });
});
