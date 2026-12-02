// A transition swaps one line of text (label or name) and the icon. Each swap removes the old
// element once its exit finishes, so a transition never leaves stale nodes behind.
const OUT = 'cubic-bezier(.7,0,.84,0)';
const IN = 'cubic-bezier(.16,1,.3,1)';
const POP = 'cubic-bezier(.34,1.56,.64,1)';

function exit(box, keyframes, duration) {
  [...box.children].forEach((old) => {
    old.animate(keyframes, {
      duration,
      easing: OUT,
      fill: 'forwards',
    }).onfinish = () => old.remove();
  });
}

export const TRANSITIONS = {
  slide: {
    label: 'Slide up',
    swapText(box, el, delay) {
      exit(
        box,
        [
          { transform: 'none', opacity: 1 },
          { transform: 'translateY(-70%)', opacity: 0 },
        ],
        220,
      );
      box.appendChild(el);
      el.animate(
        [
          { transform: 'translateY(60%)', opacity: 0 },
          { transform: 'none', opacity: 1 },
        ],
        { duration: 420, delay, easing: IN, fill: 'backwards' },
      );
    },
    // The glyph changes at the midpoint, when the old text has left and the new text arrives.
    swapIcon(ico, svg) {
      ico.animate(
        [
          { transform: 'none' },
          { transform: 'scale(.2) rotate(80deg)', opacity: 0.2 },
        ],
        { duration: 200, easing: OUT },
      ).onfinish = () => {
        ico.innerHTML = svg;
        ico.animate(
          [
            { transform: 'scale(.2) rotate(-80deg)', opacity: 0.2 },
            { transform: 'none', opacity: 1 },
          ],
          { duration: 420, easing: POP },
        );
      };
    },
  },
  fade: {
    label: 'Cross-fade',
    swapText(box, el, delay) {
      exit(box, [{ opacity: 1 }, { opacity: 0 }], 260);
      box.appendChild(el);
      el.animate([{ opacity: 0 }, { opacity: 1 }], {
        duration: 360,
        delay: delay + 120,
        easing: 'ease',
        fill: 'backwards',
      });
    },
    swapIcon(ico, svg) {
      ico.animate([{ opacity: 1 }, { opacity: 0 }], {
        duration: 220,
      }).onfinish = () => {
        ico.innerHTML = svg;
        ico.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 300 });
      };
    },
  },
  none: {
    label: 'Instant',
    swapText(box, el) {
      box.replaceChildren(el);
    },
    swapIcon(ico, svg) {
      ico.innerHTML = svg;
    },
  },
};
