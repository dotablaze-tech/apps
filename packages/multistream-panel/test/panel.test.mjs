import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createObs, openPanel } from './stand-in.mjs';

async function run(t, options) {
  const obs = createObs();
  const ui = openPanel(obs, options);
  t.after(() => ui.close());
  await ui.pass(1);
  return { obs, ui };
}

// Reconnecting runs on real timers, so wait for it rather than count ticks.
async function regain(obs, ui) {
  obs.frozen = false;
  for (let i = 0; i < 20 && !ui.view().connected; i++) await ui.pass(1);
  await ui.pass(6);
}

test('Start all brings up Twitch, then the others', async (t) => {
  const { obs, ui } = await run(t);
  assert.equal(ui.states(), 'off off off');
  assert.equal(ui.view().canStart, true);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  assert.equal(ui.states(), 'starting starting starting');
  assert.ok(
    !obs.log.includes('start_output'),
    'nothing else before Twitch is up',
  );
  obs.release('Twitch');
  await ui.pass(5);
  assert.equal(ui.states(), 'live live live');
  assert.equal(ui.warnings(), '');
});

test('Stop all stops all three', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  ui.stopAll();
  await ui.pass(3);
  assert.equal(ui.states(), 'off off off');
  for (const name of ['Twitch', 'YouTube', 'Kick']) {
    assert.equal(obs.isLive(name), false, name);
  }
  assert.equal(ui.warnings(), '');
});

test('Stop all works even when Aitum would ask "are you sure" first', async (t) => {
  const { obs, ui } = await run(t);
  obs.confirmStop = true;
  await ui.goLive();
  ui.stopAll();
  await ui.pass(3);
  assert.equal(obs.isLive('YouTube'), false);
  assert.equal(obs.isLive('Kick'), false);
});

test('one platform failing leaves the other two live', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'refuse';
  await ui.goLive();
  assert.equal(ui.states(), 'live live failed');
  assert.equal(ui.detail('kick'), 'could not connect');
  assert.equal(obs.isLive('YouTube'), true);
});

test('a connected output that sends nothing is never shown as live', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'silent';
  await ui.goLive();
  assert.equal(ui.state('kick'), 'starting');
});

test('a platform that never answers is marked failed', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  assert.equal(ui.state('kick'), 'starting');
  await ui.pass(31);
  assert.equal(ui.state('kick'), 'failed');
});

test('Twitch refusing the stream starts nothing else', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'refuse';
  await ui.goLive();
  assert.equal(ui.states(), 'failed off off');
  assert.ok(!obs.log.includes('start_output'));
});

test('Twitch dropping stops the others and says so', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.drop('Twitch');
  await ui.pass(3);
  assert.equal(obs.isLive('YouTube'), false);
  assert.equal(obs.isLive('Kick'), false);
  assert.match(
    ui.warnings(),
    /Twitch was not live, so the panel stopped YouTube, Kick/,
  );
  assert.equal(ui.state('twitch'), 'failed');
});

test('stopping the stream with the OBS button stops the others', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.stopFromObsButton();
  await ui.pass(3);
  assert.equal(ui.states(), 'off off off');
  assert.equal(obs.isLive('Kick'), false);
});

test('a short Twitch reconnect warns; a long one stops the others', async (t) => {
  const { obs, ui } = await run(t, { graceMs: 20000 });
  await ui.goLive();
  obs.drop('Twitch', { retry: true });
  await ui.pass(5);
  assert.equal(ui.state('twitch'), 'reconnecting');
  assert.match(
    ui.warnings(),
    /Twitch is reconnecting but YouTube, Kick still live/,
  );
  assert.equal(obs.isLive('YouTube'), true);
  await ui.pass(20);
  assert.equal(obs.isLive('YouTube'), false);
  assert.equal(obs.isLive('Kick'), false);
});

test('the others stop as soon as Twitch starts stopping', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.slowStop = true;
  obs.stopFromObsButton();
  await ui.pass(3);
  assert.equal(obs.isLive('Twitch'), true);
  assert.equal(obs.isLive('YouTube'), false);
  assert.equal(obs.isLive('Kick'), false);
});

test('Start all is not offered while Twitch is reconnecting', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'refuse';
  await ui.goLive();
  assert.equal(ui.view().canStart, true);
  obs.drop('Twitch', { retry: true });
  await ui.pass(2);
  assert.equal(ui.view().canStart, false);
});

