import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createObs } from './stand-in.mjs';

// Just enough of a page for panel/page.js to draw into and to be clicked.
const element = () => ({
  children: [],
  dataset: {},
  textContent: '',
  hidden: false,
  disabled: false,
  append(...nodes) {
    this.children.push(...nodes);
  },
  replaceChildren(...nodes) {
    this.children = nodes;
  },
});

const wait = () => new Promise((resolve) => setTimeout(resolve, 600));

test('the dock offers to dismiss an unconfirmed Stop all', async (t) => {
  const obs = createObs({ password: 'stand-in-password' });
  const elements = {};
  const el = (id) => (elements[id] ??= element());
  const intervals = [];
  const real = { setInterval, now: Date.now };
  let skew = 0;
  Object.assign(globalThis, {
    document: { getElementById: el, createElement: element },
    location: { search: '' },
    localStorage: { getItem: () => 'stand-in-password', setItem() {} },
    WebSocket: obs.Socket,
    setInterval: (...args) => {
      const id = real.setInterval(...args);
      intervals.push(id);
      return id;
    },
  });
  Date.now = () => real.now() + skew;
  t.after(() => {
    intervals.forEach(clearInterval);
    Date.now = real.now;
    globalThis.setInterval = real.setInterval;
  });
  el('dismiss').hidden = true;
  await import('../panel/page.js');
  const warnings = () => el('warnings').children.map((n) => n.textContent);

  await wait();
  el('start').onclick();
  await wait();
  await wait();
  obs.frozen = true;
  el('stop').onclick();
  skew = 130000;
  // Long enough for the silent connection to be given up and made again.
  await wait();
  obs.frozen = false;
  for (let i = 0; i < 12 && el('dismiss').hidden; i++) await wait();
  assert.equal(el('dismiss').hidden, false);
  assert.deepEqual(warnings(), ['Stop all was not confirmed. Check OBS.']);

  el('dismiss').onclick();
  assert.equal(el('dismiss').hidden, true);
  assert.deepEqual(warnings(), []);
});
