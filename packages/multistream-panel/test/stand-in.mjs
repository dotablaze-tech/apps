// A stand-in for OBS with obs-websocket and Aitum Multistream, reproducing the
// behaviour seen in OBS 33.0.3 with Aitum Multistream 1.1.0.
import { createHash } from 'node:crypto';
import '../panel/logic.js';
import '../panel/obs.js';

const { createPanel, connectObs } = globalThis.MultistreamPanel;
const hash = (text) => createHash('sha256').update(text).digest('base64');
const PREFIX = 'aitum_multi_output_';
const OFF = 'off';

export function createObs({ password = 'stand-in-password' } = {}) {
  const obs = {
    main: { state: OFF, bytes: 0 },
    outputs: new Map(),
    configured: [
      { name: 'YouTube', vertical: false },
      { name: 'Kick', vertical: false },
    ],
    // 'ok' | 'refuse' (server down) | 'hold' (accepts, never answers yet) |
    // 'silent' (connects, sends no data) | 'late' (OBS itself starts later).
    // Two ways OBS fails a start without ever saying "stopped":
    // 'setup-fail' (not even "starting") | 'start-fail' (only "starting")
    server: { Twitch: 'ok', YouTube: 'ok', Kick: 'ok' },
    // An output was stopped while Twitch was connecting: that stream, once up,
    // sends nothing and cannot be stopped until OBS restarts.
    wedged: false,
    confirmStop: false,
    ignoreStopMain: false, // StopStream says yes and does nothing
    slowStop: false, // Twitch stays active after OBS announces it is stopping
    namesakes: [], // outputs added to the list as they are
    local: [], // outputs that stream to nobody, such as a recording
    stoppedLocal: [],
    deaf: new Set(), // platforms whose output ignores every stop
    slow: new Set(), // platforms that stop only when the test says
    stopping: new Set(), // of those, the ones told to stop and not done
    stopRequests: [], // platforms named in StopOutput, in order
    overlapped: false, // a second was told to stop before the first was done
    connections: [], // the address of every connection attempt
    greeted: new Set(), // sockets asked for the password that have not answered
    frozen: false,
    log: [],
    sockets: new Set(),
  };

  const emit = (eventType, eventData) => {
    for (const s of obs.sockets)
      s.deliver({ op: 5, d: { eventType, eventData } });
  };
  const stream = (outputState) =>
    emit('StreamStateChanged', {
      outputState: `OBS_WEBSOCKET_OUTPUT_${outputState}`,
    });
  const stopped = (name) =>
    emit('VendorEvent', {
      vendorName: 'aitum-multistream',
      eventType: 'output_stopped',
      eventData: { name: PREFIX + name },
    });

  function connectMain() {
    if (obs.main.doubled) {
      obs.main = { state: OFF, bytes: 0 };
      stream('STOPPED');
      stream('STOPPED');
      return;
    }
    const silent = obs.server.Twitch === 'silent' || obs.wedged;
    obs.main = { state: silent ? 'silent' : 'live', bytes: 0 };
    stream('STARTED');
  }

  // Lets whatever is waiting on a server finish connecting.
  obs.release = (label) => {
    obs.server[label] = 'ok';
    if (label === 'Twitch') {
      if (obs.main.state === 'waiting') {
        obs.main.state = 'connecting';
        stream('STARTING');
      }
      if (obs.main.state === 'connecting') connectMain();
    } else if (obs.outputs.get(label)?.state === 'connecting') {
      obs.outputs.get(label).state = 'live';
    }
  };

  // The network fails: OBS says nothing about "stopping", only the result.
  obs.drop = (label, { retry = false } = {}) => {
    const out = label === 'Twitch' ? obs.main : obs.outputs.get(label);
    if (retry) out.state = 'reconnecting';
    else if (label === 'Twitch') {
      obs.main.state = OFF;
      stream('STOPPED');
    } else {
      obs.outputs.delete(label);
      stopped(label);
    }
  };

  obs.finishOutputStop = (name) => {
    obs.stopping.delete(name);
    obs.outputs.delete(name);
    stopped(name);
  };

  obs.finishStop = () => {
    obs.main.state = OFF;
    stream('STOPPED');
  };

  obs.stopFromObsButton = () => {
    stream('STOPPING');
    if (!obs.slowStop) obs.finishStop();
  };

  obs.startFromObsButton = () => {
    obs.main = { state: 'connecting', bytes: 0 };
    stream('STARTING');
    if (obs.server.Twitch !== 'hold') connectMain();
  };

  obs.startFromAitumDock = (name) =>
    obs.outputs.set(name, { state: 'live', bytes: 0 });

  obs.isLive = (label) =>
    label === 'Twitch' ? obs.main.state !== OFF : obs.outputs.has(label);

  function statusOf(out) {
    if (out.state === 'live') out.bytes += 1000;
    const active = ['live', 'silent', 'reconnecting'].includes(out.state);
    return {
      outputActive: active,
      outputReconnecting: out.state === 'reconnecting',
      outputBytes: active ? out.bytes : 0,
    };
  }

  const fail = (code) => ({ code });

  const handlers = {
    GetStreamStatus: () => statusOf(obs.main),
    GetOutputList: () => ({
      outputs: [
        {
          outputName: 'simple_stream',
          outputActive: statusOf(obs.main).outputActive,
        },
        ...[...obs.outputs].map(([name, o]) => ({
          outputName: PREFIX + name,
          outputActive: o.state !== 'connecting',
        })),
        ...obs.namesakes,
      ]
        .map((o) => ({ ...o, outputFlags: { OBS_OUTPUT_SERVICE: true } }))
        .concat(
          obs.local.map((outputName) => ({
            outputName,
            outputActive: true,
            outputFlags: { OBS_OUTPUT_SERVICE: false },
          })),
        ),
    }),
    GetOutputStatus: ({ outputName }) => {
      if (outputName === 'simple_stream') return statusOf(obs.main);
      if (obs.local.includes(outputName)) {
        return { outputActive: true, outputBytes: 1000 };
      }
      const out = obs.outputs.get(outputName.slice(PREFIX.length));
      return out ? statusOf(out) : fail(600);
    },
    StartStream: () => {
      // Real OBS accepts this and then neither attempt connects.
      if (obs.main.state === 'connecting') {
        obs.main.doubled = true;
        stream('STARTING');
        return;
      }
      if (obs.main.state !== OFF) return fail(500);
      if (obs.server.Twitch === 'late') {
        obs.main = { state: 'waiting', bytes: 0 };
        return;
      }
      if (obs.server.Twitch === 'setup-fail') return;
      if (obs.server.Twitch === 'start-fail') {
        stream('STARTING');
        return;
      }
      obs.main = { state: 'connecting', bytes: 0 };
      stream('STARTING');
      if (obs.server.Twitch === 'refuse') {
        obs.main.state = OFF;
        stream('STOPPED');
      } else if (obs.server.Twitch !== 'hold') connectMain();
    },
    // While still connecting the stream is "not running" and cannot be stopped.
    StopStream: () => {
      if (['off', 'waiting', 'connecting'].includes(obs.main.state)) {
        return fail(501);
      }
      if (obs.wedged) return;
      if (!obs.ignoreStopMain) obs.stopFromObsButton();
    },
    StopOutput: ({ outputName }) => {
      if (obs.local.includes(outputName)) {
        obs.stoppedLocal.push(outputName);
        return;
      }
      if (outputName === 'simple_stream') {
        obs.main.state = OFF;
        return;
      }
      const name = outputName.slice(PREFIX.length);
      const out = obs.outputs.get(name);
      obs.stopRequests.push(name);
      if (!out) return fail(600);
      if (out.state === 'connecting') return fail(501);
      if ([...obs.stopping].some((other) => other !== name)) {
        obs.overlapped = true;
      }
      if (obs.slow.has(name)) return void obs.stopping.add(name);
      if (obs.deaf.has(name)) return;
      if (['waiting', 'connecting'].includes(obs.main.state)) obs.wedged = true;
      obs.outputs.delete(name);
      stopped(name);
    },
    CallVendorRequest: ({ requestType, requestData }) => {
      if (!obs.configured) return fail(600);
      const ok = (responseData) => ({
        responseData: { success: true, ...responseData },
      });
      if (requestType === 'get_outputs') return ok({ outputs: obs.configured });
      const { name } = requestData;
      if (requestType === 'start_output') {
        // Without Twitch the plugin opens a box in OBS and still says success.
        if (obs.main.state !== 'live') return ok();
        if (obs.server[name] === 'refuse') stopped(name);
        else {
          const state =
            { hold: 'connecting', silent: 'silent' }[obs.server[name]] ??
            'live';
          obs.outputs.set(name, { state, bytes: 0 });
        }
        return ok();
      }
      if (requestType === 'stop_output') {
        if (!obs.confirmStop) obs.outputs.delete(name);
        return ok();
      }
      return fail(600);
    },
  };

  obs.Socket = class {
    constructor(url) {
      obs.connections.push(url);
      this.open = true;
      this.salt = 'salt';
      obs.sockets.add(this);
      this.deliver({
        op: 0,
        d: {
          rpcVersion: 1,
          authentication: { salt: this.salt, challenge: 'challenge' },
        },
      });
    }

    deliver(message) {
      queueMicrotask(() => {
        if (!this.open || obs.frozen) return;
        if (message.op === 0) obs.greeted.add(this);
        this.onmessage?.({ data: JSON.stringify(message) });
      });
    }

    send(raw) {
      const { op, d } = JSON.parse(raw);
      if (op === 1) {
        obs.greeted.delete(this);
        const right = hash(hash(password + this.salt) + 'challenge');
        if (d.authentication !== right) return this.close(4009);
        return this.deliver({ op: 2, d: {} });
      }
      if (obs.frozen) return;
      obs.log.push(d.requestData?.requestType ?? d.requestType);
      const result = handlers[d.requestType]?.(d.requestData);
      const code = result?.code;
      this.deliver({
        op: 7,
        d: {
          requestId: d.requestId,
          requestStatus: { result: !code, code: code ?? 100 },
          responseData: code ? undefined : result,
        },
      });
    }

    close(code = 1000) {
      if (!this.open) return;
      this.open = false;
      obs.sockets.delete(this);
      obs.greeted.delete(this);
      queueMicrotask(() => this.onclose?.({ code }));
    }
  };

  return obs;
}