test('a Start all that times out leaves a Twitch stream it did not start', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'silent';
  obs.main = { state: 'silent', bytes: 0 };
  await ui.pass(2);
  ui.startAll();
  await ui.pass(33);
  assert.equal(obs.isLive('Twitch'), true);
});

test('Stop all is still applied after contact is lost and found', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.frozen = true;
  ui.stopAll();
  await ui.pass(6);
  assert.equal(ui.states(), 'unknown unknown unknown');
  await regain(obs, ui);
  for (const name of ['Twitch', 'YouTube', 'Kick']) {
    assert.equal(obs.isLive(name), false, name);
  }
});

test('two outputs with one name are called out', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.namesakes = [
    { outputName: 'multi-output', outputActive: false },
    { outputName: 'multi-output', outputActive: true },
  ];
  await ui.pass(2);
  assert.match(ui.warnings(), /Two outputs share a name/);
});

test('a platform dropping on its own shows failed', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.drop('Kick');
  await ui.pass(3);
  assert.equal(ui.states(), 'live live failed');
});

test('Stop all while a platform is still connecting stops it when it connects', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  ui.stopAll();
  await ui.pass(5);
  // Twitch is held: stopping it now would leave Kick stuck in OBS.
  assert.equal(obs.isLive('Twitch'), true);
  assert.equal(obs.isLive('YouTube'), false);
  assert.equal(ui.states(), 'stopping off stopping');
  obs.release('Kick');
  await ui.pass(4);
  assert.equal(obs.isLive('Twitch'), false);
  assert.equal(obs.isLive('Kick'), false);
  assert.equal(ui.states(), 'off off off');
});

test('Stop all does not wait long for a platform that never connects', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  ui.stopAll();
  await ui.pass(12);
  assert.equal(obs.isLive('Twitch'), false);
});

test('Stop all stops a late platform even when Twitch will not stop', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  obs.ignoreStopMain = true;
  ui.stopAll();
  await ui.pass(12);
  obs.release('Kick');
  await ui.pass(12);
  assert.equal(obs.isLive('Twitch'), true);
  assert.equal(obs.isLive('Kick'), false);
  assert.match(ui.warnings(), /Twitch did not stop/);
});

test('Stop all while Twitch is still connecting stops it when it connects', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  ui.stopAll();
  await ui.pass(3);
  assert.equal(ui.state('twitch'), 'stopping');
  obs.release('Twitch');
  await ui.pass(4);
  assert.equal(obs.isLive('Twitch'), false);
  assert.equal(obs.isLive('YouTube'), false);
  assert.equal(ui.states(), 'off off off');
});

test('an output that will not stop is called out', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.deaf.add('Kick');
  ui.stopAll();
  await ui.pass(14);
  assert.equal(ui.state('kick'), 'stopping');
  assert.match(
    ui.warnings(),
    /Kick did not stop\. Stop it in OBS now, one output at a time\./,
  );
});

for (const [how, lose] of [
  [
    'the connection closes',
    (obs) => [...obs.sockets].forEach((s) => s.close()),
  ],
  ['OBS stops answering', (obs) => (obs.frozen = true)],
]) {
  test(`when ${how}, every row says unknown, never off`, async (t) => {
    const { obs, ui } = await run(t);
    await ui.goLive();
    obs.frozen = true;
    lose(obs);
    await ui.pass(6);
    assert.equal(ui.states(), 'unknown unknown unknown');
    assert.match(ui.warnings(), /may still be live/);
    assert.equal(ui.view().canStart, false);
    assert.equal(ui.view().canStop, false);
  });
}

test('reloading the panel mid-stream shows what is live', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  ui.close();
  const reloaded = openPanel(obs);
  t.after(() => reloaded.close());
  assert.equal(reloaded.states(), 'unknown unknown unknown');
  await reloaded.pass(3);
  assert.equal(reloaded.states(), 'live live live');
});

test('opening the panel with Twitch off and another output live stops it', async (t) => {
  const obs = createObs();
  obs.startFromAitumDock('YouTube');
  const ui = openPanel(obs);
  t.after(() => ui.close());
  await ui.pass(3);
  assert.equal(obs.isLive('YouTube'), false);
  assert.match(ui.warnings(), /the panel stopped YouTube/);
});

