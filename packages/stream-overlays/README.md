# stream-overlays

StreamElements custom widgets for the dotablaze stream. For now it holds the **rotating feed**:
latest follower, sub, cheer, tip, raid and goals, one at a time. Every part of the feed is a
swappable module, chosen from the widget's settings in the StreamElements editor.

```bash
npx nx test stream-overlays     # node --test, no browser needed
npx nx build stream-overlays    # writes packages/stream-overlays/dist/feed/
```

## What the build produces

`dist/feed/`:

| File                                                | Use                                                                         |
| --------------------------------------------------- | --------------------------------------------------------------------------- |
| `widget.html`, `widget.css`, `widget.js`            | The HTML, CSS and JS panes of a StreamElements custom widget                |
| `fields.json`                                       | The Fields pane (the settings shown in the editor)                          |
| `fieldData.json`, `presets/<name>.json`             | Default settings, and the settings for each preset                          |
| `se-widget.json`                                    | All four panes in one object, for pushing through the StreamElements API    |
| `demo.html`                                         | A self-contained preview that fakes StreamElements; see [Preview](#preview) |

To install by hand: StreamElements > Overlays > an overlay > add **Static / Custom > Custom
widget** > Open editor, then paste each pane. Size the widget 1200x100; the Size field only
shrinks the feed inside that box, so make it bigger by scaling the source in OBS or Moblin.

## Presets

Pick one in **Look > Preset**. Every other **Look** setting left on "From preset" follows it,
and anything set explicitly wins.

| Preset      | Theme  | Layout  | Display mode       | Animation | Align  | Seconds per item |
| ----------- | ------ | ------- | ------------------ | --------- | ------ | ---------------- |
| `christmas` | winter | capsule | calm               | slide     | centre | 25               |
| `main`      | brand  | capsule | calm               | slide     | centre | 25               |
| `irl`       | brand  | compact | only when it fires | fade      | left   | 20               |
| `minimal`   | mono   | text    | always on          | fade      | centre | 30               |

Display modes:

- **Always on**: a solid panel the whole time; flashes when something new arrives.
- **Calm**: the panel is see-through (Timing > idle opacity) and only turns solid while
  something is new.
- **Only when something happens**: hidden until an event, on screen for "seconds on screen",
  then gone. It does not rotate.

## Settings (fields)

- **Look**: preset, theme, layout, display mode, animation, alignment in the source, size.
- **Items**: which items show, their order (`follower,subscriber,cheer,tip,raid,subGoal,followerGoal`),
  goal targets.
- **Labels**: the words used ("Latest", "New", "Gifted", "Gift bomb", the nouns, the goal labels,
  the tip currency symbol), so the feed can be reworded or translated without code.
- **Timing**: seconds per item, whether the feed updates after the alert finishes or at once,
  the flash, calm-mode opacity and hold, events-only time on screen, and whether editor test
  alerts are ignored (switch that off to preview with Emulate).
- **Custom colours**: override the theme's panel, accent, name and bar colours.

## How it is built

```
src/feed/
  index.js           StreamElements entry: onWidgetLoad / onEventReceived
  config.js          fieldData -> one validated config (preset fallback, clamping)
  fields.js          the field schema; source of the Fields pane and of every default
  presets.js         named starting points
  feed.js            the feed itself: store, rotation, events, display mode (no DOM)
  core.js            item store and the clock-guarded rotation timer (no DOM)
  view.js            all DOM work: building nodes, measuring, handing swaps to a transition
  providers/         one module per item type (session value, events, alert length)
  strategies/        themes, layouts, display modes, transitions: one registry each
  styles.css         geometry per layout, colours from theme variables
tools/
  bundle.mjs         joins the ES modules into the single script StreamElements accepts
  build.mjs          writes dist/feed/
  demo-driver.js     the fake StreamElements used by demo.html
```

`feed.js` reaches the page only through a `view` object and time only through a `clock`
object, so the tests drive it with fakes (`test/helpers.mjs`).

### Adding things

- **An item type**: add a provider in `providers/` with `type`, `fromSession`, `onEvent` and
  `alertMs`, register it in `providers/index.js`, add its show checkbox and label fields in
  `fields.js`, and map the checkbox in `config.js` (`SHOW`).
- **A theme**: add an entry to `THEMES` in `strategies/themes.js` (CSS variables only).
- **A layout**: add an entry to `LAYOUTS` and its `.layout-<name>` block in `styles.css`.
- **A display mode or animation**: add an entry to `DISPLAYS` or `TRANSITIONS`.
- **A preset**: add an entry to `PRESETS`.

Each registry also feeds its dropdown in the editor, so a new entry appears there after the
next build and push.

## Preview

Open `dist/feed/demo.html` in a browser. Any field can be set from the query string, and
`events` fires fake events at the given seconds:

```
demo.html?preset=main&display=always&rotateSeconds=6&bg=1&events=sub@3,giftbomb@9,follower@15
```

Event names: `follower`, `sub`, `gift`, `giftbomb`, `cheer`, `tip`, `raid`, `test`.

## Using it on IRL streams (Moblin)

IRL streams go out on the same Twitch account, so they use the same StreamElements account.
Give IRL its own overlay with this widget on the `irl` preset (compact, left-aligned, only on
screen when something happens), then add that overlay's URL to Moblin as a browser widget
sized 1200x100. The settings of each overlay are separate, so the IRL copy can be tuned
without touching the main stream's feed.
