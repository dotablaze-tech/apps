import { test } from 'node:test';
import assert from 'node:assert/strict';
import { resolveConfig, parseOrder, labelFor } from '../src/feed/config.js';
import { FIELDS } from '../src/feed/fields.js';
import { PRESETS } from '../src/feed/presets.js';

test('empty field data gives the Christmas preset', () => {
  const cfg = resolveConfig({});
  assert.equal(cfg.preset, 'christmas');
  assert.equal(cfg.theme, 'winter');
  assert.equal(cfg.display, 'calm');
  assert.equal(cfg.rotateMs, PRESETS.christmas.rotateSeconds * 1000);
});

test('a preset supplies every look choice left on "preset"', () => {
  const cfg = resolveConfig({ preset: 'irl' });
  assert.deepEqual(
    [cfg.theme, cfg.layout, cfg.display, cfg.transition, cfg.align],
    ['brand', 'compact', 'events', 'fade', 'left'],
  );
});

test('explicit choices beat the preset; unknown ones fall back to it', () => {
  const cfg = resolveConfig({
    preset: 'irl',
    display: 'always',
    layout: 'nonsense',
  });
  assert.equal(cfg.display, 'always');
  assert.equal(cfg.layout, 'compact');
});

test('rotation: 0 means preset, anything else is clamped to at least 5 s', () => {
  assert.equal(resolveConfig({ rotateSeconds: 0 }).rotateMs, 25000);
  assert.equal(resolveConfig({ rotateSeconds: 2 }).rotateMs, 5000);
  assert.equal(resolveConfig({ rotateSeconds: '40' }).rotateMs, 40000);
});

test('hidden item types leave the order; unlisted ones join at the end', () => {
  assert.deepEqual(parseOrder('raid, follower, raid, bogus').slice(0, 3), [
    'raid',
    'follower',
    'subscriber',
  ]);
  const cfg = resolveConfig({
    order: 'subGoal,follower',
    showCheer: false,
    showFollowerGoal: false,
  });
  assert.equal(cfg.order[0], 'subGoal');
  assert.equal(cfg.order[1], 'follower');
  assert.ok(!cfg.order.includes('cheer'));
  assert.ok(!cfg.order.includes('followerGoal'));
});

test('order text cannot reach object prototype keys', () => {
  assert.ok(!parseOrder('toString,constructor,follower').includes('toString'));
  assert.equal(resolveConfig({ preset: 'toString' }).preset, 'christmas');
});

test('custom colours apply only when switched on', () => {
  assert.equal(resolveConfig({ colorPanel: '#000000' }).colors, null);
  const cfg = resolveConfig({
    customColors: true,
    colorPanel: '#102030',
    panelOpacity: 50,
  });
  assert.equal(cfg.colors.panel, '#102030');
  assert.equal(cfg.colors.panelOpacity, 0.5);
});

test('blank text fields keep their defaults', () => {
  assert.equal(resolveConfig({ wordLatest: '' }).labels.latest, 'Latest');
  assert.equal(
    resolveConfig({ wordLatest: 'Neuester' }).labels.latest,
    'Neuester',
  );
});

test('labels combine the word and the noun', () => {
  const { labels } = resolveConfig({});
  assert.equal(
    labelFor({ type: 'follower', word: 'new' }, labels),
    'New follower',
  );
  assert.equal(
    labelFor({ type: 'subscriber', word: 'gifted' }, labels),
    'Gifted sub',
  );
  assert.equal(
    labelFor({ type: 'subscriber', word: 'giftbomb' }, labels),
    'Gift bomb',
  );
  assert.equal(
    labelFor({ type: 'subGoal', progress: { n: 1, max: 2 } }, labels),
    'Sub goal',
  );
});

test('every field is valid StreamElements field JSON', () => {
  const types = new Set([
    'dropdown',
    'slider',
    'checkbox',
    'text',
    'number',
    'colorpicker',
  ]);
  for (const [key, f] of Object.entries(FIELDS)) {
    assert.ok(types.has(f.type), `${key}: type ${f.type}`);
    assert.ok(f.label && f.group, `${key}: label and group`);
    if (f.type === 'dropdown')
      assert.ok(f.value in f.options, `${key}: default is an option`);
    if (f.type === 'slider')
      assert.ok(
        f.value >= f.min && f.value <= f.max,
        `${key}: default in range`,
      );
  }
});
