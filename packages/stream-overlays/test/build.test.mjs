import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { buildFeed } from '../tools/build.mjs';
import { PRESETS } from '../src/feed/presets.js';

test('the built widget script runs and registers both StreamElements listeners', () => {
  const { js } = buildFeed();
  const listeners = [];
  vm.runInNewContext(js, {
    window: { addEventListener: (name) => listeners.push(name) },
  });
  assert.deepEqual(listeners.sort(), ['onEventReceived', 'onWidgetLoad']);
});

test('fields JSON parses and every preset has field data', () => {
  const { fields, presets, defaults } = buildFeed();
  assert.equal(typeof JSON.parse(fields).preset, 'object');
  assert.deepEqual(Object.keys(presets), Object.keys(PRESETS));
  for (const [name, data] of Object.entries(presets)) {
    assert.equal(data.preset, name);
    assert.equal(Object.keys(data).length, Object.keys(defaults).length);
  }
});