test('without Aitum the other rows say why they cannot start', async (t) => {
  const { obs, ui } = await run(t);
  obs.configured = null;
  await ui.goLive();
  assert.equal(ui.states(), 'live failed failed');
  assert.equal(ui.detail('kick'), 'Aitum Multistream not found');
});

test('a wrong password is reported and nothing is claimed', async (t) => {
  const obs = createObs();
  const ui = openPanel(obs, { password: 'wrong' });
  t.after(() => ui.close());
  await ui.pass(2);
  assert.equal(ui.client.error(), 'OBS refused the password.');
  await ui.pass(5);
  assert.equal(obs.connections.length, 1, 'a refused password is not retried');
  assert.equal(ui.states(), 'unknown unknown unknown');
});

test('never asks OBS for anything that carries a stream key', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  ui.stopAll();
  await ui.pass(3);
  for (const request of obs.log)
    assert.doesNotMatch(request, /Settings|Profile/);
});

test('our own start, reported late, does not cancel Stop all', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'late';
  ui.startAll();
  await ui.pass(2);
  ui.stopAll();
  await ui.pass(5);
  obs.release('Twitch');
  await ui.pass(4);
  assert.equal(obs.isLive('Twitch'), false);
});

test('a stream started in OBS after Stop all is left alone', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  ui.stopAll();
  await ui.pass(2);
  obs.release('Kick');
  await ui.pass(4);
  obs.startFromObsButton();
  await ui.pass(4);
  assert.equal(obs.isLive('Twitch'), true);
});

test('an extra output stays listed, as unknown, without contact', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.startFromAitumDock('Extra');
  await ui.pass(2);
  assert.equal(ui.view().rows.at(-1).state, 'live');
  obs.frozen = true;
  await ui.pass(6);
  assert.equal(ui.view().rows.length, 4);
  assert.equal(ui.view().rows.at(-1).state, 'unknown');
});

test('OBS reporting a stop acts at once, without waiting for the timer', async (t) => {
  const obs = createObs();
  obs.startFromObsButton();
  obs.startFromAitumDock('YouTube');
  const ui = openPanel(obs, { pollMs: 600_000 });
  t.after(() => ui.close());
  await ui.pass(1);
  assert.equal(obs.isLive('YouTube'), true);
  obs.stopFromObsButton();
  await ui.pass(1);
  assert.equal(obs.isLive('YouTube'), false);
});

for (const [how, failure] of [
  ['before OBS announces it', 'setup-fail'],
  ['after OBS announced it', 'start-fail'],
]) {
  test(`a Twitch start failing ${how} does not stop a later one`, async (t) => {
    const { obs, ui } = await run(t);
    obs.server.Twitch = failure;
    ui.startAll();
    await ui.pass(40);
    obs.server.Twitch = 'ok';
    obs.startFromObsButton();
    await ui.pass(20);
    assert.equal(obs.isLive('Twitch'), true);
    assert.equal(ui.state('twitch'), 'live');
  });

  test(`Stop all after a Twitch start failing ${how} finishes`, async (t) => {
    const { obs, ui } = await run(t);
    obs.server.Twitch = failure;
    ui.startAll();
    await ui.pass(2);
    ui.stopAll();
    await ui.pass(125);
    assert.equal(ui.states(), 'off off off');
    assert.equal(ui.view().canStart, true);
    obs.server.Twitch = 'ok';
    obs.startFromObsButton();
    await ui.pass(5);
    assert.equal(obs.isLive('Twitch'), true);
  });
}

test('a start made in OBS soon after Stop all is not taken for ours', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'start-fail';
  ui.startAll();
  await ui.pass(2);
  ui.stopAll();
  await ui.pass(5);
  obs.server.Twitch = 'ok';
  obs.startFromObsButton();
  await ui.pass(5);
  assert.equal(obs.isLive('Twitch'), true);
});

test('the wait for our own start counts from Stop all', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'late';
  ui.startAll();
  await ui.pass(25);
  ui.stopAll();
  await ui.pass(20);
  obs.release('Twitch');
  await ui.pass(4);
  assert.equal(obs.isLive('Twitch'), false);
});

// Kick connects, sends nothing and ignores every stop.
async function stuckKick(t) {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'silent';
  obs.deaf.add('Kick');
  await ui.goLive();
  ui.stopAll();
  await ui.pass(25);
  assert.equal(ui.state('kick'), 'stopping');
  assert.match(ui.warnings(), /Kick is stuck in OBS/);
  return { obs, ui };
}

