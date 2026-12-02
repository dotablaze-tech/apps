// The single field schema. The build writes it out as the widget's StreamElements "fields"
// JSON, and config.js reads its values as defaults, so a field is declared exactly once.
import { PRESETS, ALIGNS } from './presets.js';
import { THEMES } from './strategies/themes.js';
import { LAYOUTS } from './strategies/layouts.js';
import { DISPLAYS } from './strategies/displays.js';
import { TRANSITIONS } from './strategies/transitions.js';
import { DEFAULT_ORDER } from './providers/index.js';

const LOOK = 'Look';
const ITEMS = 'Items';
const LABELS = 'Labels';
const TIMING = 'Timing';
const COLORS = 'Custom colours';

const labelsOf = (registry) =>
  Object.fromEntries(
    Object.entries(registry).map(([k, v]) => [
      k,
      typeof v === 'string' ? v : v.label,
    ]),
  );
const fromPreset = (registry) => ({
  preset: 'From preset',
  ...labelsOf(registry),
});

const dropdown = (group, label, options, value) => ({
  type: 'dropdown',
  label,
  value,
  options,
  group,
});
const slider = (group, label, value, min, max, step = 1) => ({
  type: 'slider',
  label,
  value,
  min,
  max,
  step,
  group,
});
const checkbox = (group, label, value) => ({
  type: 'checkbox',
  label,
  value,
  group,
});
const text = (group, label, value) => ({ type: 'text', label, value, group });
const number = (group, label, value, min) => ({
  type: 'number',
  label,
  value,
  min,
  group,
});
const color = (group, label, value) => ({
  type: 'colorpicker',
  label,
  value,
  group,
});

export const FIELDS = {
  preset: dropdown(LOOK, 'Preset', labelsOf(PRESETS), 'christmas'),
  theme: dropdown(LOOK, 'Theme', fromPreset(THEMES), 'preset'),
  layout: dropdown(LOOK, 'Layout', fromPreset(LAYOUTS), 'preset'),
  display: dropdown(LOOK, 'Display mode', fromPreset(DISPLAYS), 'preset'),
  transition: dropdown(LOOK, 'Animation', fromPreset(TRANSITIONS), 'preset'),
  align: dropdown(
    LOOK,
    'Alignment in the source',
    fromPreset(ALIGNS),
    'preset',
  ),
  scale: slider(
    LOOK,
    'Size (%) — to go bigger, scale the source in OBS',
    100,
    40,
    100,
    5,
  ),

  showFollower: checkbox(ITEMS, 'Show latest follower', true),
  showSubscriber: checkbox(ITEMS, 'Show latest sub', true),
  showCheer: checkbox(ITEMS, 'Show latest cheer', true),
  showTip: checkbox(ITEMS, 'Show latest tip', true),
  showRaid: checkbox(ITEMS, 'Show latest raid', true),
  showSubGoal: checkbox(ITEMS, 'Show sub goal', true),
  showFollowerGoal: checkbox(ITEMS, 'Show follower goal', false),
  order: text(ITEMS, 'Order (comma separated)', DEFAULT_ORDER.join(',')),
  subGoalTarget: number(ITEMS, 'Sub goal target', 25, 1),
  followerGoalTarget: number(ITEMS, 'Follower goal target', 100, 1),

  wordLatest: text(LABELS, 'Word for the latest item', 'Latest'),
  wordNew: text(LABELS, 'Word for a new item', 'New'),
  wordGifted: text(LABELS, 'Word for a gifted sub', 'Gifted'),
  labelGiftbomb: text(LABELS, 'Label for a gift bomb', 'Gift bomb'),
  labelFollower: text(LABELS, 'Follower', 'follower'),
  labelSubscriber: text(LABELS, 'Sub', 'sub'),
  labelCheer: text(LABELS, 'Cheer', 'cheer'),
  labelTip: text(LABELS, 'Tip', 'tip'),
  labelRaid: text(LABELS, 'Raid', 'raid'),
  labelSubGoal: text(LABELS, 'Sub goal', 'Sub goal'),
  labelFollowerGoal: text(LABELS, 'Follower goal', 'Follower goal'),
  currency: text(LABELS, 'Currency symbol for tips', '$'),

  rotateSeconds: slider(TIMING, 'Seconds per item (0 = preset)', 0, 0, 120),
  eventTiming: dropdown(
    TIMING,
    'Update the feed',
    { afterAlert: 'After the alert finishes', immediate: 'Straight away' },
    'afterAlert',
  ),
  highlight: checkbox(TIMING, 'Flash when something new arrives', true),
  highlightSeconds: slider(TIMING, 'Flash length (s)', 3, 1, 10),
  holdSeconds: slider(
    TIMING,
    'Calm mode: stay solid after the flash (s)',
    2,
    0,
    20,
  ),
  idleOpacity: slider(
    TIMING,
    'Calm mode: panel opacity when idle (%)',
    25,
    0,
    100,
    5,
  ),
  showSeconds: slider(TIMING, 'Events-only mode: seconds on screen', 8, 3, 60),
  ignoreTests: checkbox(TIMING, 'Ignore test alerts from the editor', true),

  customColors: checkbox(
    COLORS,
    'Use these colours instead of the theme',
    false,
  ),
  colorPanel: color(COLORS, 'Panel', '#071A33'),
  panelOpacity: slider(COLORS, 'Panel opacity (%)', 84, 0, 100, 5),
  colorAccent: color(COLORS, 'Accent (labels, border, icon)', '#00F2FF'),
  colorName: color(COLORS, 'Names', '#FFFFFF'),
  colorBar: color(COLORS, 'Label bar', '#F20000'),
};

export function fieldDefaults() {
  return Object.fromEntries(
    Object.entries(FIELDS).map(([k, f]) => [k, f.value]),
  );
}
