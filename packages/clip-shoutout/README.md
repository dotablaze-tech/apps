# clip-shoutout

Clip shoutout and BRB clip reel.

`!so <name>` (mods, broadcaster) and every incoming raid post a chat shoutout,
send Twitch's official shoutout and play a relevant recent clip of that channel
on stream. The BRB scene's highlight frame plays a mix of dotablaze's own clips.

```bash
npx nx test clip-shoutout      # node --test, no browser, Streamer.bot or OBS needed
```

```
Twitch ──> Streamer.bot (C# actions) ──WebsocketBroadcastJson──> ws://127.0.0.1:8080
                │                                                   │ General.Custom
                └─ HTTP Server 127.0.0.1:7474 /clipso/ ──serves──> overlay/index.html (OBS browser source)
                                                                    └─ iframe clips.twitch.tv/embed?parent=127.0.0.1
```

## Why it is hosted this way

- Twitch no longer gives MP4 URLs for other channels' clips, so clips play
  through the official embed, whose `parent` must match the page's host.
- Twitch's embed sends `Content-Security-Policy: frame-ancestors http://127.0.0.1:* https://127.0.0.1:*`
  for `parent=127.0.0.1` (same for `localhost`), so a plain-http page on
  127.0.0.1 is accepted. Checked with `curl -sI "https://clips.twitch.tv/embed?clip=X&parent=127.0.0.1"`
  on 2026-11-30, and in headless Chrome, where the player loaded inside the page.
- An OBS "Local file" source is served as `http://absolute/...`. Twitch answers
  `parent=absolute` with `frame-ancestors https://absolute` (https only), so a
  local file cannot embed clips.
- Streamer.bot 1.0's HTTP Server can map a URL path to a folder, so the page
  is served by the program that is already running. The fallback in setup step 3,
  which the live rig uses, does add a task that starts at log on. The page holds
  no secrets either way.
- OBS launches CEF with `--autoplay-policy=no-user-gesture-required`
  (obs-browser `browser-app.cpp`), so the clip starts with sound and no click.
- Twitch's embed only autoplays, and keeps playing, while its iframe is fully
  visible: opacity 1, no transform other than a move, nothing drawn over it, at
  least 400x300 (`embed_ap_enforcement` checks in the player JS). The overlay
  only creates the iframe once the panel has finished sliding in, removes it
  before sliding out, and keeps every tag and caption off the video.

## How the clip is chosen

For `!so` and raids alike, from the best group that has a clip not shown yet, at random:

1. the last stream they have clips from (up to 14 days old), in the game they last played;
2. the last 90 days in that game, then the last 90 days in any game;
3. the same two steps for the last year, then for any age. Each is tried only while fewer
   than 3 clips have been found.

- Clips of 7 to 30 seconds come first. A longer one is cut at 30 seconds, and a shorter one
  plays only when the channel has nothing else.
- A clip is not repeated until the others found have been shown. The last 300 per channel are
  kept in the persisted Streamer.bot global `clipShoutoutShown`; delete it to start over.
- Twitch lists clips by views, 100 at a time. A channel with over 100 clips in 14 days can
  have its last stream missed if none of those clips made the list.
- Clips that Twitch covers with a content warning are skipped, since nobody can click it away in
  OBS. Tested on 31 December 2026: gambling and sexual themes are covered; mature games,
  profanity and politics play. The labels come from the API behind Twitch's own web page, because
  the official one leaves them out. If that lookup fails twice,
  the clip is used unchecked. No lookup starts after the first 6 seconds.
- No clips left: the name card shows alone for 9 seconds.
- The Streamer.bot log says which group each pick came from.

## How the BRB reel is ordered

The reel shows the channel's own clips to people already watching, so it aims for variety
instead of the one best clip. Most of dotablaze's clips are years old, and the `!so` groups would
loop the one or two recent ones. Each time BRB opens:

1. clips from the latest stream lead, newest first, if it was in the last 14 days (tonight's
   clips count as soon as Twitch lists them);
2. the rest are drawn like raffle tickets. A clip gets more for views (4 times the views is
   twice the tickets), for age (4 times up to 90 days, 3 times up to a year, twice up to 3
   years) and for being in the game set on the channel now (3 times).

- The half of the clips played most recently waits at the back, so breaks do not repeat each
  other. The overlay remembers the last 300 in its browser storage (`dz.clip.reel-played`).
- Clips made within 90 seconds of each other count as one moment; the most watched one plays.
- Clips play in full, as the point of a clip is often at its end. Under 5 seconds is left out.
- It picks from the 100 most viewed clips of all time, of the last year and of the last 14 days.

`tools/picker-check/run.sh` compiles both actions as C# 7.3 against stand-ins for Streamer.bot and
tests these rules (needs Docker; CI does not run it).

