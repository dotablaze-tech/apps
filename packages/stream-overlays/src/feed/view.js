// Everything that touches the page. Geometry comes from styles.css (per layout); this file
// only builds nodes, measures them and hands swaps to the chosen transition.
import { iconSvg } from './icons.js';
import { LAYOUTS } from './strategies/layouts.js';
import { TRANSITIONS } from './strategies/transitions.js';
import { themeVars } from './strategies/themes.js';

const MARKUP =
  '<div class="txt"><div class="lb"></div><div class="nm"></div></div>';

function el(tag, className, textContent) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (textContent !== undefined) node.textContent = textContent;
  return node;
}

function labelNode(item) {
  return el('span', '', item.label);
}

function nameNode(item) {
  const span = el('span');
  if (item.progress) {
    const track = el('div', 'gb');
    const fill = el('b');
    const { n, max } = item.progress;
    fill.dataset.g = `${Math.min(100, (n / max) * 100)}%`;
    track.appendChild(fill);
    span.append(track, `${n}/${max}`);
  } else {
    span.append(item.name);
    if (item.extra) span.appendChild(el('em', '', item.extra));
  }
  return span;
}

// The bar fills after it is on screen, so the fill animates instead of appearing full.
function fillBars(node) {
  node
    .querySelectorAll('.gb b')
    .forEach((b) =>
      requestAnimationFrame(() =>
        requestAnimationFrame(() => b.style.setProperty('--g', b.dataset.g)),
      ),
    );
}

export function createView(root, cfg) {
  const transition = TRANSITIONS[cfg.transition];
  root.className = `feed ${LAYOUTS[cfg.layout].className} align-${cfg.align}`;
  for (const [k, v] of Object.entries(themeVars(cfg.theme, cfg.colors))) {
    root.style.setProperty(k, v);
  }
  root.style.setProperty('--scale', String(cfg.scale));
  root.style.setProperty('--idle', String(cfg.idleOpacity));

  const cap = el('div', 'cap now');
  cap.append(el('div', 'bg'), el('div', 'hl'));
  cap.lastChild.appendChild(el('i'));
  const ico = el('div', 'ico');
  cap.appendChild(ico);
  cap.insertAdjacentHTML('beforeend', MARKUP);
  root.replaceChildren(cap);
  const lb = cap.querySelector('.lb');
  const nm = cap.querySelector('.nm');
  let icon = null;
  let first = true;

  return {
    render(item, { instant = false } = {}) {
      const label = labelNode(item);
      const name = nameNode(item);
      const svg = iconSvg(item.icon);
      if (instant || first) {
        lb.replaceChildren(label);
        nm.replaceChildren(name);
        ico.innerHTML = svg;
      } else {
        transition.swapText(lb, label, 170);
        transition.swapText(nm, name, 220);
        if (item.icon !== icon) transition.swapIcon(ico, svg);
      }
      icon = item.icon;
      fillBars(name);
      if (first) {
        first = false;
        void cap.offsetWidth;
        cap.classList.remove('now');
      }
    },

    // The capsule keeps the width of its widest item so rotating never moves the text sideways.
    measure(items) {
      const probe = el('div', 'cap probe');
      probe.append(el('div', 'ico'));
      probe.insertAdjacentHTML('beforeend', MARKUP);
      root.appendChild(probe);
      const plb = probe.querySelector('.lb');
      const pnm = probe.querySelector('.nm');
      let width = 0;
      for (const item of items) {
        plb.replaceChildren(labelNode(item));
        pnm.replaceChildren(nameNode(item));
        width = Math.max(width, probe.offsetWidth);
      }
      probe.remove();
      const room = root.clientWidth / cfg.scale - 8;
      if (width) cap.style.width = `${Math.ceil(Math.min(room, width + 4))}px`;
    },

    setHidden: (on) => cap.classList.toggle('hidden', on),
    setIdle: (on) => cap.classList.toggle('idle', on),
    setHighlight: (on) => cap.classList.toggle('on', on),
  };
}
