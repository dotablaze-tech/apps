import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createStore, createRotation } from '../src/feed/core.js';
import { fakeClock } from './helpers.mjs';

test('store keeps one item per type in configured order and wraps', () => {
  const store = createStore(['a', 'b', 'c']);
  store.set({ type: 'c' });
  store.set({ type: 'a', v: 1 });
  store.set({ type: 'a', v: 2 });
  store.set({ type: 'zzz' });
  assert.deepEqual(
    store.list().map((i) => i.type),
    ['a', 'c'],
  );
  assert.equal(store.get('a').v, 2);
  assert.equal(store.next('a').type, 'c');
  assert.equal(store.next('c').type, 'a');
  assert.equal(store.next('missing').type, 'a');
  assert.equal(createStore(['a']).next('a'), null);
});

test('rotation ticks once per interval', () => {
  const clock = fakeClock();
  let ticks = 0;
  createRotation({ clock, intervalMs: 10000, onTick: () => ticks++ }).restart();
  clock.advance(9999);
  assert.equal(ticks, 0);
  clock.advance(1);
  assert.equal(ticks, 1);
  clock.advance(30000);
  assert.equal(ticks, 4);
});

test('a burst of late timers advances at most one item', () => {
  const clock = fakeClock();
  let ticks = 0;
  createRotation({ clock, intervalMs: 10000, onTick: () => ticks++ }).restart();
  clock.burst(45000);
  assert.equal(ticks, 1);
  clock.burst(1000);
  assert.equal(
    ticks,
    1,
    'the next tick waits a full interval after the last one',
  );
});

test('restart pushes the next tick a full interval out; stop ends it', () => {
  const clock = fakeClock();
  let ticks = 0;
  const r = createRotation({ clock, intervalMs: 10000, onTick: () => ticks++ });
  r.restart();
  clock.advance(8000);
  r.restart();
  clock.advance(8000);
  assert.equal(ticks, 0);
  clock.advance(2000);
  assert.equal(ticks, 1);
  r.stop();
  clock.advance(60000);
  assert.equal(ticks, 1);
});