## Files

| Path                                                    | What                                                                                             |
| ------------------------------------------------------- | ------------------------------------------------------------------------------------------------ |
| `overlay/index.html`, `overlay/fonts/`                  | the browser-source page, both modes                                                              |
| `streamerbot/*.cs`, `streamerbot/SETUP.md`              | the three C# actions and the click-by-click setup                                                |
| `rig/serve-overlay.ps1`, `rig/serve-overlay-hidden.vbs` | static server and its hidden launcher; this is what serves the page on the rig today (port 7474) |
| `rig/shoutout-history.ps1`                              | lists what Streamer.bot logged                                                                   |
| `test/`                                                 | runs the page's script against a stand-in WebSocket and DOM                                      |
| `tools/fake_streamerbot.py`                             | stand-in server for looking at the page in a real browser                                        |
| `tools/picker-check/`                                   | compiles the two C# pickers off the rig and tests what they pick                                 |

The fonts are Anton and Barlow Condensed, shared under the SIL Open Font License 1.1
(`overlay/fonts/OFL-*.txt`).

## Overlay URL parameters

| Param     | Default                |                                                              |
| --------- | ---------------------- | ------------------------------------------------------------ |
| `mode`    | `shoutout`             | `reel` for the BRB clip reel                                 |
| `pos`     | `tr`                   | shoutout corner: `tr` `tl` `br` `bl` `c`                     |
| `channel` | `dotablaze`            | reel channel                                                 |
| `frame`   | `880,245,900,506`      | reel frame x,y,w,h on the 1920x1080 canvas (V1 BRB)          |
| `count`   | `40`                   | reel: clips per playlist                                     |
| `yield`   | `1`                    | reel pauses while a shoutout plays; `0` to disable           |
| `ws`      | `ws://127.0.0.1:8080/` | Streamer.bot WebSocket                                       |
| `debug`   | off                    | `1` shows a status chip: connection, state, `embed visible=` |

## Install on the rig

`<INSTALL_DIR>` is the folder on the rig that holds `overlay/` and `rig/`; `<STREAMERBOT_DIR>`
is the folder that holds Streamer.bot. Replace both after copying (the placeholder is in
`rig/serve-overlay-hidden.vbs`).

Back up first: OBS `Main.json` as `Main.json.pre-clipso`, and a copy of
Streamer.bot's `data/` folder (with Streamer.bot closed or right after Save).

1. Copy `overlay/` (and `rig/` for the fallback) to the rig, into
   `<INSTALL_DIR>\`. No other files are needed on the rig.
2. Streamer.bot: follow `streamerbot/SETUP.md` (HTTP Server mapping
   `clipso` to that folder, Auto Start on, three actions, two commands).
3. Check the page loads: open `http://127.0.0.1:7474/clipso/index.html?debug=1`
   in a browser on the rig. The chip should read `shoutout | connected`.
   - If the mapping URL differs (shows 404), try `http://127.0.0.1:7474/clipso/`
     and check the HTTP Server's Requests log for the path it expects.
   - If the mapping cannot serve the folder at all, use the static server:
     `rig\serve-overlay.ps1` started through `rig\serve-overlay-hidden.vbs`
     (`wscript.exe`, window style 0) from a Task Scheduler task "At log on".
     Do not start it with `powershell -WindowStyle Hidden`: Windows 11's
     Terminal ignores the flag and leaves the window open. The live rig runs
     it this way as task `Dotablaze Clip Overlay Server` on port 7474 (no time
     limit, restarts up to 5 times a minute apart), so the OBS URLs below
     work as written. Do not also enable Streamer.bot's mapping on 7474.
4. OBS, Main collection. Make **one** shoutout source and reuse it:
   - Add > Browser, name `Clip Shoutout`, URL
     `http://127.0.0.1:7474/clipso/index.html` (add `?pos=tl` etc. to move it),
     Width 1920, Height 1080, **Control audio via OBS on**, Shutdown source when
     not visible **off**, Refresh browser when scene becomes active **off**,
     Custom CSS left at the default.
   - Add it to every scene where a raid or `!so` can land (gameplay scenes, Just
     Chatting, BRB) with Add > Browser > **Add Existing** > `Clip Shoutout`.
     Keep it at the top of each scene's source list and not transformed or
     cropped, at 0,0 and full canvas.
   - Advanced Audio Properties: set its level to sit under game audio; monitor
     off.