test('a stuck output does not keep Stop all in force', async (t) => {
  const { obs, ui } = await stuckKick(t);
  obs.startFromAitumDock('YouTube');
  await ui.pass(3);
  assert.equal(obs.isLive('YouTube'), false);
  assert.match(ui.warnings(), /the panel stopped YouTube\./);
  obs.startFromObsButton();
  await ui.pass(3);
  obs.startFromAitumDock('YouTube');
  await ui.pass(3);
  assert.equal(obs.isLive('YouTube'), true);
});

test('Start all still brings the others up beside a stuck output', async (t) => {
  const { obs, ui } = await stuckKick(t);
  // Twitch takes a moment, as it does in OBS.
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  obs.release('Twitch');
  await ui.pass(6);
  assert.equal(obs.isLive('Twitch'), true);
  assert.equal(obs.isLive('YouTube'), true);
});

test('outputs that stream to nobody are neither listed nor stopped', async (t) => {
  const { obs, ui } = await run(t);
  obs.local = ['simple_file_output', 'replay_buffer', 'virtualcam_output'];
  await ui.goLive();
  assert.equal(ui.view().rows.length, 3);
  ui.stopAll();
  await ui.pass(3);
  assert.deepEqual(obs.stoppedLocal, []);
});

test('the Twitch output is never treated as one of the others', async (t) => {
  const { obs, ui } = await run(t, { graceMs: 5000 });
  await ui.goLive();
  assert.equal(ui.view().rows.length, 3);
  obs.drop('Twitch', { retry: true });
  await ui.pass(10);
  assert.equal(obs.isLive('Twitch'), true, 'left to OBS to reconnect');
});

test('an output that stops sending shows stalled, not live', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.outputs.get('Kick').state = 'silent';
  await ui.pass(7);
  assert.equal(ui.states(), 'live live stalled');
});

test('after a reload a stalled output is never shown as live', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.outputs.get('Kick').state = 'silent';
  ui.close();
  const reloaded = openPanel(obs);
  t.after(() => reloaded.close());
  for (let second = 1; second <= 8; second++) {
    await reloaded.pass(1);
    assert.notEqual(reloaded.state('kick'), 'live', `after ${second} s`);
  }
  assert.equal(reloaded.states(), 'live live stalled');
});

test('the first reading after regaining contact is not called stalled', () => {
  const panel = globalThis.MultistreamPanel.createPanel({ targets: [] });
  const sending = (bytes) => ({
    main: { active: true, reconnecting: false, bytes },
    outputs: [],
    configured: [],
  });
  const twitch = (now) => panel.view(now).rows[0].state;
  panel.update(sending(1000), 0);
  panel.update(sending(2000), 1000);
  assert.equal(twitch(1000), 'live');
  panel.disconnected();
  panel.update(sending(9000), 60000);
  assert.equal(twitch(60000), 'starting');
  panel.update(sending(10000), 61000);
  assert.equal(twitch(61000), 'live');
});

test('what is shown expires when nothing more is heard', async (t) => {
  const { ui } = await run(t);
  await ui.goLive();
  ui.skip(5);
  assert.equal(ui.states(), 'unknown unknown unknown');
});

test('a closed connection is unknown at once', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  for (const socket of [...obs.sockets]) socket.close();
  await Promise.resolve();
  assert.equal(ui.states(), 'unknown unknown unknown');
});

test('a Start all is not resumed after contact is lost', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  for (const socket of [...obs.sockets]) socket.close();
  await ui.pass(5);
  obs.release('Twitch');
  await ui.pass(5);
  assert.equal(ui.states(), 'live off off');
  assert.ok(!obs.log.includes('start_output'));
});

for (const [port, used] of [
  ['4460', 4460],
  ['obs', 4455],
  ['', 4455],
  ['70000', 4455],
]) {
  test(`port "${port}" connects to ${used}`, async (t) => {
    const obs = createObs();
    const ui = openPanel(obs, { port });
    t.after(() => ui.close());
    assert.equal(obs.connections[0], `ws://127.0.0.1:${used}`);
  });
}

test('Stop all survives a short loss of contact', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  ui.stopAll();
  await ui.pass(2);
  for (const socket of [...obs.sockets]) socket.close();
  await ui.pass(5);
  obs.release('Twitch');
  await ui.pass(5);
  assert.equal(obs.isLive('Twitch'), false);
});

