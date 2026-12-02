// "Latest X" providers: the session holds the most recent event, and each new event of the
// same kind replaces it.
export function makeLatest({ type, listener, icon, alertMs, extra }) {
  const item = (entry, cfg, word) =>
    entry && entry.name
      ? { type, icon, word, name: String(entry.name), extra: extra(entry, cfg) }
      : null;
  return {
    type,
    fromSession: (data, cfg) => item(data[listener], cfg, 'latest'),
    onEvent: (l, event, cfg) =>
      l === listener ? item(event, cfg, 'new') : null,
    alertMs: () => alertMs,
  };
}

const amount = (entry) => (entry.amount ? String(entry.amount) : '');

export function money(value, currency) {
  const n = Number(value);
  if (!Number.isFinite(n) || n <= 0) return '';
  return currency + (Number.isInteger(n) ? String(n) : n.toFixed(2));
}

// Alert lengths match the Winter Alerts AlertBox (SE duration per event).
export const follower = makeLatest({
  type: 'follower',
  listener: 'follower-latest',
  icon: 'follower',
  alertMs: 5000,
  extra: () => '',
});

export const cheer = makeLatest({
  type: 'cheer',
  listener: 'cheer-latest',
  icon: 'cheer',
  alertMs: 6000,
  extra: amount,
});

export const tip = makeLatest({
  type: 'tip',
  listener: 'tip-latest',
  icon: 'tip',
  alertMs: 6000,
  extra: (entry, cfg) => money(entry.amount, cfg.labels.currency),
});

export const raid = makeLatest({
  type: 'raid',
  listener: 'raid-latest',
  icon: 'raid',
  alertMs: 8000,
  extra: amount,
});
