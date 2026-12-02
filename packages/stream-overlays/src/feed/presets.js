// A preset is a named starting point. Every look field whose value is "preset" (and a rotation
// of 0) takes the preset's value, so switching presets restyles the whole feed while any field
// set explicitly in the editor still wins.
export const PRESETS = {
  christmas: {
    label: 'Christmas (winter)',
    theme: 'winter',
    layout: 'capsule',
    display: 'calm',
    transition: 'slide',
    align: 'center',
    rotateSeconds: 25,
  },
  main: {
    label: 'Main (evergreen)',
    theme: 'brand',
    layout: 'capsule',
    display: 'calm',
    transition: 'slide',
    align: 'center',
    rotateSeconds: 25,
  },
  irl: {
    label: 'IRL (phone)',
    theme: 'brand',
    layout: 'compact',
    display: 'events',
    transition: 'fade',
    align: 'left',
    rotateSeconds: 20,
  },
  minimal: {
    label: 'Minimal (text only)',
    theme: 'mono',
    layout: 'text',
    display: 'always',
    transition: 'fade',
    align: 'center',
    rotateSeconds: 30,
  },
};

export const ALIGNS = {
  center: 'Centre',
  left: 'Left',
  right: 'Right',
};
