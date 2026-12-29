// The real shoutout source and reel side by side, both hearing the same messages.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { answerReel, boot, clip, shoutout, stop } from './stand-in.mjs';

const TICK_MS = 500;

// Runs steps of [seconds, what, clip seconds] and returns where the reel first played over
// a shoutout, or null. `what` is a channel name, or 'hide', 'show', 'stop' or 'reload'.
async function run(steps) {
  const store = new Map();
  const load = async (at) => {
    const page = await boot('?mode=reel', { store, at });
    await page.open();
    return page;
  };
  const source = await boot();
  await source.open();
  let reel = await load(0),
    now = 0,
    answered = 0;
  const loaded = new WeakSet();

  async function until(end) {
    while (now < end) {
      await source.advance(TICK_MS);
      await reel.advance(TICK_MS);
      now += TICK_MS;
      // A player that loads at once, so the source is done with a channel as early as it can be.
      const player = source.iframe(source.so);
      if (player && !loaded.has(player)) {
        loaded.add(player);
        player.fire('load');
      }
      const asks = reel.socket().sent.filter((m) => m.request === 'DoAction');
      if (asks.length > answered) {
        answered = asks.length;
        await answerReel(reel, [clip('r', 5)]);
      }
      if (!source.hidden(source.so) && reel.iframe(reel.reel))
        return `over ${source.text(source.so, '.name')} at ${now / 1000}s`;
    }
    return null;
  }

  for (const [seconds, what, length] of steps) {
    const early = await until(seconds * 1000);
    if (early) return early;
    if (what === 'hide') await source.obsVisible(false);
    else if (what === 'show') await source.obsVisible(true);
    else if (what === 'reload') {
      reel = await load(now);
      answered = 0;
    } else {
      const message =
        what === 'stop'
          ? stop
          : shoutout(what, {
              clip: length ? clip(`clip-${what}`, length) : null,
            });
      await source.broadcast(message);
      await reel.broadcast(message);
    }
  }
  return until(now + 250_000);
}

// Leaving for a scene without the source and coming straight back.
const cut = (seconds) => [
  [seconds, 'hide'],
  [seconds, 'show'],
];

test('a repeat after the source was hidden mid-clip is not talked over', async () => {
  assert.equal(
    await run([
      [1, 'friend', 30],
      [3, 'hide'],
      [5, 'show'],
      [30, 'friend', 30],
    ]),
    null,
  );
});

test('a channel queued again behind another keeps both covered', async () => {
  assert.equal(
    await run([
      [0, 'a', 30],
      [0, 'b', 30],
      ...cut(2),
      [5, 'a', 30],
      [38, 'b', 30],
    ]),
    null,
  );
});

test('shoutouts right after stop are not talked over', async () => {
  // The source still holds the stopped channel while its card slides out.
  assert.equal(
    await run([
      [0, 'a', 30],
      [10, 'stop'],
      [10, 'b', 30],
      [10, 'a', 0],
      [20, 'a', 60],
    ]),
    null,
  );
});

// Seeded, so a failure repeats. Sources that stay hidden are left out: a shoutout then
// waits until the source is shown and can outlast the reel's pause.
function sequence(seed) {
  let state = seed;
  const pick = (n) => (state = (state * 48271) % 2147483647) % n;
  const steps = [];
  let at = 0;
  for (let i = 0; i < 9; i++) {
    at += pick(40) / 2;
    const kind = pick(12);
    if (kind < 3) steps.push(...cut(at));
    else if (kind === 3) steps.push([at, 'reload']);
    else if (kind === 4 && pick(3) === 0) steps.push([at, 'stop']);
    else steps.push([at, 'abc'[pick(3)], [0, 10, 30, 60][pick(4)]]);
  }
  return steps;
}

test('the reel never plays over a shoutout in random sequences', async () => {
  for (let seed = 1; seed <= 80; seed++) {
    const steps = sequence(seed * 7919);
    assert.equal(await run(steps), null, JSON.stringify(steps));
  }
});
