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
