import { test } from 'node:test';
import assert from 'node:assert/strict';
import { PROVIDERS } from '../src/feed/providers/index.js';
import { money } from '../src/feed/providers/latest.js';
import { resolveConfig } from '../src/feed/config.js';
import { SESSION } from './helpers.mjs';

const cfg = resolveConfig({});
const { follower, subscriber, cheer, tip, raid, subGoal, followerGoal } =
  PROVIDERS;

test('session data gives the latest items', () => {
  assert.deepEqual(follower.fromSession(SESSION, cfg), {
    type: 'follower',
    icon: 'follower',
    word: 'latest',
    name: 'TheIsaiahIG',
    extra: '',
  });
  assert.equal(subscriber.fromSession(SESSION, cfg).extra, '3 MO');
  assert.equal(cheer.fromSession(SESSION, cfg).extra, '600');
  assert.equal(raid.fromSession(SESSION, cfg).extra, '2');
  assert.equal(tip.fromSession(SESSION, cfg), null, 'a blank tip is no item');
  assert.deepEqual(subGoal.fromSession(SESSION, cfg).progress, {
    n: 18,
    max: 25,
  });
  assert.deepEqual(followerGoal.fromSession(SESSION, cfg).progress, {
    n: 87,
    max: 100,
  });
});

test('providers ignore other listeners', () => {
  assert.equal(follower.onEvent('cheer-latest', { name: 'x' }, cfg), null);
  assert.equal(cheer.onEvent('message', { name: 'x' }, cfg), null);
});

test('subs, gifts and gift bombs', () => {
  const sub = subscriber.onEvent(
    'subscriber-latest',
    { name: 'A', amount: 1 },
    cfg,
  );
  assert.deepEqual([sub.word, sub.icon, sub.extra], ['new', 'subscriber', '']);
  const gift = subscriber.onEvent(
    'subscriber-latest',
    { name: 'B', gifted: true, sender: 'C' },
    cfg,
  );
  assert.deepEqual([gift.word, gift.name, gift.icon], ['gifted', 'B', 'gift']);
  const bomb = subscriber.onEvent(
    'subscriber-latest',
    { name: 'C', sender: 'C', bulkGifted: true, amount: 5 },
    cfg,
  );
  assert.deepEqual([bomb.word, bomb.name, bomb.extra], ['giftbomb', 'C', '×5']);
  assert.equal(
    subscriber.onEvent(
      'subscriber-latest',
      { name: 'D', gifted: true, isCommunityGift: true },
      cfg,
    ),
    null,
    'gift-bomb recipients are not shown one by one',
  );
  assert.equal(subscriber.alertMs({ bulkGifted: true }), 8000);
  assert.equal(subscriber.alertMs({}), 7000);
});

test('goals count quietly; a gift bomb counts through its recipients', () => {
  const start = subGoal.fromSession(SESSION, cfg);
  const plus = subGoal.onEvent('subscriber-latest', { name: 'A' }, cfg, start);
  assert.deepEqual([plus.progress.n, plus.quiet], [19, true]);
  assert.equal(
    subGoal.onEvent(
      'subscriber-latest',
      { bulkGifted: true, amount: 5 },
      cfg,
      start,
    ),
    null,
  );
  const f = followerGoal.onEvent(
    'follower-latest',
    { name: 'Z' },
    cfg,
    followerGoal.fromSession(SESSION, cfg),
  );
  assert.equal(f.progress.n, 88);
});

test('tips use the currency field', () => {
  assert.equal(money(5, '$'), '$5');
  assert.equal(money('5.5', '€'), '€5.50');
  assert.equal(money(0, '$'), '');
  const t = tip.onEvent(
    'tip-latest',
    { name: 'K', amount: 3 },
    resolveConfig({ currency: '£' }),
  );
  assert.equal(t.extra, '£3');
});
