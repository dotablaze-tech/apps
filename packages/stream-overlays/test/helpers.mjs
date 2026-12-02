// A manual clock: timers fire only when a test advances time.
export function fakeClock(start = 1_000_000) {
  let now = start;
  let seq = 0;
  const timers = new Map();
  return {
    now: () => now,
    setTimeout(fn, ms) {
      const id = ++seq;
      timers.set(id, { at: now + Math.max(0, ms), fn });
      return id;
    },
    clearTimeout(id) {
      timers.delete(id);
    },
    advance(ms) {
      const end = now + ms;
      for (;;) {
        const due = [...timers.entries()]
          .filter(([, t]) => t.at <= end)
          .sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        timers.delete(due[0]);
        now = due[1].at;
        due[1].fn();
      }
      now = end;
    },
    // Lets every timer that is already late fire at once, as a throttled browser tab does.
    burst(ms) {
      now += ms;
      const late = [...timers.entries()].filter(([, t]) => t.at <= now);
      late.forEach(([id, t]) => {
        timers.delete(id);
        t.fn();
      });
    },
  };
}

export function fakeView() {
  const log = [];
  const state = { hidden: false, idle: false, highlight: false, width: 0 };
  return {
    log,
    state,
    render(item, opts = {}) {
      log.push({ ...item, instant: !!opts.instant });
    },
    measure(items) {
      state.width = items.length;
    },
    setHidden: (on) => (state.hidden = on),
    setIdle: (on) => (state.idle = on),
    setHighlight: (on) => (state.highlight = on),
  };
}

export const SESSION = {
  'follower-latest': { name: 'TheIsaiahIG' },
  'subscriber-latest': { name: 'Sh8dowR3alm', amount: 3 },
  'cheer-latest': { name: 'XtinaNugget', amount: 600 },
  'tip-latest': { name: '', amount: 0 },
  'raid-latest': { name: 'Foxy1in', amount: 2 },
  'subscriber-total': { count: 18 },
  'follower-total': { count: 87 },
};
