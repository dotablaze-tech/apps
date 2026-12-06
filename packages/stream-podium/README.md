# stream-podium

When a viewer redeems the **First**, **Second** or **Third** channel-point reward, DotablazeBot
posts a callout in chat (`🥇 Name was FIRST!`) and a small podium on stream shows who holds each
place this stream.

```
Twitch reward redemption ──> Streamer.bot "Podium - Redeem" ──> chat callout (bot account)
                                       │ WebsocketBroadcastJson {"kind":"dz.podium",...}
                                       v
                       ws://127.0.0.1:8080  ──General.Custom──>  overlay/index.html (OBS browser source)
Twitch Stream Online ──> "Podium - Reset"          overlay connects ──DoAction──> "Podium - Fetch"
```

```bash
npx nx test stream-podium      # node --test, no browser needed
```

## Files

| Path                          | What                                                               |
| ----------------------------- | ------------------------------------------------------------------ |
| `overlay/index.html`          | The browser-source page (400x220)                                  |
| `overlay/podium-core.js`      | Podium state and message handling, no DOM; unit tested             |
| `streamerbot/PodiumRedeem.cs` | Action `Podium - Redeem`: one Reward Redemption trigger per reward |
| `streamerbot/PodiumFetch.cs`  | Action `Podium - Fetch`: no trigger; the overlay calls it by name  |
| `streamerbot/PodiumReset.cs`  | Action `Podium - Reset`: trigger Twitch > General > Stream Online  |

## Behaviour

- Streamer.bot holds the podium in the persisted global `dzPodium` and sends the whole podium
  with every message, so a reloaded overlay just calls `Podium - Fetch` and redraws.
- Each reward is limited to one redemption per stream on Twitch. So when a place that is
  already taken is claimed again, it must be a new stream, and the podium starts over. Places
  older than 12 hours are dropped. Between them, these cover a missed Stream Online (Streamer.bot
  started after going live).
- One viewer may hold more than one place. Points are not refunded (the owner's decision).
- The reward is matched by its name (`First`, `Second`, `Third`, ignoring case), so renaming a
  reward means changing `PodiumRedeem.cs` too.

## Overlay URL parameters

| Param   | Default                |                                                      |
| ------- | ---------------------- | ---------------------------------------------------- |
| `ws`    | `ws://127.0.0.1:8080/` | Streamer.bot WebSocket server                        |
| `empty` | `show`                 | `hide` hides the card until the first claim          |
| `open`  | `up for grabs`         | Text shown on an open place                          |
| `debug` | off                    | `1` shows a status chip: connection and last message |
| `demo`  | off                    | `1` renders sample names without connecting          |

## Install on the rig

The rig already serves `http://127.0.0.1:7474/clipso/` from
`E:\Streaming\Overlays\clip-shoutout\overlay\` (scheduled task `Dotablaze Clip Overlay Server`),
and the page loads its fonts from `../fonts/` in that folder.

1. Copy `overlay/` to `E:\Streaming\Overlays\clip-shoutout\overlay\podium\`. Check that
   `http://127.0.0.1:7474/clipso/podium/index.html?debug=1` returns 200 on the rig.
2. Streamer.bot (1.0.x), with a copy of `data\` taken first:
   - Add three actions, each with one **Core > C# > Execute C# Code** sub-action holding the
     file's source. Click **Find Refs**, then **Compile**.
   - `Podium - Redeem`: three triggers, **Twitch > Channel Reward > Reward Redemption**, one
     each for First, Second and Third.
   - `Podium - Reset`: trigger **Twitch > General > Stream Online**.
   - `Podium - Fetch`: no trigger.
   - Put `Podium - Redeem` and `Podium - Reset` in a new **blocking** action queue named
     `Podium`. Streamer.bot reuses one compiled instance per action, and its `args`, so on the
     non-blocking Default queue, claims that land together all read the last claim's
     arguments. A test with three claims fired at once showed all three as the third viewer
     until the queue was blocking.

   Remote install with Streamer.bot closed instead: add the actions to `data\actions.json`.
   Each C# sub-action is `type` 99999 with `byteCode` set to the base64 source. The
   Reward Redemption trigger is type 112 with a `rewardId`. Stream Online is type 154 (both
   values are from `Streamer.bot.Common.dll` 1.0.7). The reward ids are in
   `data\twitch_rewards.json`. The queue is `{"id","name":"Podium","blocking":true}` in
   `queues`, with each action's `queue` set to that id.

3. OBS: add one browser source named `Podium`, URL
   `http://127.0.0.1:7474/clipso/podium/index.html`, 400x220, **Shutdown source when not
   visible** off. Add it to each scene with Add Existing, and scale or move it per scene so it
   stays clear of the alerts, the feed and the cams.
4. Start order does not matter: the page reconnects and fetches the podium whenever
   Streamer.bot comes up.

## Test (not live)

- Run `DoAction` `Podium - Redeem` over the WebSocket with args
  `{"rewardName":"First","user":"Test","userName":"test","silent":true}`. The podium shows
  Test in 1st, and `silent` keeps the callout out of chat. Leave it out to test the callout too.
  Then run `Podium - Reset`, which empties the podium.
- `?debug=1` on the source URL shows `connected | state` once the fetch comes back.

## Rollback

1. OBS: delete the `Podium` source, or restore the scene-collection backup.
2. Streamer.bot: disable or delete the three `Podium - *` actions, or restore the `data\`
   copy with Streamer.bot closed.
3. Delete `E:\Streaming\Overlays\clip-shoutout\overlay\podium\`.
