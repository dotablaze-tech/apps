import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createFeed } from '../src/feed/feed.js';
import { resolveConfig } from '../src/feed/config.js';
import { fakeClock, fakeView, SESSION } from './helpers.mjs';

function setup(fields = {}) {
  const clock = fakeClock();
  const view = fakeView();
  const cfg = resolveConfig({ rotateSeconds: 10, ...fields });
  const feed = createFeed({ cfg, view, clock });
  feed.load(SESSION);
  return { clock, view, feed };
}

const shown = (view) => view.log.map((i) => i.type);

test('loads session items in order and shows the first instantly', () => {
  const { view, feed } = setup();
  assert.deepEqual(
    feed.items().map((i) => i.type),
    ['follower', 'subscriber', 'cheer', 'raid', 'subGoal'],
  );
  assert.deepEqual(
    [view.log[0].type, view.log[0].instant, view.log[0].label],
    ['follower', true, 'Latest follower'],
  );
});

test('rotates through every item and wraps', () => {
  const { clock, view } = setup();
  clock.advance(50000);
  assert.deepEqual(shown(view), [
    'follower',
    'subscriber',
    'cheer',
    'raid',
    'subGoal',
    'follower',
  ]);
});

test('an event waits for its alert, jumps to the new item and restarts the rotation', () => {
  const { clock, view, feed } = setup();
  clock.advance(3000);
  assert.equal(
    feed.event('cheer-latest', { name: 'JingleJax', amount: 500 }),
    true,
  );
  clock.advance(5999);
  assert.equal(view.log.length, 1);
  clock.advance(1);
  const last = view.log.at(-1);
  assert.deepEqual(
    [last.type, last.label, last.name, last.extra],
    ['cheer', 'New cheer', 'JingleJax', '500'],
  );
  assert.equal(view.state.highlight, true);
  clock.advance(9999);
  assert.equal(shown(view).at(-1), 'cheer');
  clock.advance(1);
  assert.equal(shown(view).at(-1), 'raid');
});

test('"New" goes back to "Latest" after the moment passes', () => {
  const { clock, feed } = setup({
    eventTiming: 'immediate',
    highlightSeconds: 3,
    holdSeconds: 2,
  });
  feed.event('follower-latest', { name: 'SnowyNugget' });
  clock.advance(0);
  assert.equal(feed.items()[0].label, 'New follower');
  clock.advance(5000);
  assert.equal(feed.items()[0].label, 'Latest follower');
});

test('test alerts are ignored unless the field says otherwise', () => {
  const a = setup({ eventTiming: 'immediate' });
  assert.equal(
    a.feed.event('follower-latest', { name: 'Fake', isTest: true }),
    false,
  );
  assert.equal(a.feed.event('event:test', { name: 'Fake' }), false);
  const b = setup({ eventTiming: 'immediate', ignoreTests: false });
  assert.equal(
    b.feed.event('follower-latest', { name: 'Fake', isTest: true }),
    true,
  );
});

test('a gift bomb shows once and each recipient still counts towards the goal', () => {
  const { clock, view, feed } = setup({ eventTiming: 'immediate' });
  feed.event('subscriber-latest', {
    name: 'Kai',
    sender: 'Kai',
    bulkGifted: true,
    amount: 3,
  });
  for (const name of ['R1', 'R2', 'R3'])
    feed.event('subscriber-latest', {
      name,
      gifted: true,
      isCommunityGift: true,
    });
  clock.advance(0);
  assert.equal(view.log.filter((i) => i.word === 'giftbomb').length, 1);
  assert.equal(
    view.log.filter((i) => ['R1', 'R2', 'R3'].includes(i.name)).length,
    0,
  );
  assert.deepEqual(feed.items().find((i) => i.type === 'subGoal').progress, {
    n: 21,
    max: 25,
  });
});

test('a quiet goal update re-renders only when the goal is on screen', () => {
  const { clock, view, feed } = setup({
    eventTiming: 'immediate',
    order: 'subGoal',
    showFollower: false,
    showSubscriber: false,
    showCheer: false,
    showRaid: false,
    showTip: false,
  });
  assert.deepEqual(shown(view), ['subGoal']);
  feed.event('subscriber-latest', {
    name: 'Anon',
    isCommunityGift: true,
    gifted: true,
  });
  clock.advance(0);
  assert.deepEqual(view.log.at(-1).progress, { n: 19, max: 25 });
});

test('events-only mode never rotates on its own', () => {
  const { clock, view, feed } = setup({
    preset: 'irl',
    eventTiming: 'immediate',
  });
  assert.equal(view.state.hidden, true);
  clock.advance(120000);
  assert.equal(view.log.length, 1);
  feed.event('raid-latest', { name: 'PolarPixel', amount: 24 });
  clock.advance(0);
  assert.equal(view.state.hidden, false);
  assert.equal(view.log.at(-1).type, 'raid');
});

test('one item alone does not re-render itself every interval', () => {
  const { clock, view } = setup({
    order: 'follower',
    showSubscriber: false,
    showCheer: false,
    showRaid: false,
    showSubGoal: false,
    showTip: false,
  });
  clock.advance(60000);
  assert.equal(view.log.length, 1);
});

test('the editor nested test event is unwrapped when tests are let through', () => {
  const { clock, view, feed } = setup({
    eventTiming: 'immediate',
    ignoreTests: false,
  });
  const nested = { listener: 'follower-latest', event: { name: 'Emulated' } };
  assert.equal(feed.event('event:test', nested), true);
  clock.advance(0);
  assert.equal(view.log.at(-1).name, 'Emulated');
  const blocked = setup({ eventTiming: 'immediate' });
  assert.equal(blocked.feed.event('event:test', nested), false);
});

test('the item on screen is re-rendered when "New" turns back into "Latest"', () => {
  const { clock, view, feed } = setup({
    eventTiming: 'immediate',
    highlightSeconds: 3,
    holdSeconds: 2,
  });
  feed.event('follower-latest', { name: 'SnowyNugget' });
  clock.advance(0);
  assert.equal(view.log.at(-1).label, 'New follower');
  clock.advance(5000);
  assert.equal(view.log.at(-1).label, 'Latest follower');
});
