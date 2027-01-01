// The obs-websocket side: sign in, poll what is live, run the panel's actions.
// Never asks for stream or service settings, which would carry stream keys.
(() => {
  const EVENT_OUTPUTS = 1 << 6;
  const EVENT_VENDORS = 1 << 9;

  async function sha256(text) {
    const bytes = new Uint8Array(
      await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text)),
    );
    return btoa(String.fromCharCode(...bytes));
  }

  function connectObs({
    panel,
    password = '',
    port = 4455,
    pollMs = 1000,
    timeoutMs = 3000,
    followMs = 4500,
    Socket = WebSocket,
    now = Date.now,
    later = (fn, ms) => setTimeout(fn, ms),
    cancel = (id) => clearTimeout(id),
  }) {
    // A mistyped port would otherwise leave the dock blank.
    const asked = Number(port);
    const usePort =
      Number.isInteger(asked) && asked > 0 && asked < 65536 ? asked : 4455;
    let socket;
    let ready = false;
    let closed = false;
    let polling = false;
    let pollAgain = false;
    let nextId = 0;
    let error = '';
    let retry;
    let greeting;
    const pending = new Map();

    function send(requestType, requestData) {
      return new Promise((resolve, reject) => {
        const requestId = String(++nextId);
        const timer = later(() => {
          pending.delete(requestId);
          reject(new Error(`${requestType} timed out`));
        }, timeoutMs);
        pending.set(requestId, { resolve, reject, timer });
        socket.send(
          JSON.stringify({
            op: 6,
            d: { requestType, requestId, requestData },
          }),
        );
      });
    }

    const data = async (requestType, requestData) =>
      (await send(requestType, requestData)).responseData;

    async function aitum(requestType, requestData = {}) {
      const reply = await send('CallVendorRequest', {
        vendorName: 'aitum-multistream',
        requestType,
        requestData,
      });
      return reply.responseData?.responseData;
    }

    const status = (s) => ({
      active: s.outputActive,
      reconnecting: s.outputReconnecting,
      bytes: s.outputBytes,
    });

    async function snapshot() {
      const [stream, list, plugin] = await Promise.all([
        data('GetStreamStatus'),
        data('GetOutputList'),
        aitum('get_outputs'),
      ]);
      const streaming = list.outputs.filter(
        (o) => o.outputFlags.OBS_OUTPUT_SERVICE,
      );
      // By name, OBS only ever answers for the first of two namesakes.
      const unique = (name) =>
        streaming.filter((o) => o.outputName === name).length === 1;
      const outputs = await Promise.all(
        streaming.map(async (o) => {
          const out = {
            name: o.outputName,
            service: true,
            active: o.outputActive,
          };
          if (!o.outputActive || !unique(o.outputName)) return out;
          const detail = await data('GetOutputStatus', {
            outputName: o.outputName,
          });
          // Gone between the two requests: it is no longer active.
          return { ...out, ...(detail ? status(detail) : { active: false }) };
        }),
      );
      return {
        main: status(stream),
        outputs,
        configured: plugin?.outputs ?? null,
      };
    }

    const requests = {
      startMain: () => send('StartStream'),
      stopMain: () => send('StopStream'),
      // Aitum's own stop_output can open an "are you sure" box in OBS and stay
      // live behind it; OBS's StopOutput stops at once.
      stopOutput: (a) => send('StopOutput', { outputName: a.name }),
      startOutput: (a) => aitum('start_output', { name: a.name }),
    };

    function run(actions) {
      if (!ready) return;
      // A refused request is normal (already stopped); the next poll shows it.
      for (const action of actions) {
        requests[action.type](action).catch(() => {});
        // Another output may be waiting for this one, and a stop that hangs
        // sends no news. A hidden page's repeating timer may be slow; this one
        // is not, being set anew from a socket message.
        if (action.type === 'stopOutput') later(poll, followMs);
      }
    }

    async function poll() {
      if (!ready) return;
      if (polling) {
        pollAgain = true;
        return;
      }
      polling = true;
      const from = socket;
      try {
        const seen = await snapshot();
        if (from === socket && ready) run(panel.update(seen, now()));
      } catch {
        if (from === socket) from.close();
      } finally {
        polling = false;
        if (pollAgain) {
          pollAgain = false;
          poll();
        }
      }
    }

    function onEvent({ eventType, eventData }) {
      if (eventType === 'StreamStateChanged') {
        const state = eventData.outputState;
        if (state === 'OBS_WEBSOCKET_OUTPUT_STARTING') {
          panel.event('mainStarting', null, now());
        } else if (state === 'OBS_WEBSOCKET_OUTPUT_STOPPING') {
          panel.event('mainStopping', null, now());
        } else if (state === 'OBS_WEBSOCKET_OUTPUT_STOPPED') {
          panel.event('mainStopped', null, now());
        }
      } else if (
        eventType === 'VendorEvent' &&
        eventData.vendorName === 'aitum-multistream' &&
        eventData.eventType === 'output_stopped'
      ) {
        panel.event('outputStopped', eventData.eventData.name, now());
        later(poll, followMs / 6);
      }
      // Act on the news at once: a browser may slow the timer of a page that
      // has been hidden for a while, but not its socket.
      poll();
    }

    async function onMessage(from, { op, d }) {
      if (op === 0) {
        const auth = d.authentication;
        const authentication = auth
          ? await sha256((await sha256(password + auth.salt)) + auth.challenge)
          : undefined;
        from.send(
          JSON.stringify({
            op: 1,
            d: {
              rpcVersion: 1,
              authentication,
              eventSubscriptions: EVENT_OUTPUTS | EVENT_VENDORS,
            },
          }),
        );
      } else if (op === 2) {
        cancel(greeting);
        ready = true;
        error = '';
        poll();
      } else if (op === 5) {
        onEvent(d);
      } else if (op === 7) {
        const request = pending.get(d.requestId);
        if (!request) return;
        pending.delete(d.requestId);
        cancel(request.timer);
        // Refusals resolve with no data, so only silence counts as lost contact.
        request.resolve(d);
      }
    }

    function open() {
      const mine = new Socket(`ws://127.0.0.1:${usePort}`, 'obswebsocket.json');
      socket = mine;
      // A frozen OBS can accept the connection and then never say a word.
      greeting = later(() => mine.close(), timeoutMs);
      mine.onmessage = (m) => onMessage(mine, JSON.parse(m.data));
      mine.onclose = (e) => {
        if (mine !== socket) return;
        cancel(greeting);
        ready = false;
        // Retrying a refused password would only fill the OBS log.
        const refused = e?.code === 4009;
        if (refused) error = 'OBS refused the password.';
        for (const request of pending.values()) {
          cancel(request.timer);
          request.reject(new Error('connection closed'));
        }
        pending.clear();
        panel.disconnected();
        if (!closed && !refused) retry = later(open, pollMs * 2);
      };
    }

    open();
    const timer = setInterval(poll, pollMs);

    return {
      run,
      error: () => error,
      close() {
        closed = true;
        clearInterval(timer);
        cancel(retry);
        cancel(greeting);
        socket.close();
      },
    };
  }

  globalThis.MultistreamPanel = { ...globalThis.MultistreamPanel, connectObs };
})();
