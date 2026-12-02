// Turns StreamElements fieldData into one validated config object. Unknown or blank values
// fall back to the field default, and look choices fall back to the preset, so a half-filled
// or outdated overlay still renders.
import { fieldDefaults } from './fields.js';
import { PRESETS, ALIGNS } from './presets.js';
import { THEMES } from './strategies/themes.js';
import { LAYOUTS } from './strategies/layouts.js';
import { DISPLAYS } from './strategies/displays.js';
import { TRANSITIONS } from './strategies/transitions.js';
import { PROVIDERS } from './providers/index.js';

const has = (obj, key) => Object.prototype.hasOwnProperty.call(obj, key);

const clamp = (v, lo, hi, fallback) => {
  const n = Number(v);
  return Number.isFinite(n) ? Math.min(hi, Math.max(lo, n)) : fallback;
};

const SHOW = {
  follower: 'showFollower',
  subscriber: 'showSubscriber',
  cheer: 'showCheer',
  tip: 'showTip',
  raid: 'showRaid',
  subGoal: 'showSubGoal',
  followerGoal: 'showFollowerGoal',
};

export function parseOrder(value) {
  const seen = new Set();
  const listed = String(value || '')
    .split(',')
    .map((s) => s.trim())
    .filter((k) => has(PROVIDERS, k) && !seen.has(k) && seen.add(k));
  // Types left out of the list still get a slot, at the end, so enabling one always shows it.
  return [...listed, ...Object.keys(PROVIDERS).filter((k) => !seen.has(k))];
}

export function resolveConfig(fieldData = {}) {
  const f = fieldDefaults();
  for (const [k, v] of Object.entries(fieldData || {})) {
    if (has(f, k) && v !== undefined && v !== null && v !== '') f[k] = v;
  }
  const presetName = has(PRESETS, f.preset) ? f.preset : 'christmas';
  const preset = PRESETS[presetName];
  const pick = (key, registry) =>
    f[key] !== 'preset' && has(registry, f[key]) ? f[key] : preset[key];

  const rotate =
    Number(f.rotateSeconds) > 0
      ? clamp(f.rotateSeconds, 5, 600, 25)
      : preset.rotateSeconds;
  const order = parseOrder(f.order).filter((type) => f[SHOW[type]] !== false);

  return {
    preset: presetName,
    theme: pick('theme', THEMES),
    layout: pick('layout', LAYOUTS),
    display: pick('display', DISPLAYS),
    transition: pick('transition', TRANSITIONS),
    align: pick('align', ALIGNS),
    scale: clamp(f.scale, 40, 100, 100) / 100,
    order,
    goals: {
      subscriber: clamp(f.subGoalTarget, 1, 1e7, 25),
      follower: clamp(f.followerGoalTarget, 1, 1e9, 100),
    },
    labels: {
      latest: String(f.wordLatest),
      new: String(f.wordNew),
      gifted: String(f.wordGifted),
      giftbomb: String(f.labelGiftbomb),
      follower: String(f.labelFollower),
      subscriber: String(f.labelSubscriber),
      cheer: String(f.labelCheer),
      tip: String(f.labelTip),
      raid: String(f.labelRaid),
      subGoal: String(f.labelSubGoal),
      followerGoal: String(f.labelFollowerGoal),
      currency: String(f.currency),
    },
    rotateMs: rotate * 1000,
    eventTiming: f.eventTiming === 'immediate' ? 'immediate' : 'afterAlert',
    highlight: f.highlight !== false,
    highlightMs: clamp(f.highlightSeconds, 1, 10, 3) * 1000,
    holdMs: clamp(f.holdSeconds, 0, 20, 2) * 1000,
    idleOpacity: clamp(f.idleOpacity, 0, 100, 25) / 100,
    showMs: clamp(f.showSeconds, 3, 60, 8) * 1000,
    ignoreTests: f.ignoreTests !== false,
    colors: f.customColors
      ? {
          panel: f.colorPanel,
          panelOpacity: clamp(f.panelOpacity, 0, 100, 84) / 100,
          accent: f.colorAccent,
          name: f.colorName,
          bar: f.colorBar,
        }
      : null,
  };
}

export function labelFor(item, labels) {
  if (item.progress) return labels[item.type] || item.type;
  if (item.word === 'giftbomb') return labels.giftbomb;
  return `${labels[item.word] || labels.latest} ${labels[item.type] || item.type}`;
}
