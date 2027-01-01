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
6. **Use one dock only**, and do not open the page a second time in a browser.
   Each copy keeps its own memory of what was asked and acts on it: after a Stop
   all in one, a Start all in another can have its Kick stopped by the first,
   with no warning in the dock you pressed.

## First trial on the PC

**We have not tried the Twitch test mode, Twitch Inspector or YouTube steps
below ourselves.** The names of OBS's buttons and settings come from its source
code. Nothing here has been run on Windows.

Two rules:

- If anything is not as written, **stop there**. Do not press Start all.
- **Start all does not ask "are you sure?"** It goes live at once.

### 1. Get ready, with nothing streaming

1. **Write down how each of these is now**, so that you can put it back:
   - the names of Aitum Multistream's outputs, as they were before setup;
   - Aitum Multistream's Kick output: its server address and its stream key;
   - the stream key in Aitum's YouTube output;
   - Aitum Vertical's "Start and stop streaming when main OBS starts and stops
     streaming": ticked or not;
   - **Settings > Stream**, **Enhanced Broadcasting**: ticked or not;
   - **Tools > WebSocket Server Settings**: enabled or not;
   - **Settings > General**, "Show confirmation dialog when starting streams":
     ticked or not;
   - the visibility you normally use on YouTube.

   Stream keys are passwords. Keep what you wrote somewhere private.

2. Set up the dock as above.
3. Check that all three rows say **off**.
4. In Aitum Multistream's settings, delete the Kick output. We found no private
   test mode for Kick.
5. Check that the Aitum Multistream dock no longer lists Kick.
6. If you use Aitum Vertical, open its settings (the gear on its dock).
7. Under **Streaming**, untick "Start and stop streaming when main OBS starts
   and stops streaming".
8. In OBS, open **Settings > Stream**.
9. If there is a tick box for **Enhanced Broadcasting**, untick it.
10. Open **Settings > General**.
11. Tick "Show confirmation dialog when starting streams".
12. Press **OK**.

### 2. Make YouTube private, before anything is sent

Sending to YouTube can put you live at once, so do this first.

1. In a browser, open YouTube Studio.
2. Press **Create**, then **Go live**.
3. Open the **Stream** tab.
4. Edit the stream and set its visibility to **Private** or **Unlisted**.
5. Save.
6. Check that the page now says Private or Unlisted. If it says Public, or you
   cannot find the setting, stop here.
7. Copy the stream key from this page into Aitum's YouTube output, so that this
   private stream is the one it sends to.

### 3. Put Twitch in test mode

Open **Settings > Stream** in OBS and see which of these you have:

- a **Disconnect Account** button: follow **A**;
- a **Stream Key** box: follow **B**.

**A. Signed in with "Connect Account"**

1. Tick **Enable Bandwidth Test Mode**.
2. Press **OK**.
3. Press OBS's own **Start Streaming** button.
4. A box titled **Start Bandwidth Test?** must appear.
5. Press **No**.

If the box says **Start Stream?** instead, press **No** and stop here. If no box
appears, OBS is going live: press **Stop Streaming** at once, and stop here.

**B. Using a stream key**

The key is a password. Do not show it while your screen is being captured.

1. Click in the **Stream Key** box and press the End key.
2. Type `?bandwidthtest=true`, with no space before it.
3. Press **OK**.
4. Open **Settings > Stream** again.
5. Press **Show** next to the key.
6. The key must end in `?bandwidthtest=true`. If you do not see it, stop here.
7. Press **Hide**, then **Cancel**.

### 4. The test

1. Press **Start all** in the dock.
2. Twitch and YouTube go **starting**, then **live**.
3. Kick's row turns red, **failed**, saying there is no output named "Kick".
   That is on purpose.
4. At once, open your Twitch channel page in a private browser window. It must
   say you are **offline**. If it shows you live, press **Stop all**.
