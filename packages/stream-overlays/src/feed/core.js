// DOM-free pieces of the feed: the item store and the rotation timer.

// Holds at most one item per type, always listed in the configured order.
export function createStore(order) {
  const items = new Map();
  const rank = (type) => order.indexOf(type);
  return {
    accepts: (type) => rank(type) >= 0,
    set(item) {
      if (rank(item.type) >= 0) items.set(item.type, item);
    },
    get: (type) => items.get(type),
    list: () => order.filter((t) => items.has(t)).map((t) => items.get(t)),
    size: () => items.size,
    // The item after `type` in rotation order, wrapping round; the first item if `type` is gone.
    next(type) {
      const list = this.list();
      if (!list.length) return null;
      const i = list.findIndex((it) => it.type === type);
      return list[(i + 1) % list.length];
    },
  };
}

// Calls onTick every intervalMs. Each tick is checked against the clock: a throttled or
// backgrounded browser that releases a batch of late timers at once must not flick through
// several items in a row.
export function createRotation({ clock, intervalMs, onTick }) {
  let timer = null;
  let shownAt = clock.now();
  const schedule = (ms) => {
    timer = clock.setTimeout(tick, Math.max(500, ms));
  };
  function tick() {
    if (clock.now() - shownAt >= intervalMs * 0.9) {
      shownAt = clock.now();
      onTick();
    }
    schedule(intervalMs - (clock.now() - shownAt));
  }
  return {
    // Restart the interval from now, e.g. after an event jumped the feed to a new item.
    restart() {
      clock.clearTimeout(timer);
      shownAt = clock.now();
      schedule(intervalMs);
    },
    stop() {
      clock.clearTimeout(timer);
      timer = null;
    },
  };
}
