// Podium state and message handling, with no DOM, so node --test can load it.

export const KIND = 'dz.podium';

export const PLACES = [
  { place: 1, medal: '\u{1F947}', label: '1st', word: 'FIRST' },
  { place: 2, medal: '\u{1F948}', label: '2nd', word: 'SECOND' },
  { place: 3, medal: '\u{1F949}', label: '3rd', word: 'THIRD' },
];

export const emptyState = () => ({ 1: null, 2: null, 3: null });

// Streamer.bot wraps a WebsocketBroadcastJson payload as General.Custom, sometimes as a
// JSON string and sometimes nested under data, so unwrap a few levels.
export function unwrap(message) {
  let p =
    message &&
    message.event &&
    message.event.source === 'General' &&
    message.event.type === 'Custom'
      ? message.data
      : message;
  for (let i = 0; i < 3 && p; i++) {
    if (typeof p === 'string') {
      try {
        p = JSON.parse(p);
      } catch {
        return null;
      }
    }
    if (p && p.kind === KIND) return p;
    p = p && p.data;
  }
  return null;
}

function cleanUser(user) {
  if (!user || typeof user !== 'object') return null;
  const display = String(user.display || user.login || '').trim();
  if (!display) return null;
  return {
    login: String(user.login || display).toLowerCase(),
    display,
    avatar: typeof user.avatar === 'string' ? user.avatar : '',
  };
}

function fromList(list) {
  const state = emptyState();
  if (!Array.isArray(list)) return state;
  for (const entry of list) {
    const place = Number(entry && entry.place);
    if (state[place] !== undefined) state[place] = cleanUser(entry.user);
  }
  return state;
}

// Streamer.bot is the source of truth: every claim, state and reset message carries the
// whole podium, so a reloaded or late overlay never has to merge partial updates.
export function reduce(state, payload) {
  if (!payload || payload.kind !== KIND) return state;
  switch (payload.type) {
    case 'reset':
      return emptyState();
    case 'state':
    case 'claim':
      return fromList(payload.podium);
    default:
      return state;
  }
}

export function rows(state) {
  return PLACES.map((p) => ({ ...p, user: state[p.place] || null }));
}

export const isEmpty = (state) => PLACES.every((p) => !state[p.place]);
