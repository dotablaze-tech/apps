// Decides what each platform's row says and what OBS should be told, from what OBS reports.
// A classic script with no imports, so the page also works when opened as a local file.
(() => {
  const START_TIMEOUT_MS = 30000;
  const STOP_TIMEOUT_MS = 10000;
  const RESEND_MS = 2000;
  const STALL_MS = 5000;
  const STALE_MS = 4000;
  // If Twitch stops before another output has sent its first data, OBS leaves
  // that output "active" and deaf to every later stop. Stop all therefore holds
  // Twitch back while a platform is still connecting, but not for long.
  const STOP_HOLD_MS = 10000;
  // A failed Twitch start can end without a word from OBS, so a start is only
  // waited for so long. First: for OBS to announce one the panel asked for,
  // counted from Start all, or from the Stop all that cancels it.
  const ANNOUNCE_MS = 30000;
  // Then: for an announced start to connect. Over twice a slow TCP connect
  // plus the 30 s OBS allows each read while signing in to the server. A
  // platform cancelled while connecting is watched for just as long.
  const CONNECT_MS = 120000;
  // After this long without contact, a Stop all not yet seen obeyed is dropped:
  // it must not stop a stream started much later.
  const FORGET_MS = 120000;
  // Aitum edits a list shared by its outputs, without a lock, as each one stops,
  // and two at once can crash OBS. So its outputs are stopped one at a time: the
  // next when this one has been off for a moment, or has not stopped in time.
  const STOP_TURN_MS = 4000;
  const STOP_SETTLE_MS = 500;
  const MAIN_NAMES = ['simple_stream', 'adv_stream', 'rtmp multitrack video'];
  const OUTPUT_PREFIX = {
    false: 'aitum_multi_output_',
    true: 'vertical_canvas_stream_',
  };

  const newRow = () => ({
    active: false,
    reconnecting: false,
    bytes: 0,
    sampled: false,
    seenAt: 0, // last time it was not already active
    risenAt: null,
    sending: false,
    wasLive: false,
    askedAt: null,
    openAt: null, // asked to start, and not yet seen to connect or give up
    cancelled: false, // Stop all pressed while it was still open
    stopAt: null,
    stopSentAt: null,
    askedOffAt: null, // when OBS was first asked to stop it
    failed: null,
  });

  function sample(row, status, now) {
    row.active = Boolean(status?.active);
    row.reconnecting = row.active && Boolean(status.reconnecting);
    const bytes = row.active ? (status.bytes ?? 0) : 0;
    // A single reading proves nothing: a stalled output keeps its count.
    if (!row.sampled || !row.active) {
      row.seenAt = now;
      row.risenAt = null;
    } else if (bytes > row.bytes) {
      row.risenAt = now;
    }
    row.sampled = true;
    row.bytes = bytes;
    // "active" is not enough: OBS reports it before the first byte has left.
    row.sending =
      row.active &&
      !row.reconnecting &&
      row.risenAt !== null &&
      now - row.risenAt < STALL_MS;
    if (row.sending) {
      row.wasLive = true;
      row.askedAt = null;
      row.failed = null;
    }
    if (!row.active) row.stopSentAt = row.askedOffAt = row.stopAt = null;
  }

  function createPanel({ targets, graceMs = 60000 }) {
    const main = { id: 'twitch', label: 'Twitch', ...newRow() };
    const rows = targets.map((t) => ({ ...t, ...newRow() }));
    let others = [];
    let configured = null;
    let updatedAt = null;
    let heardAt = null; // like updatedAt, but kept across a lost connection
    let unconfirmed = false; // a Stop all was dropped without being seen done
    let starting = null; // Start all, waiting for Twitch before the others
    let pending = null; // a Twitch start with no outcome yet
    let stopMain = false; // a stop still to be applied to Twitch
    let stopAllAt = null;
    let reconnectSince = null;
    let mainStopping = false; // OBS announces only deliberate stops
    let alert = null;
    let duplicates = false;
    let turn = null; // the Aitum output now being stopped

    const outputName = (row) => {
      const entry = configured?.find((c) => c.name === row.name);
      return entry ? OUTPUT_PREFIX[Boolean(entry.vertical)] + row.name : null;
    };

    const due = (row, now) =>
      row.stopSentAt === null || now - row.stopSentAt >= RESEND_MS;

    function send(row, action, now, actions) {
      if (!due(row, now)) return;
      row.stopSentAt = now;
      row.askedOffAt ??= now;
      actions.push(action);
    }

    // Aitum's outputs are only collected here; stopNext sends them in turn.
    function stop(row, action, now, actions, queue) {
      row.stopAt ??= now;
      row.askedAt = row.openAt = null;
      row.cancelled = false;
      row.wasLive = false;
      if (action.name?.startsWith(OUTPUT_PREFIX.false)) {
        queue.push({ row, action });
      } else send(row, action, now, actions);
    }

    function stopNext(queue, now, actions) {
      const over =
        turn &&
        (now - turn.at >= STOP_TURN_MS ||
          (turn.offAt !== null && now - turn.offAt >= STOP_SETTLE_MS));
      if (over) turn = null;
      if (turn) return;
      // Never asked first, then the longest ago, so one that hangs goes last.
      const [next] = queue
        .filter(({ row }) => due(row, now))
        .sort((a, b) => (a.row.stopSentAt ?? 0) - (b.row.stopSentAt ?? 0));
      if (!next) return;
      send(next.row, next.action, now, actions);
      turn = { name: next.action.name, at: now, offAt: null };
    }

    function expire(now) {
      const limit = pending?.announced ? CONNECT_MS : ANNOUNCE_MS;
      if (pending && now - pending.at > limit) pending = null;
      for (const row of rows) {
        if (row.openAt === null || now - row.openAt <= CONNECT_MS) continue;
        // One that is on, and only waits for Twitch, is still to be stopped.
        if (row.active && row.cancelled) continue;
        row.openAt = null;
        row.cancelled = false;
      }
    }

    function forgetStop() {
      const all = [main, ...rows, ...others];
      if (stopAllAt === null && !stopMain && !all.some((r) => r.cancelled)) {
        return;
      }
      unconfirmed = true;
      stopAllAt = turn = null;
      stopMain = false;
      for (const row of all) {
        row.cancelled = false;
        row.openAt = row.stopAt = row.stopSentAt = row.askedOffAt = null;
      }
    }

    const connecting = () => pending !== null && !pending.connected;

    const holdTwitch = (now) =>
      stopAllAt !== null &&
      now - stopAllAt < STOP_HOLD_MS &&
      rows.some((r) => r.askedAt !== null || (r.active && r.bytes === 0));

    function update(snapshot, now) {
      const actions = [];
      if (heardAt !== null && now - heardAt > FORGET_MS) forgetStop();
      updatedAt = heardAt = now;
      configured = snapshot.configured;
      expire(now);

      // Call before the next sample: it marks a row that went quiet although
      // nobody asked it to.
      const track = (row, status, deliberate) => {
        const asked = deliberate || row.stopAt !== null || stopAllAt !== null;
        sample(row, status, now);
        if (row.active || !row.wasLive) return;
        row.wasLive = false;
        if (!asked) row.failed = 'stopped, but not by this panel';
      };

      track(main, snapshot.main, mainStopping);
      if (main.sending) pending = null;
      reconnectSince = main.reconnecting ? (reconnectSince ?? now) : null;
      // A stop announced by OBS counts at once: the others can then finish
      // cleanly while the shared encoders are still running.
      const mainGone =
        !main.active ||
        mainStopping ||
        (reconnectSince !== null && now - reconnectSince >= graceMs);

      const streaming = snapshot.outputs.filter(
        (o) => o.service && !MAIN_NAMES.includes(o.name),
      );
      duplicates =
        new Set(streaming.map((o) => o.name)).size < streaming.length &&
        streaming.some((o) => o.active);
      const claimed = new Set();
      for (const row of rows) {
        const name = outputName(row);
        claimed.add(name);
        track(
          row,
          streaming.find((o) => o.name === name),
          false,
        );
        if (row.active && !row.cancelled) row.openAt = null;
        if (row.askedAt !== null && now - row.askedAt > START_TIMEOUT_MS) {
          row.askedAt = null;
          row.failed = 'no connection after 30 s; check OBS for an open box';
        }
      }
      others = streaming
        .filter((o) => !claimed.has(o.name) && o.active)
        .map((o) => {
          const known = others.find((p) => p.name === o.name);
          const row = known ?? { name: o.name, label: o.name, ...newRow() };
          sample(row, o, now);
          return row;
        });

      if (starting) {
        if (main.sending) {
          for (const row of rows) {
            if (row.active || !outputName(row)) continue;
            row.askedAt = row.openAt = now;
            actions.push({ type: 'startOutput', name: row.name });
          }
          starting = null;
        } else if (now - starting.at > START_TIMEOUT_MS) {
          // Only take back a Twitch stream that this Start all asked for.
          if (starting.ownsMain) {
            main.failed = 'did not connect in 30 s';
            stopMain = true;
          }
          starting = null;
        }
      }

      // Counted from the first request, not from when it joined the queue.
      const stuck = (r) =>
        r.askedOffAt !== null && now - r.askedOffAt > STOP_TIMEOUT_MS;
      if (turn && turn.offAt === null) {
        const on = [...rows, ...others].some(
          (r) => r.active && (outputName(r) ?? r.name) === turn.name,
        );
        if (!on) turn.offAt = now;
      }
      // Stopping another output while Twitch is still connecting leaves that
      // Twitch stream sending nothing, deaf to stop, until OBS is restarted.
      if (pending && main.active) pending.connected = true;
      // Asked to stop and not yet off. That outlasts a Stop all which a new
      // Twitch start has ended.
      const owed = (r) => r.cancelled || (r.stopAt !== null && !stuck(r));

      // The other platforms never outlive Twitch. This is checked on every
      // update, not only when Twitch changes, because an output that was still
      // connecting ignores a stop and can come up later.
      const stopOthers = mainGone || stopAllAt !== null;
      const live = [...rows, ...others].filter((r) => r.active);
      // One already told to stop is not news: a stuck one stays active.
      const fresh = live.filter((r) => r.stopAt === null);
      if (mainGone && stopAllAt === null && fresh.length && !connecting()) {
        const names = new Set([
          ...(alert?.names ?? []),
          ...fresh.map((r) => r.label),
        ]);
        alert = { names: [...names] };
        starting = null;
      }
      const queue = [];
      for (const row of live) {
        if (connecting() || (!stopOthers && !owed(row))) continue;
        const action = { type: 'stopOutput', name: outputName(row) };
        if (!action.name) action.name = row.name;
        stop(row, action, now, actions, queue);
      }
      stopNext(queue, now, actions);

      // After the others: the hold below depends on what is still unsent.
      if (stopMain) {
        if (!main.active) {
          if (!pending) stopMain = false;
        } else if (!holdTwitch(now)) {
          stop(main, { type: 'stopMain' }, now, actions);
        }
      }

      // An output that will not stop is reported, but must not keep Stop all
      // in force for everything started afterwards.
      const waiting = (r) => r.askedAt !== null || (r.active && !stuck(r));
      if (stopAllAt !== null && !stopMain && !main.active) {
        if (![...rows, ...others].some(waiting)) stopAllAt = null;
      }

      const on = main.active || [...rows, ...others].some((r) => r.active);
      if (!on && !pending) unconfirmed = false;
      return actions;
    }

    function startAll(now) {
      stopAllAt = alert = null;
      stopMain = unconfirmed = false;
      for (const row of [main, ...rows]) {
        row.failed = row.openAt = null;
        row.cancelled = false;
      }
      // A stop still waiting its turn is withdrawn with the rest.
      for (const row of [...rows, ...others]) {
        if (row.stopSentAt === null) row.stopAt = null;
      }
      for (const row of rows) {
        if (configured && !outputName(row)) {
          row.failed = `no output named "${row.name}" in Aitum Multistream`;
        }
      }
      if (!configured) {
        for (const row of rows) row.failed = 'Aitum Multistream not found';
      }
      expire(now);
      // A stream someone else is starting is not this Start all's to take back.
      starting = {
        at: now,
        ownsMain: !main.active && (!pending?.announced || pending.ours),
      };
      if (main.active) return [];
      mainStopping = false;
      // Asked again while connecting, OBS starts the same output a second time
      // and both attempts fail. So an announced start is waited for instead.
      if (pending?.announced) {
        pending.waited = true;
        return [];
      }
      pending = { at: now, announced: false };
      return [{ type: 'startMain' }];
    }

    function stopAll(now) {
      starting = alert = null;
      unconfirmed = false;
      // Pressing again must not lengthen either wait.
      stopAllAt ??= now;
      stopMain = true;
      expire(now);
      if (pending && !pending.announced && !pending.cancelled) {
        pending.at = now;
        pending.cancelled = true;
      }
      for (const row of [main, ...rows]) row.failed = null;
      for (const row of rows) {
        if (row.openAt !== null && !row.active) row.cancelled = true;
      }
      const actions = [];
      if (main.active && !holdTwitch(now)) {
        stop(main, { type: 'stopMain' }, now, actions);
      }
      const queue = [];
      for (const row of [...rows, ...others]) {
        if (!row.active) continue;
        if (connecting()) {
          // Stopped later; remembered in case Twitch is started again first.
          row.cancelled = true;
          row.openAt ??= now;
          continue;
        }
        const name = outputName(row) ?? row.name;
        stop(row, { type: 'stopOutput', name }, now, actions, queue);
      }
      stopNext(queue, now, actions);
      return actions;
    }

    function event(type, detail, now) {
      expire(now);
      if (type === 'mainStopping') {
        mainStopping = true;
      } else if (type === 'mainStarting') {
        mainStopping = false;
        // Unless it is the announcement still awaited, someone started this in
        // OBS, and a stop asked for earlier does not apply to it.
        if (!pending || pending.announced) {
          stopMain = false;
          stopAllAt = null;
        }
        // Ours if it is the announcement this panel was waiting for.
        const ours = pending !== null && !pending.announced;
        pending = { at: now, announced: true, ours };
        main.failed = null;
      } else if (type === 'mainStopped') {
        if (pending && !stopMain && !main.wasLive) {
          main.failed = 'could not connect';
          starting = null;
        }
        pending = null;
      } else if (type === 'outputStopped') {
        const row = rows.find((r) => outputName(r) === detail);
        if (!row) return;
        if (row.askedAt !== null) {
          row.askedAt = null;
          row.failed = 'could not connect';
        }
        row.openAt = null;
        row.cancelled = false;
      }
    }

    // Nothing learnt before the gap can be trusted. A half-finished Start all
    // must not resume by itself after one. A start still unaccounted for is
    // kept, so that a Stop all still applies to it.
    function disconnected() {
      updatedAt = null;
      starting = null;
      mainStopping = false;
      for (const row of [main, ...rows, ...others]) {
        row.askedAt = row.risenAt = null;
        row.sampled = false;
      }
    }

    function stateOf(row, now, connected) {
      if (!connected) return ['unknown', ''];
      if (row.stopAt !== null) return ['stopping', ''];
      if (stopAllAt !== null && row === main && row.active && stopMain) {
        return ['stopping', 'waiting for the other platforms first'];
      }
      if (row.cancelled) {
        return row.active
          ? ['stopping', 'stopped once Twitch has connected']
          : ['stopping', 'still connecting; stopped once it connects'];
      }
      if (row.reconnecting) return ['reconnecting', ''];
      if (row.sending) return ['live', ''];
      if (row.active) {
        // Also one that was already stalled when first seen, but not one only
        // just seen again after contact returned.
        const quiet = now - (row.risenAt ?? row.seenAt) >= STALL_MS;
        return quiet && (row.wasLive || row.bytes > 0)
          ? ['stalled', 'connected but sending nothing']
          : ['starting', ''];
      }
      if (row === main && pending) {
        if (stopMain) {
          return ['stopping', 'still connecting; stopped once it connects'];
        }
        return [
          'starting',
          pending.waited
            ? 'OBS was already connecting, so it was not asked again'
            : '',
        ];
      }
      if (row.askedAt !== null || (starting && row !== main && !row.failed)) {
        return ['starting', ''];
      }
      return row.failed ? ['failed', row.failed] : ['off', ''];
    }

    function view(now) {
      expire(now);
      const connected = updatedAt !== null && now - updatedAt < STALE_MS;
      // Extra outputs stay listed without contact: vanishing would read as off.
      const shown = [main, ...rows, ...others].map((row) => {
        const [state, detail] = stateOf(row, now, connected);
        return { id: row.id ?? row.name, label: row.label, state, detail };
      });
      const warnings = [];
      const all = [main, ...rows, ...others];
      const liveNames = [...rows, ...others]
        .filter((r) => r.active)
        .map((r) => r.label);

      if (!connected) {
        warnings.push(
          'No contact with OBS. Anything that was live may still be live: check OBS.',
        );
      } else {
        // A stop by hand while Twitch connects leaves Twitch sending nothing.
        const held = connecting();
        for (const r of all) {
          const asked = r.askedOffAt;
          if (asked === null || now - asked <= STOP_TIMEOUT_MS) continue;
          const advice = held
            ? 'Do not stop it in OBS while Twitch is connecting.'
            : 'Stop it in OBS now, one output at a time.';
          warnings.push(
            r.bytes === 0
              ? `${r.label} is stuck in OBS, sending nothing. Restart OBS to clear it.`
              : `${r.label} did not stop. ${advice}`,
          );
        }
        // Not yet asked of OBS: sent as soon as Twitch is no longer connecting.
        const queued = [...rows, ...others]
          .filter((r) => held && r.active && r.askedOffAt === null)
          .filter((r) => r.cancelled || r.stopAt !== null)
          .map((r) => r.label);
        if (queued.length) {
          const them = queued.length > 1 ? 'them' : 'it';
          warnings.push(
            `${queued.join(', ')} still on. The panel stops ${them} once Twitch has ` +
              `connected or failed. Do not stop ${them} in OBS now.`,
          );
        }
        if (alert) {
          warnings.push(
            `Twitch was not live, so the panel stopped ${alert.names.join(', ')}.`,
          );
        }
        // A stuck output sends nothing and has its own warning.
        const alone = main.active
          ? []
          : [...rows, ...others]
              .filter((r) => r.active && !(r.stopAt !== null && r.bytes === 0))
              .map((r) => r.label);
        if (alone.length) {
          const are = alone.length > 1 ? 'are' : 'is';
          warnings.push(
            pending
              ? `Twitch is still connecting. ${alone.join(', ')} ${are} live without it.`
              : `${alone.join(', ')} ${are} live without Twitch.`,
          );
        }
        if (reconnectSince !== null && liveNames.length) {
          const left = Math.ceil((graceMs - (now - reconnectSince)) / 1000);
          warnings.push(
            `Twitch is reconnecting but ${liveNames.join(', ')} still live. ` +
              `Stopping ${liveNames.length > 1 ? 'them' : 'it'} in ${Math.max(left, 0)} s.`,
          );
        }
        if (duplicates) {
          warnings.push(
            'Two outputs share a name, so the panel cannot control both. Check OBS.',
          );
        }
      }

      if (unconfirmed) {
        warnings.push('Stop all was not confirmed. Check OBS.');
      }

      const busy = ['starting', 'live', 'reconnecting', 'stalled', 'stopping'];
      return {
        connected,
        rows: shown,
        warnings,
        unconfirmed: connected && unconfirmed,
        canStart:
          connected &&
          !starting &&
          stopAllAt === null &&
          reconnectSince === null &&
          shown.some((r) => !busy.includes(r.state)),
        canStop: connected,
      };
    }

    // All platforms may be live, with Start all disabled, so the warning needs a
    // way out other than Stop all.
    const dismiss = () => (unconfirmed = false);

    return { update, startAll, stopAll, dismiss, event, disconnected, view };
  }

  globalThis.MultistreamPanel = { ...globalThis.MultistreamPanel, createPanel };
})();
