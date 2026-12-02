// A theme is a set of CSS custom properties; styles.css reads only these, so a new theme is
// one more entry here and nothing else.
const BRAND = {
  '--panel': 'rgba(7,26,51,.84)',
  '--panel-border': 'rgba(0,242,255,.55)',
  '--icon-bg': 'linear-gradient(160deg,#00F2FF,#0079E6)',
  '--icon': '#ffffff',
  '--label': '#00F2FF',
  '--name': '#ffffff',
  '--extra': '#00F2FF',
  '--bar': '#F20000',
  '--track': 'rgba(255,255,255,.16)',
  '--fill': 'linear-gradient(90deg,#00B4FF,#00F2FF,#ffffff)',
  '--shadow': '0 8px 22px rgba(0,0,0,.45)',
  '--text-shadow': '0 2px 8px rgba(0,0,0,.65)',
  '--font-name': "'Anton', sans-serif",
  '--font-label': "'Barlow Condensed', sans-serif",
};

export const THEMES = {
  winter: {
    label: 'Winter (frosted highlight)',
    vars: {
      ...BRAND,
      '--hl-bg': 'linear-gradient(135deg,#ffffff,#d6f4ff 45%,#8cecff)',
      '--hl-label': '#0079E6',
      '--hl-name': '#071A33',
      '--hl-extra': '#0079E6',
    },
  },
  brand: {
    label: 'Dotablaze (navy and cyan)',
    vars: {
      ...BRAND,
      '--hl-bg': 'linear-gradient(135deg,#00F2FF,#0079E6)',
      '--hl-label': '#071A33',
      '--hl-name': '#ffffff',
      '--hl-extra': '#071A33',
    },
  },
  glass: {
    label: 'Glass (light)',
    vars: {
      ...BRAND,
      '--panel': 'rgba(255,255,255,.82)',
      '--panel-border': 'rgba(255,255,255,.95)',
      '--label': '#0079E6',
      '--name': '#071A33',
      '--extra': '#0079E6',
      '--track': 'rgba(7,26,51,.15)',
      '--text-shadow': 'none',
      '--hl-bg': 'linear-gradient(135deg,#071A33,#123a6b)',
      '--hl-label': '#00F2FF',
      '--hl-name': '#ffffff',
      '--hl-extra': '#00F2FF',
    },
  },
  mono: {
    label: 'Mono (neutral)',
    vars: {
      ...BRAND,
      '--panel': 'rgba(0,0,0,.55)',
      '--panel-border': 'rgba(255,255,255,.22)',
      '--icon-bg': 'rgba(255,255,255,.14)',
      '--label': '#c9d3df',
      '--extra': '#c9d3df',
      '--bar': '#ffffff',
      '--fill': '#ffffff',
      '--hl-bg': 'rgba(255,255,255,.92)',
      '--hl-label': '#3a4452',
      '--hl-name': '#000000',
      '--hl-extra': '#3a4452',
    },
  },
};

export function hexToRgba(hex, alpha) {
  const m = /^#?([0-9a-f]{6})$/i.exec(String(hex || '').trim());
  if (!m) return null;
  const n = parseInt(m[1], 16);
  return `rgba(${(n >> 16) & 255},${(n >> 8) & 255},${n & 255},${alpha})`;
}

// Optional per-overlay colour overrides from the "Custom colours" fields.
export function themeVars(themeName, colors) {
  const vars = { ...(THEMES[themeName] || THEMES.brand).vars };
  if (!colors) return vars;
  const panel = hexToRgba(colors.panel, colors.panelOpacity);
  if (panel) vars['--panel'] = panel;
  if (colors.accent) {
    vars['--label'] = colors.accent;
    vars['--extra'] = colors.accent;
    vars['--panel-border'] = colors.accent;
    vars['--icon-bg'] = colors.accent;
  }
  if (colors.name) vars['--name'] = colors.name;
  if (colors.bar) vars['--bar'] = colors.bar;
  return vars;
}
