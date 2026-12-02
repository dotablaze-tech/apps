// A display mode decides when the feed is visible, when its panel is solid, and whether it
// rotates on its own. It drives the view only through `ui`, and waits only through `timers`,
// so each mode can be tested with fakes.
//
//   ui:     { setHidden(bool), setIdle(bool), setHighlight(bool) }
//   timers: { after(ms, fn) => handle, cancel(handle) }
//   create(ui, timers, cfg) => { rotates, start(), onNew() }
function oneShot(timers) {
  const handles = [];
  return {
    after(ms, fn) {
      handles.push(timers.after(ms, fn));
    },
    clear() {
      handles.splice(0).forEach((h) => timers.cancel(h));
    },
  };
}

function flash(ui, cfg, pending, done) {
  if (cfg.highlight) {
    ui.setHighlight(true);
    pending.after(cfg.highlightMs, () => {
      ui.setHighlight(false);
      if (done) done();
    });
  } else if (done) {
    pending.after(cfg.highlightMs, done);
  }
}

export const DISPLAYS = {
  always: {
    label: 'Always on',
    create(ui, timers, cfg) {
      const pending = oneShot(timers);
      return {
        rotates: true,
        start() {
          ui.setHidden(false);
          ui.setIdle(false);
        },
        onNew() {
          pending.clear();
          ui.setHighlight(false);
          flash(ui, cfg, pending);
        },
      };
    },
  },
  calm: {
    label: 'Calm (see-through until something new)',
    create(ui, timers, cfg) {
      const pending = oneShot(timers);
      return {
        rotates: true,
        start() {
          ui.setHidden(false);
          ui.setIdle(true);
        },
        onNew() {
          pending.clear();
          ui.setHighlight(false);
          ui.setIdle(false);
          flash(ui, cfg, pending, () =>
            pending.after(cfg.holdMs, () => ui.setIdle(true)),
          );
        },
      };
    },
  },
  events: {
    label: 'Only when something happens',
    create(ui, timers, cfg) {
      const pending = oneShot(timers);
      return {
        rotates: false,
        start() {
          ui.setIdle(false);
          ui.setHidden(true);
        },
        onNew() {
          pending.clear();
          ui.setHighlight(false);
          ui.setHidden(false);
          flash(ui, cfg, pending);
          pending.after(cfg.showMs, () => ui.setHidden(true));
        },
      };
    },
  },
};
