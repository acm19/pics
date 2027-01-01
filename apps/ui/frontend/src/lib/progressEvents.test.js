import test from 'node:test';
import assert from 'node:assert/strict';
import { extractProgressData, subscribeProgress } from './progressEvents.js';

test('extractProgressData returns payload only for non-null plain object event.data', () => {
  const payload = { stage: 'processing', current: 2, total: 5, message: 'Organising', file: 'IMG_0001.jpg' };
  assert.deepEqual(extractProgressData({ name: 'progress', data: payload }), payload);
  assert.equal(extractProgressData({ name: 'progress', data: null }), null);
  assert.equal(extractProgressData({ name: 'progress', data: undefined }), null);
  assert.equal(extractProgressData({ name: 'progress', data: 'text' }), null);
  assert.equal(extractProgressData({ name: 'progress', data: 42 }), null);
  assert.equal(extractProgressData({ name: 'progress', data: true }), null);
  assert.equal(extractProgressData({ name: 'progress', data: [] }), null);
  assert.equal(extractProgressData({ name: 'progress', data: ['a'] }), null);
  assert.equal(extractProgressData({ name: 'progress' }), null);
  assert.equal(extractProgressData(null), null);
  assert.equal(extractProgressData(undefined), null);
});

test('subscribeProgress forwards valid progress payloads and cleans up on unsubscribe', () => {
  let registeredName = null;
  let listener = null;
  let unsubscribed = false;

  const stubEvents = {
    On(name, cb) {
      registeredName = name;
      listener = cb;
      return () => {
        unsubscribed = true;
        listener = null;
      };
    },
  };

  const received = [];
  const unsubscribe = subscribeProgress(stubEvents, (data) => received.push(data));

  assert.equal(registeredName, 'progress');
  assert.equal(typeof listener, 'function');

  listener(null);
  listener({ name: 'progress', data: null });
  listener({ name: 'progress', data: 'text' });
  listener({ name: 'progress', data: 42 });
  listener({ name: 'progress', data: true });
  listener({ name: 'progress', data: [] });
  const payload = { stage: 'uploading', current: 1, total: 3, message: 'Uploading', file: '2026.tar.gz' };
  listener({ name: 'progress', data: payload });

  assert.deepEqual(received, [payload]);

  unsubscribe();
  assert.equal(unsubscribed, true);
  assert.equal(listener, null);
});

test('subscribeProgress subscribes to a custom scoped event name', () => {
  let registeredName = null;
  const stubEvents = {
    On(name) {
      registeredName = name;
      return () => {};
    },
  };
  subscribeProgress(stubEvents, () => {}, 'parse:progress');
  assert.equal(registeredName, 'parse:progress');
});
