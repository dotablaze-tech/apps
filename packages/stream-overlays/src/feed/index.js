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

window.addEventListener('onWidgetLoad', (obj) => {
  const detail = obj.detail || {};
  const cfg = resolveConfig(detail.fieldData);
  const view = createView(document.getElementById('feed'), cfg);
  const session = (detail.session && detail.session.data) || {};
  fontsReady().then(() => {
    feed = createFeed({ cfg, view, clock });
    feed.load(session);
  });
});

window.addEventListener('onEventReceived', (obj) => {
  if (!feed || !obj.detail) return;
  feed.event(obj.detail.listener || '', obj.detail.event || {});
});
