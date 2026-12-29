# multistream-panel

One OBS dock with **Start all**, **Stop all** and one row each for Twitch,
YouTube and Kick. A prototype: tested against a throwaway OBS on Linux, not yet
on the streaming PC.

```bash
npx nx test multistream-panel   # node --test, no OBS needed
node packages/multistream-panel/tools/rig/e2e.mjs   # real OBS and plugins in Docker, ~7 min
```

The rig needs Docker. It downloads the OBS and plugin packages, checks their
checksums and works in a new temporary folder each run.

## Recommendation

**Keep Aitum Multistream and add this panel as a dock.** It is the only
combination where each platform can be started, stopped and watched on its own,
and where a Twitch drop takes YouTube and Kick down with it.

|                                        | Aitum alone             | obs-multi-rtmp alone     | Aitum + panel | obs-multi-rtmp + panel |
| -------------------------------------- | ----------------------- | ------------------------ | ------------- | ---------------------- |
| One button starts all three            | no                      | yes, with sync start     | yes           | yes                    |
| One button stops all three             | no                      | yes, with sync stop      | yes           | yes                    |
| Twitch dies and OBS gives up           | others stay live        | others stay live         | others stop   | others stop            |
| "Is YouTube really live?"              | that dock's button only | that dock's status light | its own row   | cannot be told apart   |
| Start or stop one platform from a page | yes                     | hotkey only              | yes           | hotkey only            |
| Targets OBS 33                         | yes (1.1.0)             | no, built for 32.2.1     | yes           | no                     |

The obs-multi-rtmp + panel column and its "stop with sync stop" are from reading
the source: no panel code for that plugin exists, and sync stop was only run
against a dropped Twitch.

## Setup

1. In Aitum Multistream, name the two extra outputs `YouTube` and `Kick`. Other
   names work with `?youtube=My%20name&kick=Other` on the dock URL.
2. Tools > WebSocket Server Settings: enable it, keep authentication on. OBS
   listens on every network interface, so the password matters.
3. Docks > Custom Browser Docks: name `Multistream`, URL
   `file:///C:/path/to/multistream-panel/panel/index.html`.
4. Enter the WebSocket password in the dock once. It is kept in the dock's
   browser storage, in plain text.
5. **Leave the dock open.** A dock that is closed when OBS starts does not run
   until it is opened. Once opened, closing it does not stop it guarding.

## What it does

A row says **live** only while the output is connected and its byte count is
rising. Otherwise it says off, starting, stopping, reconnecting, stalled,
failed, or **unknown** when the panel has no contact with OBS. It never turns a
lost contact into "off".

- **Start all** starts Twitch, and the others only after Twitch is sending.
- **Stop all** stops all three. While a platform is still connecting it holds
  Twitch back for up to 10 s (see "stuck output" below).
- **Whenever OBS's main stream is off or stopping, it stops every other
  streaming output**, including Aitum Vertical's, and shows a red warning. It
  does not matter how Twitch stopped: the OBS button, a hotkey or a dropped
  connection.
- While Twitch is reconnecting it warns and waits 60 s (`?grace=30` to change)
  before stopping the others.

So a stream that leaves Twitch out (TikTok or YouTube only) is not possible with
the dock running. Start OBS with the dock closed for those.

## What it cannot do

- Nothing is guarded while the dock is not running, or without contact.
- A Twitch connection that stays open but takes no data shows **stalled**. The
  others keep running until OBS starts reconnecting or gives up.
- A Stop all pressed while Twitch is still connecting is forgotten if the dock
  is reloaded, and a reloaded dock shows that connecting Twitch as off.
- **OBS can fail to start Twitch without saying so**, so the panel only waits so
  long: 30 s for OBS to announce a start it asked for (from Start all, or from
  the Stop all that cancels it), then 120 s for that start to connect. Until
  then the Twitch row can stay on starting or stopping, and after a Stop all,
  Start all stays disabled.
- **A Twitch connect slower than 120 s is forgotten.** Neither Stop all nor
  Start all's take-back after 30 s applies to it any more, so Twitch can then go
  live alone, without a warning.
- A Stop all survives a loss of contact. If the panel had not yet seen it
  obeyed when contact dropped, then a Twitch stream that is up when contact
  returns, or still connecting inside those limits, is stopped, even one you
  started in OBS meanwhile. Otherwise a start you make in OBS is left alone,
  except one within 30 s of a Stop all that followed a failure OBS never
  announced.
- A platform still connecting at Stop all stays asked to stop for 120 s from
  when it was asked to start, or until Aitum reports it gave up, even if you
  start Twitch again meanwhile; Start all withdraws that. The panel cannot see
  an output being restarted while it is still connecting, so switching that
  Aitum button off and on in that time gets it stopped once.