test('Stop all still applies to a Twitch that takes a minute to connect', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  ui.stopAll();
  await ui.pass(60);
  obs.release('Twitch');
  await ui.pass(4);
  assert.equal(obs.isLive('Twitch'), false);
});

// Stop all while Kick is connecting, then Twitch started again by hand.
async function restartedOverKick(t) {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  ui.stopAll();
  await ui.pass(13);
  assert.equal(obs.isLive('Twitch'), false);
  obs.startFromObsButton();
  await ui.pass(3);
  return { obs, ui };
}

for (const seconds of [1, 60]) {
  test(`a cancelled platform connecting ${seconds} s later is stopped, Twitch left on`, async (t) => {
    const { obs, ui } = await restartedOverKick(t);
    await ui.pass(seconds);
    assert.equal(ui.state('kick'), 'stopping');
    obs.release('Kick');
    await ui.pass(4);
    assert.equal(obs.isLive('Kick'), false);
    assert.equal(obs.isLive('Twitch'), true);
    assert.equal(ui.states(), 'live off off');
  });
}

test('a platform started again after it gave up is left alone', async (t) => {
  const { obs, ui } = await restartedOverKick(t);
  obs.drop('Kick');
  await ui.pass(2);
  obs.startFromAitumDock('Kick');
  await ui.pass(4);
  assert.equal(obs.isLive('Kick'), true);
});

test('a platform started again after it was stopped is left alone', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  ui.stopAll();
  await ui.pass(3);
  obs.startFromObsButton();
  await ui.pass(3);
  obs.startFromAitumDock('YouTube');
  await ui.pass(4);
  assert.equal(obs.isLive('YouTube'), true);
});

test('a platform started after the wait for the cancelled one ends is left alone', async (t) => {
  const { obs, ui } = await restartedOverKick(t);
  await ui.pass(130);
  obs.startFromAitumDock('Kick');
  await ui.pass(4);
  assert.equal(obs.isLive('Kick'), true);
});

test('Start all withdraws an earlier cancel', async (t) => {
  const { obs, ui } = await restartedOverKick(t);
  ui.startAll();
  await ui.pass(3);
  obs.release('Kick');
  await ui.pass(4);
  assert.equal(obs.isLive('Kick'), true);
});

test('a stop not yet obeyed is still sent after Twitch is started again', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.deaf.add('Kick');
  ui.stopAll();
  await ui.pass(3);
  obs.startFromObsButton();
  await ui.pass(2);
  obs.deaf.delete('Kick');
  await ui.pass(3);
  assert.equal(obs.isLive('Kick'), false);
  assert.equal(obs.isLive('Twitch'), true);
});

test('a stuck platform replaced after its limit is not stopped again', async (t) => {
  const { obs, ui } = await stuckKick(t);
  obs.startFromObsButton();
  await ui.pass(3);
  obs.deaf.delete('Kick');
  obs.startFromAitumDock('Kick');
  await ui.pass(4);
  assert.equal(obs.isLive('Kick'), true);
});

test('Start all goes on when a cancelled platform connects before Twitch', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  ui.stopAll();
  await ui.pass(35);
  assert.equal(ui.view().canStart, true);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  obs.release('Kick');
  await ui.pass(3);
  obs.release('Twitch');
  await ui.pass(6);
  assert.equal(ui.states(), 'live live live');
  assert.equal(ui.warnings(), '');
});

test('a cancelled platform is not stopped while Twitch is still connecting', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  ui.stopAll();
  await ui.pass(13);
  obs.server.Twitch = 'hold';
  obs.startFromObsButton();
  await ui.pass(2);
  obs.release('Kick');
  await ui.pass(3);
  assert.equal(obs.isLive('Kick'), true);
  assert.equal(ui.state('kick'), 'stopping');
  obs.release('Twitch');
  await ui.pass(6);
  assert.equal(obs.isLive('Kick'), false);
  assert.equal(ui.states(), 'live off off');
});

// Kick is already up, started from Aitum, while Twitch is still connecting.
async function upBeforeTwitch(t) {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  obs.startFromObsButton();
  await ui.pass(2);
  obs.startFromAitumDock('Kick');
  await ui.pass(3);
  assert.equal(obs.isLive('Kick'), true);
  return { obs, ui };
}

