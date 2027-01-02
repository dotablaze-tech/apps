import { test } from 'node:test';
import assert from 'node:assert/strict';
import { answerReel, boot, clip, shoutout, stop } from './stand-in.mjs';

const clips = [clip('a'), clip('b'), clip('c')];

async function ready() {
  const page = await boot('?mode=reel&channel=SomeChannel');
  await page.open();
  return page;
}

// One full turn: slide in if needed, record the clip, run it to its end.
async function turn(page) {
  await page.advance(800);
  const id = page.clipId(page.reel);
  page.iframe(page.reel).fire('load');
  await page.advance(11_000);
  return id;
}

test('asks Streamer.bot for the channel clips and cycles through all of them', async () => {
  const page = await ready();
  const req = page.socket().sent.at(-1);
  assert.equal(req.action.name, 'Clip Reel - Fetch');
  assert.equal(req.args.channel, 'somechannel');
  assert.equal(req.args.count, 40);
  await answerReel(page, clips);
  await page.advance(800);
  const seen = [];
  for (let i = 0; i < 3; i++) {
    const id = page.clipId(page.reel);
    assert.equal(page.text(page.reel, '.caption'), `title ${id}`);
    seen.push(id);
    page.iframe(page.reel).fire('load');
    await page.advance(11_000);
  }
  assert.deepEqual(seen.sort(), ['a', 'b', 'c']);
  assert.equal(
    page.socket().sent.filter((m) => m.request === 'DoAction').length,
    2,
    'fetches a fresh list once every clip has played',
  );
});

test('stays hidden while there are no clips and retries', async () => {
  const page = await ready();
  await answerReel(page, []);
  assert.equal(page.hidden(page.reel), true);
  await page.advance(15_000);
  await answerReel(page, clips);
  await page.advance(800);
  assert.equal(page.hidden(page.reel), false);
  assert.notEqual(page.clipId(page.reel), null);
});

test('pauses for a shoutout and resumes afterwards', async () => {
  const page = await ready();
  await answerReel(page, clips);
  await turn(page);
  page.iframe(page.reel).fire('load');
  await page.broadcast(shoutout('friend'));
  assert.equal(page.iframe(page.reel), null);
  assert.equal(page.hidden(page.reel), true);
  // two slides + clip + 1s + load grace + gap
  await page.advance(1600 + 11_000 + 4000 + 400 + 800);
  assert.notEqual(page.clipId(page.reel), null);
});

test('does not start a clip over a shoutout that arrives during the fetch', async () => {
  const page = await ready();
  await page.broadcast(shoutout('friend'));
  await answerReel(page, clips);
  await page.advance(800);
  assert.equal(page.iframe(page.reel), null);
});

test('does not start a clip over a shoutout that arrives during the slide-in', async () => {
  const page = await ready();
  await answerReel(page, clips);
  await page.broadcast(shoutout('friend'));
  await page.advance(800);
  assert.equal(page.iframe(page.reel), null);
});

test('stop ends the pause, since the shoutout it was for is gone', async () => {
  const page = await ready();
  await answerReel(page, clips);
  await page.advance(800);
  page.iframe(page.reel).fire('load');
  await page.broadcast(shoutout('friend'));
  await page.advance(2000);
  await page.broadcast(stop);
  await page.advance(800);
  assert.notEqual(page.iframe(page.reel), null);
});

const assertEmpty = (page, when) => {
  assert.equal(page.iframe(page.reel), null, `no player ${when}`);
  assert.equal(page.hidden(page.reel), true, `panel hidden ${when}`);
};

async function assertEmptyAt(page, seconds) {
  let at = 0;
  for (const s of seconds) {
    await page.advance((s - at) * 1000);
    at = s;
    assertEmpty(page, `${s}s into the shoutout`);
  }
}

// The panel is still up during a refetch, so there is no slide-in to catch a late shoutout.
test('does not start a clip over a shoutout that arrives during a refetch', async () => {
  const page = await ready();
  await answerReel(page, [clip('a')]);
  await turn(page);
  const actions = page.socket().sent.filter((m) => m.request === 'DoAction');
  assert.equal(actions.length, 2, 'the refetch is still unanswered');
  await page.broadcast(shoutout('friend'));
  await answerReel(page, clips);
  assertEmpty(page, 'once the refetch is answered');
  await page.advance(800);
  assertEmpty(page, 'after a slide');
});

test('stays empty while a shoutout plays', async () => {
  const page = await ready();
  await answerReel(page, clips);
  await page.advance(800);
  page.iframe(page.reel).fire('load');
  await page.broadcast(shoutout('friend', { clip: clip('long', 30) }));
  await assertEmptyAt(page, [10, 20, 30]);
});

test('stays empty while back-to-back shoutouts play', async () => {
  const page = await ready();
  await answerReel(page, clips);
  await page.advance(800);
  page.iframe(page.reel).fire('load');
  await page.broadcast(shoutout('first'));
  await page.broadcast(shoutout('second'));
  await assertEmptyAt(page, [10, 20, 30]);
});

test('removes a clip that is still loading when a shoutout arrives', async () => {
  const page = await ready();
  await answerReel(page, clips);
  await page.advance(800);
  assert.notEqual(page.iframe(page.reel), null);
  await page.broadcast(shoutout('friend'));
  assertEmpty(page, 'as soon as the shoutout arrives');
  await page.advance(4000);
  assertEmpty(page, 'after the load grace period');
});