- A platform started from Aitum itself and still connecting at Stop all is not
  remembered.
- **Stuck output.** If Twitch stops while another output is connected but has
  not sent its first data, OBS keeps that output "active": neither a stop
  request nor a new Twitch stream cleared it. It sends nothing. The panel says
  so; restart OBS. Seen in the rig; the cause in OBS was not traced.
- A stuck output stays on "stopping" with a warning. After 10 s it no longer
  keeps Stop all in force, so the other platforms can be started again.
- The panel never reads stream or service settings, so it cannot show or log a
  key. It also cannot check that a key is the right one: "live" means the server
  is taking data.

## What can be controlled from outside

Checked in the source of Aitum Multistream 1.1.0, obs-multi-rtmp 0.7.4.5, Aitum
Vertical 1.6.9 and OBS 33.0.2 (with its obs-websocket). Paths are in each
project's own repository.

### Aitum Multistream

- obs-websocket vendor `aitum-multistream`: `version`, `get_outputs`,
  `start_output`, `stop_output` (`multistream.cpp:1422-1425`). No "all" request
  and no hotkeys.
- Its settings have no "start or stop with OBS" option (nothing of the kind in
  `config-dialog.cpp` or `output-dialog.cpp`).
- Stopping Twitch only unticks its own button (`multistream.cpp:547`); nothing
  stops the other outputs.
- `stop_output` clicks the dock button (`multistream.cpp:1555`), which asks
  "are you sure?" when OBS's stop confirmation is on and the dock is visible
  (`multistream.cpp:785-786`). The request still answers success (`:1581`) and
  the output stays live. The panel therefore stops with OBS's own `StopOutput`.
- `start_output` answers success even when the start fails, for example with
  Twitch off (`multistream.cpp:1039-1042`, `:1523`). The panel checks what is
  really live.
- Outputs are ordinary OBS outputs named `aitum_multi_output_<name>`, so
  `GetOutputList`, `GetOutputStatus` and `StopOutput` work on them.

### obs-multi-rtmp

- No vendor requests: nothing in its source registers one.
- Hotkeys `obs-multi-rtmp.start_all`, `.stop_all` (`src/obs-multi-rtmp.cpp:590`,
  `:602`), `.start.<id>`, `.stop.<id>` (`src/push-widget.cpp:730`, `:742`),
  which obs-websocket can press with `TriggerHotkeyByName`
  (`RequestHandler_General.cpp:249`).
- Per-target "sync start/stop" (`src/output-config.cpp:129-130`) acts on OBS's
  stream starting and stopping (`src/push-widget.cpp:873`, `:877`). OBS announces
  "stopping" only for a deliberate stop, so a dropped Twitch leaves the other
  targets live: seen for 17 s until Stop all was pressed.
- Every output is named `multi-output` (`src/push-widget.cpp:793`), and
  obs-websocket finds outputs by name, so it can only ever reach one of them.
- Built against OBS 32.2.1 (`buildspec.json`). Its Ubuntu 26.04 package did
  load and stream on OBS 33.0.3; Windows is untested.

### Aitum Vertical

Vendor `aitum-vertical-canvas` has `status`, `start_streaming` and
`stop_streaming` (`vertical-canvas.cpp:732-734`). Its outputs are named
`vertical_canvas_stream_<name>` (`:6720`) and show up as extra rows.

## Proven, and not

Proven with OBS 33.0.3, Aitum Multistream 1.1.0 and Aitum Vertical 1.6.9 on
Ubuntu in Docker, with local RTMP servers checking what arrives
(`tools/rig/e2e.mjs`): start and stop all; one server down; Twitch server dying
with and without OBS still retrying; stopping only Twitch; panel reload
mid-stream; Stop all while Twitch or Kick is still connecting; a vertical
output; OBS frozen and killed; OBS failing a start without reporting it (no
server address). Seen by hand in the same OBS: the panel running
as a browser dock, the saved password surviving an OBS restart, and a dock
hidden for 7 minutes still stopping the others.

Not proven:

- A start OBS rejects before announcing it (only the stand-in covers it).
- The dock URL options (`youtube`, `kick`, `grace`, `port`) inside OBS.
- Windows, the owner's PC and scene collection, and real Twitch, YouTube and
  Kick ingest, including RTMPS and how long a real platform takes to drop a
  stuck connection.
- Twitch Enhanced Broadcasting (multitrack video), a stream delay, hardware
  encoders, and outputs with Aitum's own "advanced" encoder settings.
- An Aitum Multistream output on the vertical canvas (only Vertical's own
  stream button was run).
- Whether a stuck output can ever start sending again if Twitch is restarted
  within seconds.