test('Stop all leaves outputs until a connecting Twitch is up, then stops all', async (t) => {
  const { obs, ui } = await upBeforeTwitch(t);
  ui.stopAll();
  await ui.pass(3);
  assert.equal(obs.isLive('Kick'), true);
  assert.equal(ui.state('kick'), 'stopping');
  obs.release('Twitch');
  await ui.pass(6);
  assert.equal(obs.isLive('Twitch'), false);
  assert.equal(obs.isLive('Kick'), false);
});

test('an output up before Twitch is stopped if Twitch then fails', async (t) => {
  const { obs, ui } = await upBeforeTwitch(t);
  obs.drop('Twitch');
  await ui.pass(3);
  assert.equal(obs.isLive('Kick'), false);
  assert.match(ui.warnings(), /the panel stopped Kick/);
});

// Live, then Stop all pressed into a connection that no longer delivers.
async function lostStopAll(t, seconds) {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.frozen = true;
  ui.stopAll();
  await ui.pass(seconds);
  await regain(obs, ui);
  return { obs, ui };
}

test('a Stop all OBS never heard is dropped after two minutes without contact', async (t) => {
  const { obs, ui } = await lostStopAll(t, 125);
  for (const name of ['Twitch', 'YouTube', 'Kick']) {
    assert.equal(obs.isLive(name), true, name);
  }
  assert.equal(ui.states(), 'live live live');
  assert.equal(ui.warnings(), 'Stop all was not confirmed. Check OBS.');
});

test('a Stop all is still applied after a minute and a half without contact', async (t) => {
  const { obs, ui } = await lostStopAll(t, 90);
  assert.equal(obs.isLive('Twitch'), false);
  assert.equal(ui.states(), 'off off off');
  assert.equal(ui.warnings(), '');
});

for (const [button, press] of [
  ['Start all', (ui) => ui.startAll()],
  ['Stop all', (ui) => ui.stopAll()],
]) {
  test(`pressing ${button} clears the unconfirmed warning`, async (t) => {
    const { ui } = await lostStopAll(t, 125);
    press(ui);
    // At once: Stop all would soon turn everything off, which also clears it.
    assert.doesNotMatch(ui.warnings(), /not confirmed/);
  });
}

test('the unconfirmed warning goes once every platform is seen off', async (t) => {
  const { obs, ui } = await lostStopAll(t, 125);
  assert.match(ui.warnings(), /not confirmed/);
  obs.stopFromObsButton();
  await ui.pass(4);
  assert.equal(ui.states(), 'off off off');
  assert.doesNotMatch(ui.warnings(), /not confirmed/);
});

test('no unconfirmed warning when all is off by the time contact returns', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.frozen = true;
  ui.stopAll();
  await ui.pass(125);
  obs.main = { state: 'off', bytes: 0 };
  obs.outputs.clear();
  await regain(obs, ui);
  assert.equal(ui.states(), 'off off off');
  assert.equal(ui.warnings(), '');
});

// Contact drops and returns; `during` happens in OBS while the panel cannot see.
async function blink(obs, ui, during = () => {}) {
  for (const socket of [...obs.sockets]) socket.close();
  during();
  await ui.pass(5);
}

test('a platform still connecting is remembered across a lost connection', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  await blink(obs, ui);
  ui.stopAll();
  await ui.pass(13);
  obs.startFromObsButton();
  await ui.pass(2);
  obs.release('Kick');
  await ui.pass(4);
  assert.equal(obs.isLive('Kick'), false);
  assert.equal(obs.isLive('Twitch'), true);
});

test('a platform that did connect is not later taken for still connecting', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  // It drops while there is no contact, so no event ever reports it.
  await blink(obs, ui, () => obs.outputs.delete('Kick'));
  ui.stopAll();
  await ui.pass(3);
  assert.equal(ui.state('kick'), 'off');
  obs.startFromObsButton();
  await ui.pass(2);
  obs.startFromAitumDock('Kick');
  await ui.pass(4);
  assert.equal(obs.isLive('Kick'), true);
});

test('pressing Stop all again does not lengthen the wait for our own start', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'late';
  ui.startAll();
  await ui.pass(2);
  ui.stopAll();
  await ui.pass(25);
  ui.stopAll();
  await ui.pass(15);
  obs.release('Twitch');
  await ui.pass(4);
  assert.equal(obs.isLive('Twitch'), true);
});

test('pressing Stop all again does not lengthen the hold on Twitch', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  ui.stopAll();
  await ui.pass(8);
  ui.stopAll();
  await ui.pass(5);
  assert.equal(obs.isLive('Twitch'), false);
});

