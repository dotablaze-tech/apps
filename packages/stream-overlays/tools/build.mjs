// Builds dist/feed/: the four StreamElements custom-widget panes (HTML, CSS, JS, Fields), the
// default field values, one fieldData file per preset, a combined se-widget.json for the
// overlay API, and demo.html, a self-contained page that fakes StreamElements for previews.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { bundle } from './bundle.mjs';
import { FIELDS, fieldDefaults } from '../src/feed/fields.js';
import { PRESETS } from '../src/feed/presets.js';

const here = dirname(fileURLToPath(import.meta.url));
const src = join(here, '..', 'src', 'feed');
const out = join(here, '..', 'dist', 'feed');

export function buildFeed() {
  const html = readFileSync(join(src, 'widget.html'), 'utf8');
  const css = readFileSync(join(src, 'styles.css'), 'utf8');
  const js = bundle(join(src, 'index.js'));
  const fields = JSON.stringify(FIELDS, null, 2);
  const defaults = fieldDefaults();
  const presets = Object.fromEntries(
    Object.keys(PRESETS).map((name) => [name, { ...defaults, preset: name }]),
  );
  return { html, css, js, fields, defaults, presets };
}

const DEMO_DRIVER = readFileSync(join(here, 'demo-driver.js'), 'utf8');

function demoPage({ html, css, js }) {
  return `<!doctype html>
<html><head><meta charset="utf-8"><title>Feed demo</title>
<style>${css}
body.backdrop{background:#24384f}</style></head>
<body>${html}
<script>${js}</script>
<script>const FIELD_KEYS = ${JSON.stringify(Object.keys(FIELDS))};\n${DEMO_DRIVER}</script>
</body></html>
`;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const built = buildFeed();
  mkdirSync(join(out, 'presets'), { recursive: true });
  writeFileSync(join(out, 'widget.html'), built.html);
  writeFileSync(join(out, 'widget.css'), built.css);
  writeFileSync(join(out, 'widget.js'), built.js);
  writeFileSync(join(out, 'fields.json'), built.fields + '\n');
  writeFileSync(
    join(out, 'fieldData.json'),
    JSON.stringify(built.defaults, null, 2) + '\n',
  );
  for (const [name, data] of Object.entries(built.presets)) {
    writeFileSync(
      join(out, 'presets', `${name}.json`),
      JSON.stringify(data, null, 2) + '\n',
    );
  }
  writeFileSync(
    join(out, 'se-widget.json'),
    JSON.stringify({
      html: built.html,
      css: built.css,
      js: built.js,
      fields: built.fields,
    }) + '\n',
  );
  writeFileSync(join(out, 'demo.html'), demoPage(built));
  console.log(
    `built dist/feed (js ${Math.round(built.js.length / 1024)} KB, ${Object.keys(FIELDS).length} fields)`,
  );
}
