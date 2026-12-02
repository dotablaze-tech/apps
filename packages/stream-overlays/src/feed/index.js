// StreamElements entry point: SE dispatches onWidgetLoad once with the overlay's field values
// and session data, then onEventReceived for every channel event.
import { resolveConfig } from './config.js';
import { createFeed } from './feed.js';
import { createView } from './view.js';

const clock = {
  now: () => Date.now(),
  setTimeout: (fn, ms) => window.setTimeout(fn, ms),
  clearTimeout: (handle) => window.clearTimeout(handle),
};

// Measure only once the fonts are in, or the capsule is sized for the fallback font.
function fontsReady() {
  const timeout = new Promise((resolve) => setTimeout(resolve, 3000));
  return Promise.race([document.fonts.ready, timeout])
    .then(() =>
      Promise.all([
        document.fonts.load('46px Anton'),
        document.fonts.load("800 22px 'Barlow Condensed'"),
      ]),
    )
    .catch(() => undefined);
}

let feed = null;
// Events that arrive while the fonts load are held, not dropped.
const early = [];

window.addEventListener('onWidgetLoad', (obj) => {
  const detail = obj.detail || {};
  const cfg = resolveConfig(detail.fieldData);
  const view = createView(document.getElementById('feed'), cfg);
  const session = (detail.session && detail.session.data) || {};
  fontsReady().then(() => {
    feed = createFeed({ cfg, view, clock });
    feed.load(session);
    early.splice(0).forEach(([listener, event]) => feed.event(listener, event));
    // The font stylesheet can register its faces after the first measure; size again when it does.
    document.fonts.addEventListener('loadingdone', () => feed.remeasure());
  });
});

window.addEventListener('onEventReceived', (obj) => {
  if (!obj.detail) return;
  const args = [obj.detail.listener || '', obj.detail.event || {}];
  if (feed) feed.event(...args);
  else early.push(args);
});