test('Start all beside a hand start leaves it announced, and leaves it be', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  obs.startFromObsButton();
  await ui.pass(2);
  ui.startAll();
  obs.startFromAitumDock('Kick');
  await ui.pass(35);
  assert.equal(obs.isLive('Kick'), true, 'not stopped while Twitch connects');
  obs.release('Twitch');
  await ui.pass(6);
  assert.equal(obs.wedged, false);
  assert.equal(obs.isLive('Twitch'), true);
});

test('a second Start all does not restart a connecting Twitch', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  ui.startAll();
  await ui.pass(3);
  obs.release('Twitch');
  await ui.pass(6);
  assert.equal(ui.states(), 'live live live');
});

test('a second Start all keeps its own announced start', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Kick = 'hold';
  await ui.goLive();
  ui.stopAll();
  await ui.pass(13);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  ui.startAll();
  await ui.pass(2);
  obs.release('Kick');
  await ui.pass(35);
  assert.equal(obs.isLive('Kick'), true, 'not stopped while Twitch connects');
  const stops = () => obs.log.filter((r) => r === 'StopStream').length;
  const before = stops();
  obs.release('Twitch');
  await ui.pass(6);
  assert.equal(obs.wedged, false);
  // It connects, and being still its own start is then taken back.
  assert.equal(stops(), before + 1);
  assert.equal(obs.isLive('Twitch'), false);
});

test('an output up while Twitch connects is warned about', async (t) => {
  const { obs, ui } = await upBeforeTwitch(t);
  assert.equal(
    ui.warnings(),
    'Twitch is still connecting. Kick is live without it.',
  );
  obs.release('Twitch');
  await ui.pass(4);
  assert.equal(ui.warnings(), '');
});

test('an output that stays up with Twitch off is warned about', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.deaf.add('Kick');
  ui.stopAll();
  await ui.pass(4);
  assert.match(ui.warnings(), /Kick is live without Twitch\./);
});

test('a connected Twitch that sends nothing yet does not hold the others', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'silent';
  obs.startFromObsButton();
  await ui.pass(2);
  obs.startFromAitumDock('Kick');
  await ui.pass(2);
  // Twitch stays on, so only its having connected can free the others.
  obs.ignoreStopMain = true;
  ui.stopAll();
  await ui.pass(3);
  assert.equal(obs.isLive('Kick'), false);
});

// Driven directly: nothing may look at the panel during the gap, or the wait
// for Kick would expire by itself.
test('a dropped Stop all also forgets the platform it was waiting on', () => {
  const panel = globalThis.MultistreamPanel.createPanel({
    targets: [{ id: 'kick', label: 'Kick', name: 'Kick' }],
  });
  const on = (bytes) => ({ active: true, reconnecting: false, bytes });
  const seen = (main, ...outputs) => ({
    main,
    outputs,
    configured: [{ name: 'Kick', vertical: false }],
  });
  panel.update(seen({ active: false }), 0);
  panel.startAll(1000);
  assert.deepEqual(panel.update(seen(on(1000)), 2000), [
    { type: 'startOutput', name: 'Kick' },
  ]);
  panel.stopAll(4000);
  panel.disconnected();
  const kick = { name: 'aitum_multi_output_Kick', service: true, ...on(10) };
  assert.deepEqual(panel.update(seen(on(9000), kick), 200_000), []);
});

test('the unconfirmed warning can be dismissed while all are live', async (t) => {
  const { obs, ui } = await lostStopAll(t, 125);
  assert.equal(ui.view().canStart, false);
  assert.equal(ui.view().unconfirmed, true);
  ui.dismiss();
  await ui.pass(2);
  assert.equal(ui.warnings(), '');
  assert.equal(ui.view().unconfirmed, false);
  assert.equal(obs.isLive('Kick'), true);
});

test('two live outputs are never being stopped at once', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.slow.add('YouTube').add('Kick');
  ui.stopAll();
  await ui.pass(1);
  assert.deepEqual(obs.stopRequests, ['YouTube']);
  assert.equal(obs.isLive('Twitch'), false, 'Twitch does not wait its turn');
  obs.finishOutputStop('YouTube');
  // Well inside the time a turn may take: the output going off is enough.
  await ui.pass(2);
  assert.equal(obs.stopRequests.at(-1), 'Kick');
  obs.finishOutputStop('Kick');
  await ui.pass(3);
  assert.equal(obs.overlapped, false);
  assert.equal(ui.states(), 'off off off');
});

