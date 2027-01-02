// Runs the script inside overlay/index.html under node:vm with a minimal DOM, a stand-in
// Streamer.bot WebSocket and a manual clock, so no browser, OBS or network is needed.
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const html = readFileSync(
  new URL('../overlay/index.html', import.meta.url),
  'utf8',
);
const SCRIPT = html.match(/<script>([\s\S]*)<\/script>/)[1];

class Element {
  constructor(tag, classes = []) {
    this.tag = tag;
    this.style = {};
    this.children = [];
    this.parentElement = null;
    this.textContent = '';
    this.listeners = {};
    this.found = {};
    this.clientWidth = 744;
    this.clientHeight = 428;
    this.scrollWidth = 0;
    const set = new Set(classes);
    this.classList = {
      add: (...c) => c.forEach((x) => set.add(x)),
      remove: (...c) => c.forEach((x) => set.delete(x)),
      contains: (c) => set.has(c),
      toggle: (c, on) => (on ? set.add(c) : set.delete(c)),
    };
  }
  set innerHTML(v) {
    throw new Error(`innerHTML written: ${v}`);
  }
  set outerHTML(v) {
    throw new Error(`outerHTML written: ${v}`);
  }
  insertAdjacentHTML(_, v) {
    throw new Error(`insertAdjacentHTML called: ${v}`);
  }
  querySelector(s) {
    this.found[s] ??= new Element('div');
    if (s === '.slot')
      this.found[s].parentElement = this.querySelector('.frame');
    return this.found[s];
  }
  replaceChildren(...c) {
    this.children = c;
  }
  addEventListener(type, fn) {
    (this.listeners[type] ??= []).push(fn);
  }
  fire(type) {
    (this.listeners[type] ?? []).forEach((f) => f());
  }
}

// A page reload is a second boot with the same `store` and a later `at`.
// OBS first loads it at startup (`navigation: 'navigate'`), usually off screen.
export async function boot(
  search = '',
  { store = new Map(), at = 0, navigation = 'reload' } = {},
) {
  let now = at;
  let nextTimer = 1;
  const timers = new Map();
  const sockets = [];

  class Socket {
    constructor(url) {
      this.url = url;
      this.readyState = 0;
      this.sent = [];
      sockets.push(this);
    }
    send(text) {
      this.sent.push(JSON.parse(text));
    }
    close() {
      this.readyState = 3;
      this.onclose?.();
    }
  }

  const root = new Element('html');
  const so = root.querySelector('#so');
  so.classList.add('hide');
  const reel = root.querySelector('#reel');
  reel.classList.add('hide');
  const windowListeners = {};
  const context = vm.createContext({
    URLSearchParams,
    AbortController,
    console,
    location: { search, hostname: '127.0.0.1' },
    document: {
      body: new Element('body'),
      fonts: { ready: Promise.resolve() },
      querySelector: (s) => root.querySelector(s),
      createElement: (tag) => new Element(tag),
    },
    window: {
      addEventListener: (t, f) => (windowListeners[t] ??= []).push(f),
    },
    WebSocket: Socket,
    performance: { getEntriesByType: () => [{ type: navigation }] },
    localStorage: {
      getItem: (k) => store.get(k) ?? null,
      setItem: (k, v) => store.set(k, String(v)),
    },
    Date: { now: () => now },
    setTimeout: (fn, ms) => {
      timers.set(nextTimer, { fn, at: now + Math.max(0, ms || 0) });
      return nextTimer++;
    },
    clearTimeout: (id) => timers.delete(id),
  });
  vm.runInContext(SCRIPT, context);

  const settle = () => new Promise((r) => setImmediate(r));

  async function advance(ms) {
    const end = now + ms;
    for (;;) {
      await settle();
      const due = [...timers.entries()]
        .filter(([, t]) => t.at <= end)
        .sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
      if (!due) break;
      timers.delete(due[0]);
      now = due[1].at;
      due[1].fn();
    }
    now = end;
    await settle();
  }

  const socket = () => sockets.at(-1);
  const slot = (box) => box.querySelector('.slot');

  return {
    so,
    reel,
    sockets,
    socket,
    advance,
    text: (box, sel) => box.querySelector(sel).textContent,
    hidden: (box) => box.classList.contains('hide'),
    iframe: (box) => slot(box).children[0] ?? null,
    clipId: (box) => {
      const f = slot(box).children[0];
      return f ? new URL(f.src).searchParams.get('clip') : null;
    },
    async open() {
      socket().readyState = 1;
      socket().onopen();
      await settle();
    },
    // What Streamer.bot sends a subscriber for CPH.WebsocketBroadcastJson.
    async broadcast(payload) {
      socket().onmessage({
        data: JSON.stringify({
          event: { source: 'General', type: 'Custom' },
          data: payload,
        }),
      });
      await settle();
    },
    async obsVisible(visible) {
      windowListeners.obsSourceVisibleChanged.forEach((f) =>
        f({ detail: { visible } }),
      );
      await settle();
    },
  };
}

export const clip = (id, duration = 10) => ({
  id,
  title: `title ${id}`,
  duration,
  creator: 'someone',
  views: 1,
});

export const shoutout = (login, extra = {}) => ({
  kind: 'dz.clip',
  type: 'shoutout',
  reason: 'so',
  viewers: 0,
  user: { login, display: login.toUpperCase(), avatar: '', game: 'A Game' },
  clip: clip(`clip-${login}`),
  ...extra,
});

export const stop = { kind: 'dz.clip', type: 'stop' };

// Answers the reel's pending DoAction the way "Clip Reel - Fetch" does.
export const answerReel = (page, clips) => {
  const req = page.socket().sent.findLast((m) => m.request === 'DoAction');
  return page.broadcast({
    kind: 'dz.clip',
    type: 'reel',
    channel: req.args.channel,
    requestId: req.args.requestId,
    clips,
  });
};
