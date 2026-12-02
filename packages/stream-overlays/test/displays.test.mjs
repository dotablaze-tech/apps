import { test } from 'node:test';
import assert from 'node:assert/strict';
import { DISPLAYS } from '../src/feed/strategies/displays.js';
import { resolveConfig } from '../src/feed/config.js';
import { fakeClock, fakeView } from './helpers.mjs';

function setup(display, fields = {}) {
  const clock = fakeClock();
  const view = fakeView();
  const timers = {
    after: (ms, fn) => clock.setTimeout(fn, ms),
    cancel: (h) => clock.clearTimeout(h),
  };
  const cfg = resolveConfig({
    highlightSeconds: 3,
    holdSeconds: 2,
    showSeconds: 8,
    ...fields,
  });
  const mode = DISPLAYS[display].create(view, timers, cfg);
  mode.start();
  return { clock, state: view.state, mode };
}

test('always: visible and solid; flashes on something new', () => {
  const { clock, state, mode } = setup('always');
  assert.deepEqual(
    [state.hidden, state.idle, mode.rotates],
    [false, false, true],
  );
  mode.onNew();
  assert.equal(state.highlight, true);
  clock.advance(3000);
  assert.equal(state.highlight, false);
});

test('calm: see-through, solid while something is new, then see-through again', () => {
  const { clock, state, mode } = setup('calm');
  assert.equal(state.idle, true);
  mode.onNew();
  assert.deepEqual([state.idle, state.highlight], [false, true]);
  clock.advance(3000);
  assert.deepEqual([state.idle, state.highlight], [false, false]);
  clock.advance(2000);
  assert.equal(state.idle, true);
});

test('calm: a second event restarts the solid period', () => {
  const { clock, state, mode } = setup('calm');
  mode.onNew();
  clock.advance(4000);
  mode.onNew();
  clock.advance(4000);
  assert.equal(state.idle, false);
  clock.advance(1000);
  assert.equal(state.idle, true);
});

test('events: hidden until something happens, then gone after showSeconds', () => {
  const { clock, state, mode } = setup('events');
  assert.deepEqual([state.hidden, mode.rotates], [true, false]);
  mode.onNew();
  assert.equal(state.hidden, false);
  clock.advance(7999);
  assert.equal(state.hidden, false);
  clock.advance(1);
  assert.equal(state.hidden, true);
});

test('with the flash off, nothing lights up', () => {
  const { clock, state, mode } = setup('calm', { highlight: false });
  mode.onNew();
  assert.deepEqual([state.idle, state.highlight], [false, false]);
  clock.advance(5000);
  assert.equal(state.idle, true);
});