5. Open [Twitch Inspector](https://inspector.twitch.tv) and sign in. Your test
   stream must be listed there.
6. In YouTube Studio, check that the preview shows your picture and still says
   Private or Unlisted.
7. Press **Stop all**.
8. The rows go **stopping**, then **off**.
9. Press **Start all** again and wait for Twitch and YouTube to say **live**.
10. In YouTube Studio, check again that this stream says Private or Unlisted.
    If it does not, press **Stop all** and end the test.
11. Press OBS's own **Stop Streaming** button.
12. YouTube stops too, and the dock shows a red warning. That is on purpose.

If a row says **unknown**, or there is any other red box or red row, press
**Stop all** and look at OBS. Stop what is still running with OBS's and Aitum's
own buttons, and end the test. If OBS closes by itself, end the test and note
what you pressed last.

### 5. Go back

Do not press **Start Streaming** to check anything here. Once test mode is off,
that button goes live in public.

1. Remove the OBS password saved in the dock, before you delete it: deleting
   the dock does not remove it. In **Tools > WebSocket Server Settings**, untick
   the server and press **OK**. The dock shows a password box. Leave it empty
   and press **Connect**.
2. Open **Docks > Custom Browser Docks** and delete `Multistream`.
3. Restart OBS. Closing the dock alone does not stop it.
4. Open **Settings > Stream**.
5. **A:** untick **Enable Bandwidth Test Mode**, then press **OK**.
6. **A:** open **Settings > Stream** again and check that the box is unticked.
   Press **Cancel**.
7. **B:** delete `?bandwidthtest=true` from the end of the key, then press
   **OK**.
8. **B:** open **Settings > Stream** again, press **Show** and check that the key
   no longer ends in `?bandwidthtest=true`. Press **Hide**, then **Cancel**.

Then put everything else back the way you wrote it down:

9. Add the Kick output to Aitum again, with its server address and stream key.
10. Put the old stream key back in Aitum's YouTube output.
11. Aitum Vertical's "start with main stream" box.
12. **Settings > Stream**, **Enhanced Broadcasting**.
13. **Settings > General**, the confirmation box.
14. **Tools > WebSocket Server Settings**: enable or disable it as it was before.
15. YouTube's visibility.
16. Remove the output names this setup gave Aitum Multistream: give its
    outputs the names you wrote down, or delete the ones you added.

While test mode is on, nobody can see your Twitch stream, so do not skip steps
4 to 8.

The panel never starts or stops a recording. OBS's own "Automatically record
when streaming" setting still applies: the recording ends when you stop the
stream on purpose, unless "Keep recording when stream stops" is on. A stream
that drops does not end it.

## What it does

A row says **live** only while the output is connected and its byte count is
rising. Otherwise it says off, starting, stopping, reconnecting, stalled,
failed, or **unknown** when the panel has no contact with OBS. It never turns a
lost contact into "off".

- **Start all** starts Twitch, and the others only after Twitch is sending.
- **Stop all** stops all three. While a platform is still connecting it holds
  Twitch back for up to 10 s (see "stuck output" below).
- **It stops Aitum Multistream's outputs one at a time** (see the crash below;
  Aitum Vertical's are still stopped at once): the next
  follows when the first is off, or after 4 s if that one hangs. Twitch's own
  stop does not wait.
- A stop that has to wait for Twitch to finish connecting is kept, however
  often Twitch is started again, and sent once Twitch has connected or failed.
  Until then a red warning names the output and says **not** to stop it in OBS:
  that can leave the new Twitch stream sending nothing. Start all withdraws it.
- **Whenever OBS's main stream is off or stopping, it stops every other
  streaming output**, including Aitum Vertical's, and shows a red warning. It
  does not matter how Twitch stopped: the OBS button, a hotkey or a dropped
  connection.
- It shows a red warning while YouTube or Kick is live without Twitch, also
  during the wait below.
- While Twitch is reconnecting it warns and waits 60 s (`?grace=30` to change)
  before stopping the others.
- **While Twitch is still connecting it stops nothing else**, even when asked
  to. The stops are sent once Twitch has connected, or has failed. Stopping
  another output before then leaves the new Twitch stream sending nothing.

So a stream that leaves Twitch out (TikTok or YouTube only) is not possible with
the dock running. Start OBS with the dock closed for those.

## What it cannot do

- Nothing is guarded while the dock is not running, or without contact.
- **OBS may crash when two Aitum Multistream outputs stop at once.**
  - Known: Aitum Multistream 1.1.0 changes a list shared by its outputs, without
    a lock, as each one stops, and OBS does that on each output's own thread.
    With two stop requests sent together, the rig's OBS segfaulted once in 95
    tries; sent one at a time, it did not in 67. With an earlier dock, which
    sent them together, it segfaulted once after Stop all and stopped answering
    once after Twitch's server died.
  - A guess: that this is what crashed it. No backtrace was taken, and 95 and 67
    tries are too few to prove that one at a time is safe.
  - The dock now asks for one at a time. **It can still happen** if two outputs
    drop by themselves at the same moment, if a stop that took over 4 s ends as
    the next one does, or through Aitum's own buttons and timer.
  - A crash ends every stream and may damage a recording.
- A Twitch connection that stays open but takes no data shows **stalled**. The
  others keep running until OBS starts reconnecting or gives up.
- A Stop all pressed while Twitch is still connecting is forgotten if the dock
  is reloaded, and a reloaded dock shows that connecting Twitch as off.
- **OBS can fail to start Twitch without saying so**, so the panel only waits so
  long: 30 s for OBS to announce a start it asked for (from Start all, or from
  the Stop all that cancels it), then 120 s for that start to connect. Until
  then the Twitch row can stay on starting or stopping, and after a Stop all,
  Start all stays disabled. While OBS has an announced start going, Start all
  waits for it and does not ask for another: a second request makes OBS fail
  both. So after a silent failure it cannot retry Twitch for those 120 s.
- So an output can stay up without Twitch for as long as Twitch is connecting,
  up to 120 s after a start OBS failed without saying so.
- **A Twitch connect slower than 120 s is forgotten.** Neither Stop all nor
  Start all's take-back after 30 s applies to it any more, so Twitch can then go
  live alone, without a warning.
- **A Stop all survives up to 120 s without contact.** If the panel had not yet
  seen it obeyed, then a Twitch stream that is up when contact returns, or still
  connecting, is stopped, even one you started in OBS meanwhile. After 120 s the
  Stop all is dropped instead, nothing is stopped for it, and the dock says
  "Stop all was not confirmed. Check OBS." until you press a button (there is
  an "I have checked OBS" one) or everything is seen off. (Other outputs are still stopped if Twitch is off.)
- With contact, a start you make in OBS is left alone, except one within 30 s of
  a Stop all that followed a failure OBS never announced.
- A platform still connecting at Stop all stays asked to stop for 120 s from
  when it was asked to start, or until Aitum reports it gave up, even if you
  start Twitch again meanwhile; Start all withdraws that. The panel cannot see
  an output being restarted while it is still connecting, so switching that
  Aitum button off and on in that time gets it stopped once.
- A platform started from Aitum itself and still connecting at Stop all is not
  remembered.
- **Twitch sending nothing after a stop.** If another output is stopped while
  Twitch is still connecting, OBS connects Twitch but never sends, ignores Stop
  Streaming and refuses a new start until it is restarted. Seen in the rig; the
  cause in OBS was not traced. The panel waits to avoid it, but cannot when it
  does not know Twitch is connecting: it was opened or reloaded meanwhile, the
  start was made in OBS while the dock had no contact, or connecting has taken
  over 120 s. Do not switch an Aitum output off by hand while Twitch is
  connecting either (that path was not tried).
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
server address); an old Kick connecting before Twitch, after Start all or a
start by hand; a Stop all that never reaches OBS. Seen by hand in the same OBS: the panel running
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