test('takes the finished clip down at once when a shoutout arrives during a refetch', async () => {
  const page = await ready();
  await answerReel(page, [clip('a')]);
  await turn(page);
  assert.notEqual(page.iframe(page.reel), null, 'still up while waiting');
  await page.broadcast(shoutout('friend'));
  assertEmpty(page, 'as soon as the shoutout arrives');
});

// One shoutout of a 10s clip pauses the reel for both slides, the clip, its 1s, the load grace and the gap.
const ONE_SHOUTOUT_MS = 1600 + 11_000 + 4000 + 400;

// OBS reloads the reel each time its scene becomes active; only storage survives that.
async function load(store, at = 0, extra = '') {
  const search = `?mode=reel&channel=SomeChannel${extra}`;
  const page = await boot(search, { store, at });
  await page.open();
  return page;
}
const fetches = (page) =>
  page.socket().sent.filter((m) => m.request === 'DoAction').length;
const PAUSE_KEY = 'dz.clip.reel-pause';

test('a reload during a shoutout stays paused until it ends', async () => {
  const store = new Map();
  await (await load(store)).broadcast(shoutout('friend'));
  const page = await load(store, 5000);
  await page.advance(ONE_SHOUTOUT_MS - 5001);
  assert.equal(fetches(page), 0);
  assertEmpty(page, 'just before the pause ends');
  await page.advance(1);
  assert.equal(fetches(page), 1);
});

test('stop before a reload leaves nothing to restore', async () => {
  const store = new Map();
  const before = await load(store);
  await before.broadcast(shoutout('friend'));
  await before.broadcast(stop);
  assert.equal(fetches(await load(store, 1000)), 1);
});

test('stop ends a restored pause', async () => {
  const store = new Map();
  await (await load(store)).broadcast(shoutout('friend'));
  const page = await load(store, 1000);
  assert.equal(fetches(page), 0);
  await page.broadcast(stop);
  assert.equal(fetches(page), 1);
});

test('an expired or damaged stored pause is ignored', async () => {
  for (const value of ['text', '', '500', 'NaN', '9999999999999', 'Infinity']) {
    const page = await load(new Map([[PAUSE_KEY, value]]), 1000);
    assert.equal(fetches(page), 1, value);
  }
});

test('a long queue is restored as five minutes at most', async () => {
  const store = new Map();
  const before = await load(store);
  for (let i = 0; i < 20; i++) await before.broadcast(shoutout(`friend${i}`));
  const page = await load(store, 1000);
  await page.advance(298_000);
  assert.equal(fetches(page), 0);
  await page.advance(1000);
  assert.equal(fetches(page), 1);
});

test('a reel that does not yield ignores a stored pause', async () => {
  const store = new Map();
  await (await load(store)).broadcast(shoutout('friend'));
  assert.equal(fetches(await load(store, 1000, '&yield=0')), 1);
});

test('works without usable storage', async () => {
  const refuse = () => {
    throw new Error('storage refused');
  };
  const page = await load({ get: refuse, set: refuse });
  assert.equal(fetches(page), 1);
  await answerReel(page, clips);
  await page.advance(800);
  await page.broadcast(shoutout('friend'));
  assertEmpty(page, 'during a shoutout');
  await page.broadcast(stop);
  await page.advance(800);
  assert.notEqual(page.iframe(page.reel), null);
});

const lastFetch = (page) =>
  page.socket().sent.findLast((m) => m.request === 'DoAction').args;

test('plays the list in the order it was sent', async () => {
  const page = await ready();
  await answerReel(page, [clip('c'), clip('a'), clip('b')]);
  assert.deepEqual(
    [await turn(page), await turn(page), await turn(page)],
    ['c', 'a', 'b'],
  );
});

test('tells the next break which clips were shown, latest last', async () => {
  const store = new Map();
  let page = await boot('?mode=reel', { store });
  await page.open();
  assert.equal(lastFetch(page).played, '');
  await answerReel(page, [clip('a'), clip('b'), clip('a'), clip('c')]);
  for (let i = 0; i < 3; i++) await turn(page);
  page = await boot('?mode=reel', { store, at: 60_000 });
  await page.open();
  const { played } = lastFetch(page);
  assert.match(played, /^b,a/);
  assert.equal(played.split(',').length, new Set(played.split(',')).size);
});

test('a clip cut off while loading does not count as shown', async () => {
  const store = new Map();
  const page = await boot('?mode=reel', { store });
  await page.open();
  await answerReel(page, clips);
  await page.advance(800);
  await page.broadcast(shoutout('friend'));
  await page.advance(100);
  assert.equal(store.has('dz.clip.reel-played'), false);
});

test('remembers 300 clips at most', async () => {
  const many = Array.from({ length: 300 }, (_, i) => `old${i}`);
  const store = new Map([['dz.clip.reel-played', many.join(',')]]);
  const page = await boot('?mode=reel', { store });
  await page.open();
  await answerReel(page, clips);
  await turn(page);
  const kept = store.get('dz.clip.reel-played').split(',');
  assert.equal(kept.length, 300);
  assert.equal(kept[0], 'old1');
});

test('clips run at OBS startup count as shown only once the source is', async () => {
  const store = new Map();
  const page = await boot('?mode=reel', { store, navigation: 'navigate' });
  await page.open();
  await answerReel(page, clips);
  await turn(page);
  assert.equal(store.has('dz.clip.reel-played'), false);
  await page.obsVisible(true);
  await turn(page);
  assert.equal(store.has('dz.clip.reel-played'), true);
});