5. OBS, BRB scene (V1):
   - Add > Browser, name `BRB Clip Reel`, URL
     `http://127.0.0.1:7474/clipso/index.html?mode=reel&channel=dotablaze`,
     1920x1080, **Control audio via OBS on**, **Refresh browser when scene
     becomes active on** (fresh clip list on every BRB, and it recovers if
     Streamer.bot started after OBS), **Shutdown source when not visible off** (a
     source that is shut down misses shoutouts). Place at 0,0 directly above the BRB
     background and below `Clip Shoutout`.
   - The reel draws its own navy frame, `HIGHLIGHTS` tag and title over the
     background's frame. With no clips it stays transparent, so the background's
     placeholder shows.
6. Start order: Streamer.bot before OBS. If OBS came up first the shoutout
   source shows nothing until it is refreshed (source > Properties > Refresh
   cache of current page); the page itself reconnects after any later
   Streamer.bot restart.

## Test on the rig (not live)

1. Add `&debug=1` to both URLs for the test.
2. In Twitch chat as a mod (the broadcaster account bypasses Streamer.bot
   permissions but the C# allows it too): `!so <a friend's channel>`.
   Expect the chat line, the card sliding in, the clip playing **with sound**,
   the chip showing `embed visible=true`, then the card leaving after the
   clip's length + 1 s. The official `/shoutout` is rejected while offline; the
   Streamer.bot log shows `[ClipShoutout] official shoutout ... not accepted`.
3. `!so` from a non-mod account: nothing happens.
4. `!stop` while a clip plays: it hides at once and any queued shoutouts are dropped.
   On the BRB reel, `!stop` skips to the next clip; it does not hide the reel.
5. Raid: a real test raid from an alt account (or Streamer.bot's own trigger
   test if the Raid trigger's right-click menu offers one). The card reads
   `Raid! N incoming` and the chat line thanks the raider.
6. BRB: switch to BRB. The reel shows a clip within a few seconds, title beside
   the tag, and moves on after each clip. A `!so` during BRB pauses the reel and
   it resumes afterwards.
7. Render each state with obs-websocket for the ticket, then drop `&debug=1`.

Off the rig: `python3 tools/fake_streamerbot.py`, open
`http://127.0.0.1:7474/clipso/index.html?debug=1`, and fire events with
`curl '127.0.0.1:7474/_test/so?login=x'` (also `raid`, `noclip`, `stop`).

## Did it fire?

On the rig:
`powershell -File <INSTALL_DIR>\rig\shoutout-history.ps1 -StreamerBotDir <STREAMERBOT_DIR>`.
Each run logs `triggered by command|raid` and then `sent to overlay`. No line after a raid means
the raid never reached the action; `triggered` without `sent` means it failed in between. This does
not prove the clip played in OBS: watch the source, or check the recording. The OBS sources must be
in the scene collection that is actually live.

## Rollback

1. OBS: delete the `Clip Shoutout` and `BRB Clip Reel` sources, or close OBS
   and restore `Main.json.pre-clipso`.
2. Streamer.bot: disable or delete the three actions and two commands, turn the
   HTTP Server's Auto Start off and remove the `clipso` mapping, or restore the
   `data/` copy with Streamer.bot closed.
3. The static server also serves the `stream-podium` overlay and its fonts. Leave it and the
   overlay folder in place while the podium is installed. Otherwise, if the static server was used, stop and delete its scheduled task, and end the `powershell.exe` running `serve-overlay.ps1` (stopping the task leaves it running).
   Nothing else on the rig or the Twitch account is changed.

## Still unproven

- A real `!so` from a mod, on stream, with the clip playing with sound.
- A real raid.

## Known bugs

- With the Chat Message trigger there is no cooldown on `!so`. The 5 second one in
  `streamerbot/SETUP.md` exists only when the commands are used.
- A second `!so` for a channel that is already showing or queued is ignored by the
  shoutout, but still lengthens the reel's pause, so the reel comes back late.
- A shoutout that waits because its source is hidden can outlast the reel's pause, so the
  reel can play over it once the source is shown. After a reload the reel also remembers a
  pause of 5 minutes at most.

## Known risks

- **Content warnings.** The shoutout skips clips that would show one (see "How the clip is
  chosen"); the BRB reel does not check. Mature-rated games such as GTA V play without one.
- **Visibility enforcement in OBS.** The embed's visibility check uses
  IntersectionObserver v2 inside OBS's off-screen CEF. The debug chip shows the
  same check from the page side; if it reads `false` in OBS, autoplay will be
  blocked. A hidden source (scene not on program) also fails the check, which
  is why the shoutout source should be in every scene.
- **Twitch rule 1.1** says embedding domains must use SSL. The CSP header
  explicitly allows `http://127.0.0.1:*`, but Twitch can change either at any time.
- **Streamer.bot HTTP folder mapping** is a 1.0 feature whose docs page is still
  marked work-in-progress; the URL shape is verified at install step 3.
- The C# has been compiled offline against stubs of the documented signatures,
  not inside Streamer.bot.
