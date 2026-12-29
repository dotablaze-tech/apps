// Drives the panel's own code against the real OBS that up.sh starts and checks
// what the three RTMP servers really receive. Run: node e2e.mjs
import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { connect, createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { basename, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import '../../panel/logic.js';
import '../../panel/obs.js';

const { createPanel, connectObs } = globalThis.MultistreamPanel;
const UP = fileURLToPath(new URL('up.sh', import.meta.url));
const SERVERS = ['twitch', 'youtube', 'kick'];
const docker = (...args) =>
  execFileSync('docker', args, { encoding: 'utf8', stdio: 'pipe' });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let failures = 0;

// One private folder and set of container names for the whole run.
const work = mkdtempSync(join(tmpdir(), 'multistream-rig-'));
const rig = `multistream-${basename(work).slice(-6)}`;
Object.assign(process.env, { RIG_DIR: work, RIG_NAME: rig });
process.on('exit', () => {
  if (process.env.KEEP) return console.log(`kept: ${rig}, ${work}`);
  execFileSync(UP, ['down']);
  rmSync(work, { recursive: true, force: true });
});

const logs = (name) =>
  execFileSync('sh', ['-c', `docker logs ${rig}-${name} 2>&1`], {
    encoding: 'utf8',
  });
// Whether a server is being sent a stream right now.
function publishing(name) {
  const log = logs(name);
  return [...log.matchAll(/\[conn (\S+)\] is publishing/g)].some(
    ([, conn]) => !log.includes(`[conn ${conn}] closed`),
  );
}
const receiving = () => SERVERS.filter(publishing).join(' ') || 'nothing';

function openPanel(graceMs = 60000, port) {
  const panel = createPanel({
    targets: [
      { id: 'youtube', label: 'YouTube', name: 'YouTube' },
      { id: 'kick', label: 'Kick', name: 'Kick' },
    ],
    graceMs,
  });
  const client = connectObs({ panel, password: 'demo-password', port });
  const view = () => panel.view(Date.now());
  return {
    client,
    view,
    states: () =>
      view()
        .rows.map((r) => r.state)
        .join(' '),
    startAll: () => client.run(panel.startAll(Date.now())),
    stopAll: () => client.run(panel.stopAll(Date.now())),
  };
}

let current; // the panel under test, printed when a check fails

async function until(what, check, seconds = 40) {
  const from = Date.now();
  while (Date.now() - from < seconds * 1000) {
    if (check()) {
      console.log(
        `  ok   ${what} (${((Date.now() - from) / 1000).toFixed(1)} s)`,
      );
      return true;
    }
    await sleep(250);
  }
  failures++;
  console.log(`  FAIL ${what}`);
  console.log(`       rows: ${JSON.stringify(current?.view().rows)}`);
  console.log(`       servers receiving: ${receiving()}`);
  // The containers go with the run, so what OBS did is kept here.
  try {
    console.log(
      docker(
        'exec',
        `${rig}-obs`,
        'sh',
        '-c',
        'pidof obs || echo "OBS has exited"; tail -20 /tmp/obs.log',
      ),
    );
  } catch {
    console.log('       (the OBS container is not answering)');
  }
  return false;
}

// A way to OBS that can be cut, so that contact is lost while OBS carries on.
async function cuttable() {
  const open = new Set();
  let cut = false;
  const server = createServer((from) => {
    if (cut) return from.destroy();
    const to = connect(4455, '127.0.0.1');
    for (const socket of [from, to]) {
      open.add(socket);
      socket.on('error', () => {});
      socket.on('close', () => (from.destroy(), to.destroy()));
    }
    from.pipe(to).pipe(from);
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  return {
    port: server.address().port,
    cut() {
      cut = true;
      for (const socket of open) socket.destroy();
    },
    restore: () => (cut = false),
    close: () => server.close(),
  };
}

// A second, plain obs-websocket caller for things done "by hand in OBS".
async function byHand(ui, type, data) {
  const { createHash } = await import('node:crypto');
  const hash = (s) => createHash('sha256').update(s).digest('base64');
  const ws = new WebSocket('ws://127.0.0.1:4455', 'obswebsocket.json');
  await new Promise((resolve) => {
    ws.onmessage = ({ data: raw }) => {
      const { op, d } = JSON.parse(raw);
      const a = d.authentication;
      if (op === 0) {
        ws.send(
          JSON.stringify({
            op: 1,
            d: {
              rpcVersion: 1,
              authentication: hash(
                hash('demo-password' + a.salt) + a.challenge,
              ),
              eventSubscriptions: 0,
            },
          }),
        );
      } else if (op === 2) {
        ws.send(
          JSON.stringify({
            op: 6,
            d: { requestType: type, requestId: '1', requestData: data },
          }),
        );
      } else if (op === 7) resolve();
    };
  });
  ws.close();
}

async function scenario(name, run, env = {}) {
  if (!name.includes(process.argv[2] ?? '')) return;
  console.log(name);
  execFileSync(UP, { env: { ...process.env, ...env }, stdio: 'ignore' });
  // A picture to send; an empty scene encodes to almost nothing.
  await byHand(null, 'CreateInput', {
    sceneName: 'Scene',
    inputName: 'picture',
    inputKind: 'color_source_v3',
    inputSettings: { color: 0xff884422, width: 640, height: 360 },
  });
  const ui = openPanel(env.GRACE_MS ? Number(env.GRACE_MS) : undefined);
  current = ui;
  try {
    await until('panel connects', () => ui.view().connected);
    await run(ui);
  } finally {
    ui.client.close();
  }
}

async function goLive(ui) {
  ui.startAll();
  await until('all three rows live', () => ui.states() === 'live live live');
  await until(
    'all three servers receiving',
    () => receiving() === 'twitch youtube kick',
  );
}

const nothingLive = async (ui, rows = 'off off off') => {
  await until(`rows ${rows}`, () => ui.states() === rows);
  await until('servers receiving nothing', () => receiving() === 'nothing');
};

await scenario('start all, reload mid-stream, stop all', async (ui) => {
  await goLive(ui);
  ui.client.close();
  const reloaded = openPanel();
  await until(
    'reloaded panel shows live',
    () => reloaded.states() === 'live live live',
  );
  reloaded.stopAll();
  await nothingLive(reloaded);
  reloaded.client.close();
});

await scenario('stopping only Twitch, as from the OBS button', async (ui) => {
  await goLive(ui);
  await byHand(ui, 'StopStream');
  await nothingLive(ui);
});

await scenario('Kick server down', async (ui) => {
  docker('stop', '-t', '0', `${rig}-kick`);
  ui.startAll();
  await until(
    'rows live live failed',
    () => ui.states() === 'live live failed',
  );
});

await scenario(
  'Twitch server dies and OBS gives up',
  async (ui) => {
    await goLive(ui);
    docker('stop', '-t', '0', `${rig}-twitch`);
    await until('YouTube and Kick stopped', () => receiving() === 'nothing');
    await until('warning names them', () =>
      ui
        .view()
        .warnings.some((w) =>
          /panel stopped YouTube, Kick|panel stopped Kick, YouTube/.test(w),
        ),
    );
    await until('rows failed off off', () => ui.states() === 'failed off off');
  },
  { MAX_RETRIES: '1' },
);

await scenario(
  'Twitch server dies and OBS keeps retrying',
  async (ui) => {
    await goLive(ui);
    docker('stop', '-t', '0', `${rig}-twitch`);
    await until('Twitch row reconnecting', () =>
      ui.states().startsWith('reconnecting'),
    );
    await until('loud warning while others live', () =>
      ui.view().warnings.some((w) => /reconnecting but/.test(w)),
    );
    await until(
      'YouTube and Kick stopped after the grace time',
      () => receiving() === 'nothing',
    );
    ui.stopAll();
    await until(
      'Stop all ends the reconnecting Twitch',
      () => ui.states() === 'off off off',
    );
  },
  { GRACE_MS: '8000' },
);

await scenario('OBS fails the start and never says so', async (ui) => {
  const server = (url) =>
    byHand(ui, 'SetStreamServiceSettings', {
      streamServiceType: 'rtmp_custom',
      streamServiceSettings: { server: url, key: 'demo-twitch' },
    });
  // With no server OBS announces the start, fails it, and sends nothing more.
  await server('');
  ui.startAll();
  await sleep(35000);
  await server('rtmp://127.0.0.1:19351/live');
  await byHand(ui, 'StartStream');
  await until('a later start by hand goes live', () => publishing('twitch'));
  await sleep(15000);
  await until('and is left alone', () => publishing('twitch'), 1);
  await until('its row says live', () => ui.states().startsWith('live'), 1);
});

await scenario('Twitch server down at the start', async (ui) => {
  docker('stop', '-t', '0', `${rig}-twitch`);
  ui.startAll();
  await until('rows failed off off', () => ui.states() === 'failed off off');
  await sleep(5000);
  await until('nothing else was started', () => receiving() === 'nothing', 1);
});

await scenario('Stop all while Kick is still connecting', async (ui) => {
  docker('pause', `${rig}-kick`);
  ui.startAll();
  await until(
    'rows live live starting',
    () => ui.states() === 'live live starting',
  );
  ui.stopAll();
  await until('YouTube off', () => ui.view().rows[1].state === 'off');
  await until(
    'Twitch and Kick say stopping, not off',
    () => ui.states() === 'stopping off stopping',
    3,
  );
  await sleep(3000);
  docker('unpause', `${rig}-kick`);
  await nothingLive(ui);
  await until(
    'OBS is left with no stuck output',
    () => ui.view().warnings.length === 0,
  );
});

await scenario('Stop all while Kick never answers', async (ui) => {
  docker('pause', `${rig}-kick`);
  ui.startAll();
  await until(
    'rows live live starting',
    () => ui.states() === 'live live starting',
  );
  ui.stopAll();
  await until(
    'Twitch is stopped after the hold',
    () => !publishing('twitch'),
    20,
  );
  await sleep(4000);
  docker('unpause', `${rig}-kick`);
  await until('Kick is reported as stuck', () =>
    ui.view().warnings.some((w) => /Kick is stuck in OBS/.test(w)),
  );
  await until('servers receiving nothing', () => receiving() === 'nothing');
});

await scenario('Stop all while Twitch is still connecting', async (ui) => {
  docker('pause', `${rig}-twitch`);
  ui.startAll();
  await sleep(3000);
  ui.stopAll();
  await sleep(3000);
  await until(
    'Twitch row says stopping, not off',
    () => ui.states().startsWith('stopping'),
    5,
  );
  docker('unpause', `${rig}-twitch`);
  // Too brief for the server to count as publishing, so ask OBS.
  await until('Twitch did connect, and was then stopped', () =>
    /'simple_stream'] Connection to .* successful[\s\S]*User stopped the stream/.test(
      docker('exec', `${rig}-obs`, 'cat', '/tmp/obs.log'),
    ),
  );
  await nothingLive(ui);
});

await scenario('a vertical output is stopped with Twitch', async (ui) => {
  await goLive(ui);
  await byHand(ui, 'CallVendorRequest', {
    vendorName: 'aitum-vertical-canvas',
    requestType: 'start_streaming',
  });
  await until(
    'panel shows a fourth live row',
    () => ui.view().rows[3]?.state === 'live',
  );
  await until('vertical stream reaches its server', () =>
    logs('youtube').includes("is publishing to path 'vertical/demo-vertical'"),
  );
  await byHand(ui, 'StopStream');
  await nothingLive(ui);
});

// Stop all leaves Kick connecting, then Twitch is started again while the
// server is still slow to answer, and the old Kick gets through first.
async function oldKickConnectsFirst(ui, startTwitch) {
  docker('pause', `${rig}-kick`);
  ui.startAll();
  await until(
    'rows live live starting',
    () => ui.states() === 'live live starting',
  );
  ui.stopAll();
  await until(
    'Twitch and YouTube stopped',
    () => !publishing('twitch') && ui.view().rows[1].state === 'off',
    20,
  );
  await sleep(1000);
  docker('pause', `${rig}-twitch`);
  await startTwitch();
  await sleep(2000);
  docker('unpause', `${rig}-kick`);
  await sleep(3000);
  docker('unpause', `${rig}-twitch`);
}

await scenario(
  'Start all while an old Kick is still connecting',
  async (ui) => {
    await oldKickConnectsFirst(ui, () => ui.startAll());
    await until('all three rows live', () => ui.states() === 'live live live');
    await until(
      'all three servers receiving',
      () => receiving() === 'twitch youtube kick',
    );
    await until('no warning', () => ui.view().warnings.length === 0, 1);
    ui.stopAll();
    await nothingLive(ui);
  },
);

await scenario('Twitch restarted by hand beside an old Kick', async (ui) => {
  await oldKickConnectsFirst(ui, () => byHand(ui, 'StartStream'));
  await until(
    'Twitch sends and Kick is stopped',
    () => receiving() === 'twitch',
  );
  await until('rows live off off', () => ui.states() === 'live off off');
});

await scenario('Start all pressed twice while Twitch is slow', async (ui) => {
  docker('pause', `${rig}-twitch`);
  ui.startAll();
  await sleep(3000);
  ui.startAll();
  await sleep(3000);
  docker('unpause', `${rig}-twitch`);
  await until('all three rows live', () => ui.states() === 'live live live');
  await until(
    'all three servers receiving',
    () => receiving() === 'twitch youtube kick',
  );
  ui.stopAll();
  await nothingLive(ui);
});

await scenario('a Stop all that never reaches OBS is dropped', async (ui) => {
  ui.client.close();
  const way = await cuttable();
  const far = openPanel(undefined, way.port);
  current = far;
  await until('panel connects', () => far.view().connected);
  await goLive(far);
  way.cut();
  far.stopAll();
  await until('every row unknown', () => /^unknown/.test(far.states()), 15);
  await sleep(130000);
  way.restore();
  await until('rows live again', () => far.states() === 'live live live');
  await until('it says Stop all was not confirmed', () =>
    far.view().warnings.includes('Stop all was not confirmed. Check OBS.'),
  );
  await sleep(10000);
  await until(
    'all three still receiving',
    () => receiving() === 'twitch youtube kick',
    1,
  );
  far.client.close();
  way.close();
});

await scenario('OBS freezes, then dies', async (ui) => {
  await goLive(ui);
  docker('pause', `${rig}-obs`);
  await until(
    'every row unknown',
    () => ui.states() === 'unknown unknown unknown',
    15,
  );
  docker('unpause', `${rig}-obs`);
  await until('rows live again', () => ui.states() === 'live live live');
  docker('stop', '-t', '0', `${rig}-obs`);
  await until(
    'every row unknown',
    () => ui.states() === 'unknown unknown unknown',
    15,
  );
});

console.log(failures ? `${failures} check(s) failed` : 'all checks passed');
process.exit(failures ? 1 : 0);