const tick = () => new Promise((resolve) => setTimeout(resolve, 2));

// A panel wired to the stand-in, with a clock the test moves by hand.
export function openPanel(
  obs,
  { password = 'stand-in-password', graceMs, pollMs = 1, port, followMs } = {},
) {
  let clock = 1_000_000;
  // The client's time limits run on this clock too, so a busy machine cannot
  // make a request time out.
  const timers = new Map();
  let lastTimer = 0;
  const runTimers = () => {
    for (const [id, timer] of timers) {
      if (timer.at > clock) continue;
      timers.delete(id);
      timer.fn();
    }
  };
  const panel = createPanel({
    targets: [
      { id: 'youtube', label: 'YouTube', name: 'YouTube' },
      { id: 'kick', label: 'Kick', name: 'Kick' },
    ],
    graceMs,
  });
  const client = connectObs({
    panel,
    password,
    port,
    Socket: obs.Socket,
    pollMs,
    followMs,
    now: () => clock,
    later: (fn, ms) => {
      timers.set(++lastTimer, { fn, at: clock + ms });
      return lastTimer;
    },
    cancel: (id) => timers.delete(id),
  });
  const ui = {
    client,
    view: () => panel.view(clock),
    state: (id) => ui.view().rows.find((r) => r.id === id)?.state,
    states: () => ['twitch', 'youtube', 'kick'].map(ui.state).join(' '),
    detail: (id) => ui.view().rows.find((r) => r.id === id)?.detail,
    warnings: () => ui.view().warnings.join(' | '),
    startAll: () => client.run(panel.startAll(clock)),
    stopAll: () => client.run(panel.stopAll(clock)),
    dismiss: () => panel.dismiss(),
    // Lets polls run while the clock moves, one second at a time.
    async pass(seconds = 1) {
      for (let i = 0; i < seconds; i++) {
        clock += 1000;
        runTimers();
        do {
          for (let j = 0; j < 4; j++) await tick();
          // The password is hashed on another thread, which these ticks do not wait for.
        } while (obs.greeted.size);
      }
    },
    async goLive() {
      await ui.pass(2);
      ui.startAll();
      await ui.pass(5);
    },
    // The clock moves on but nothing is heard, as when a poll never ran.
    skip: (seconds) => (clock += seconds * 1000),
    runTimers,
    close: () => client.close(),
  };
  return ui;
}