test('a stop that hangs does not keep the next platform live', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.deaf.add('YouTube');
  ui.stopAll();
  await ui.pass(1);
  assert.equal(obs.isLive('Twitch'), false);
  assert.equal(obs.isLive('Kick'), true, 'waits its turn');
  await ui.pass(6);
  assert.equal(obs.isLive('Kick'), false);
});

test('a stop still waiting its turn survives a Twitch restart', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.deaf.add('YouTube');
  ui.stopAll();
  await ui.pass(1);
  obs.server.Twitch = 'hold';
  obs.startFromObsButton();
  await ui.pass(30);
  assert.equal(obs.isLive('Kick'), true, 'not stopped while Twitch connects');
  assert.doesNotMatch(ui.warnings(), /Kick did not stop/);
  obs.release('Twitch');
  await ui.pass(8);
  assert.equal(obs.isLive('Kick'), false);
  assert.equal(obs.isLive('Twitch'), true);
});

test('Start all withdraws a stop not yet sent', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.deaf.add('YouTube');
  ui.stopAll();
  await ui.pass(1);
  obs.startFromObsButton();
  ui.startAll();
  await ui.pass(8);
  assert.equal(obs.isLive('Kick'), true);
  assert.equal(ui.state('kick'), 'live');
});

test('the next stop is sent even if the repeating timer is slow', async (t) => {
  const obs = createObs();
  obs.startFromObsButton();
  obs.startFromAitumDock('YouTube');
  obs.startFromAitumDock('Kick');
  const ui = openPanel(obs, { pollMs: 600_000, followMs: 4500 });
  t.after(() => ui.close());
  await ui.pass(1);
  obs.deaf.add('YouTube');
  ui.stopAll();
  await ui.pass(1);
  assert.equal(obs.isLive('Kick'), true);
  ui.skip(5);
  ui.runTimers();
  await new Promise((resolve) => setTimeout(resolve, 100));
  assert.equal(obs.isLive('Kick'), false);
});

test('a waiting Twitch row says why it waits', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  ui.startAll();
  await ui.pass(3);
  assert.equal(ui.detail('twitch'), '');
  ui.startAll();
  await ui.pass(1);
  assert.equal(ui.state('twitch'), 'starting');
  assert.equal(
    ui.detail('twitch'),
    'OBS was already connecting, so it was not asked again',
  );
});

// Twitch dropped and started again in OBS, over and over, never connecting.
async function restartTwitch(obs, ui, times) {
  for (let i = 0; i < times; i++) {
    await ui.pass(50);
    obs.drop('Twitch');
    obs.startFromObsButton();
    await ui.pass(1);
  }
}

const QUEUED =
  /Kick still on\. The panel stops it once Twitch has connected or failed\. Do not stop it in OBS now\./;

test('a stop held by Twitch restarts says to leave it, then is sent', async (t) => {
  const { obs, ui } = await run(t);
  await ui.goLive();
  obs.deaf.add('YouTube');
  ui.stopAll();
  await ui.pass(1);
  obs.server.Twitch = 'hold';
  obs.startFromObsButton();
  await restartTwitch(obs, ui, 4);
  assert.match(ui.warnings(), QUEUED);
  assert.match(ui.warnings(), /YouTube did not stop\. Do not stop it in OBS/);
  assert.doesNotMatch(ui.warnings(), /Stop it in OBS now/);
  obs.release('Twitch');
  await ui.pass(8);
  assert.equal(obs.isLive('Kick'), false);
  assert.equal(obs.wedged, false);
  assert.doesNotMatch(ui.warnings(), QUEUED);
  assert.match(ui.warnings(), /YouTube did not stop\. Stop it in OBS now/);
});

test('a Stop all pressed while Twitch connects is not forgotten by its restarts', async (t) => {
  const { obs, ui } = await run(t);
  obs.server.Twitch = 'hold';
  obs.startFromObsButton();
  obs.startFromAitumDock('Kick');
  await ui.pass(2);
  ui.stopAll();
  await ui.pass(1);
  assert.match(ui.warnings(), QUEUED);
  await restartTwitch(obs, ui, 4);
  assert.match(ui.warnings(), QUEUED);
  obs.release('Twitch');
  await ui.pass(6);
  assert.equal(obs.isLive('Kick'), false);
  assert.equal(obs.isLive('Twitch'), true);
});
