// The feed: providers fill the store, the rotation walks it, events jump to the new item, and
// the display mode decides how visible all of that is. It touches the page only through
// `view`, so it runs in tests with a fake view and clock.
//
//   view:  { render(item, { instant }), measure(items), setHidden, setIdle, setHighlight }
//   clock: { now(), setTimeout(fn, ms), clearTimeout(handle) }
import { PROVIDERS } from './providers/index.js';
import { DISPLAYS } from './strategies/displays.js';
import { createStore, createRotation } from './core.js';
import { labelFor } from './config.js';

export function createFeed({ cfg, view, clock }) {
  const providers = cfg.order.map((type) => PROVIDERS[type]);
  const store = createStore(cfg.order);
  const timers = {
    after: (ms, fn) => clock.setTimeout(fn, ms),
    cancel: (handle) => clock.clearTimeout(handle),
  };
  const display = DISPLAYS[cfg.display].create(view, timers, cfg);
  const rotation = createRotation({
    clock,
    intervalMs: cfg.rotateMs,
    onTick: advance,
  });
  let current = null;

  const present = (item) => ({ ...item, label: labelFor(item, cfg.labels) });
  const remeasure = () => view.measure(store.list().map(present));

  function show(item, opts = {}) {
    current = item.type;
    view.render(present(item), opts);
  }

  function advance() {
    const next = store.next(current);
    if (next && next.type !== current) show(next);
  }

  function apply(updates) {
    updates.filter((u) => !u.quiet).forEach((u) => store.set(u));
    remeasure();
    const loud = updates.find((u) => !u.quiet);
    if (!loud) {
      if (updates.some((u) => u.type === current)) show(store.get(current));
      return;
    }
    show(loud);
    display.onNew();
    if (display.rotates) rotation.restart();
    // Once the moment has passed, "New follower" goes back to reading "Latest follower".
    if (loud.word !== 'latest' && loud.word !== 'giftbomb') {
      clock.setTimeout(() => {
        if (store.get(loud.type) !== loud) return;
        store.set({ ...loud, word: 'latest' });
        remeasure();
        if (current === loud.type) show(store.get(loud.type));
      }, cfg.highlightMs + cfg.holdMs);
    }
  }

  return {
    load(sessionData = {}) {
      providers.forEach((p) => {
        const item = p.fromSession(sessionData, cfg);
        if (item) store.set(item);
      });
      remeasure();
      display.start();
      const first = store.list()[0];
      if (first) show(first, { instant: true });
      if (display.rotates) rotation.restart();
    },

    // Returns true when the event will change the feed.
    event(listener, event) {
      // Emulated alerts from the StreamElements editor are flagged as tests; keep fake names out.
      if (
        cfg.ignoreTests &&
        (listener === 'event:test' || (event && event.isTest))
      )
        return false;
      if (listener === 'event:test' && event && event.listener && event.event) {
        return this.event(event.listener, { ...event.event, isTest: true });
      }
      const updates = [];
      let delay = 0;
      for (const p of providers) {
        const item = p.onEvent(listener, event, cfg, store.get(p.type));
        if (!item) continue;
        // Counts are stored at once so back-to-back events (a gift bomb's recipients) each add
        // to the previous total; only what is shown waits for the alert.
        if (item.quiet) store.set(item);
        updates.push(item);
        delay = Math.max(delay, p.alertMs(event));
      }
      if (!updates.length) return false;
      clock.setTimeout(
        () => apply(updates),
        cfg.eventTiming === 'immediate' ? 0 : delay,
      );
      return true;
    },

    stop() {
      rotation.stop();
    },

    remeasure,

    // For tests and the demo page.
    items: () => store.list().map(present),
    current: () => current,
  };
}
