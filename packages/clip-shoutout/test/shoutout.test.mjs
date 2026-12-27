import { test } from 'node:test';
import assert from 'node:assert/strict';
import { boot, clip, shoutout, stop } from './stand-in.mjs';

async function ready(search) {
  const page = await boot(search);
  await page.open();
  return page;
}

test('subscribes to General.Custom on connect', async () => {
  const page = await ready();
  assert.equal(page.socket().url, 'ws://127.0.0.1:8080/');
  assert.deepEqual(page.socket().sent[0].events, { General: ['Custom'] });
  assert.equal(page.socket().sent[0].request, 'Subscribe');
});

test('a shoutout shows the card and clip, then hides when the clip ends', async () => {
  const page = await ready();
  await page.broadcast(shoutout('friend'));
  assert.equal(page.hidden(page.so), false);
  assert.equal(
    page.iframe(page.so),
    null,
    'no embed while the panel slides in',
  );
  await page.advance(800);
  const url = new URL(page.iframe(page.so).src);
  assert.equal(url.origin + url.pathname, 'https://clips.twitch.tv/embed');
  assert.equal(url.searchParams.get('clip'), 'clip-friend');
  assert.equal(url.searchParams.get('parent'), '127.0.0.1');
  assert.equal(url.searchParams.get('muted'), 'false');
  page.iframe(page.so).fire('load');
  await page.advance(10_900);
  assert.equal(page.hidden(page.so), false, 'still up before duration + 1s');
  await page.advance(200);
  assert.equal(page.hidden(page.so), true);
  assert.equal(page.iframe(page.so), null);
});

test('a raid card names the number of raiders', async () => {
  const page = await ready();
  await page.broadcast(shoutout('raider', { reason: 'raid', viewers: 42 }));
  assert.equal(page.text(page.so, '.kicker'), 'Raid! 42 incoming');
});

test('stop hides the clip at once and drops the queue', async () => {
  const page = await ready();
  await page.broadcast(shoutout('first'));
  await page.broadcast(shoutout('second'));
  await page.advance(800);
  page.iframe(page.so).fire('load');
  await page.advance(2000);
  await page.broadcast(stop);
  assert.equal(page.iframe(page.so), null);
  assert.equal(page.hidden(page.so), true);
  await page.advance(30_000);
  assert.equal(page.hidden(page.so), true);
  assert.equal(page.text(page.so, '.name'), 'FIRST');
});

test('with no clip the card shows alone for nine seconds', async () => {
  const page = await ready();
  await page.broadcast(shoutout('newbie', { clip: null }));
  assert.equal(page.so.classList.contains('noclip'), true);
  await page.advance(800 + 8900);
  assert.equal(page.hidden(page.so), false);
  assert.equal(page.iframe(page.so), null);
  await page.advance(200);
  assert.equal(page.hidden(page.so), true);
});

test('names, game and clip ids are text and URL values, never HTML', async () => {
  const page = await ready();
  const nasty = '<img src=x onerror=alert(1)>';
  await page.broadcast(
    shoutout('x', {
      user: { login: nasty, display: nasty, avatar: '', game: nasty },
      clip: clip('a&parent=evil.example"><b>'),
    }),
  );
  assert.equal(page.text(page.so, '.name'), nasty);
  assert.equal(page.text(page.so, '.login'), `twitch.tv/${nasty}`);
  assert.equal(page.text(page.so, '.game'), `Last seen playing ${nasty}`);
  await page.advance(800);
  const url = new URL(page.iframe(page.so).src);
  assert.equal(url.searchParams.get('parent'), '127.0.0.1');
  assert.equal(url.searchParams.get('clip'), 'a&parent=evil.example"><b>');
});

test('queued shoutouts play one after another and repeats are ignored', async () => {
  const page = await ready();
  await page.broadcast(shoutout('first'));
  await page.broadcast(shoutout('second'));
  await page.broadcast(shoutout('second'));
  await page.broadcast(shoutout('first'));
  await page.advance(800);
  page.iframe(page.so).fire('load');
  await page.advance(11_000 + 800 + 400 + 800);
  assert.equal(page.clipId(page.so), 'clip-second');
  page.iframe(page.so).fire('load');
  await page.advance(60_000);
  assert.equal(page.hidden(page.so), true);
  assert.equal(page.iframe(page.so), null);
});

test('hiding the OBS source removes the player', async () => {
  const page = await ready();
  await page.broadcast(shoutout('friend'));
  await page.advance(800);
  page.iframe(page.so).fire('load');
  await page.obsVisible(false);
  assert.equal(page.iframe(page.so), null);
});

test('reconnects and subscribes again after the server goes away', async () => {
  const page = await ready();
  page.socket().close();
  await page.advance(1000);
  assert.equal(page.sockets.length, 2);
  await page.open();
  assert.equal(page.socket().sent[0].request, 'Subscribe');
});

test('stop removes a player that is still loading at once', async () => {
  const page = await ready();
  await page.broadcast(shoutout('friend'));
  await page.advance(800);
  assert.notEqual(page.iframe(page.so), null);
  await page.broadcast(stop);
  assert.equal(page.iframe(page.so), null);
});
