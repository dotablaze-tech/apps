// A layout is a class on the feed root; styles.css owns the geometry for each one, and the
// view measures the rendered result, so layouts need no sizing code of their own.
export const LAYOUTS = {
  capsule: {
    label: 'Capsule (icon, label, name)',
    className: 'layout-capsule',
  },
  compact: { label: 'Compact (icon and name)', className: 'layout-compact' },
  text: { label: 'Text only (no panel)', className: 'layout-text' },
};
