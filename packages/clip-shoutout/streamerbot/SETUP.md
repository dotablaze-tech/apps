# Streamer.bot setup (1.0.x)

Three actions and two commands. No import string is shipped: the export format
is undocumented, base64 + gzip of Streamer.bot's internal JSON, and a hand-made
one that fails to import halfway is worse than ten minutes of clicking. After the
setup works, export it from the rig (Export > add the actions and commands) and
keep that string next to this file as the restore copy.

Names matter: the overlay calls **`Clip Reel - Fetch`** by name over WebSocket.

## 0. Servers

1. **Servers/Clients > WebSocket Server**: Auto Start on, `127.0.0.1`, port `8080`,
   endpoint `/` (already the case). Authentication may stay off. If it is ever
   turned on, leave **Enforce** off: the overlay only uses `Subscribe` and
   `DoAction`, which do not require auth unless Enforce is set.
2. **Servers/Clients > HTTP Server**: Auto Start **on**, address `127.0.0.1`,
   port `7474`. Under **Mappings** add Path `clipso`, Folder = the `overlay`
   folder on the rig (see ../README.md). Click **Start Server**.

## 1. Commands (Commands tab, right-click > Add)

| Name                  | Commands                                           | Mode / Location | Sources        | Permissions |
| --------------------- | -------------------------------------------------- | --------------- | -------------- | ----------- |
| `Clip Shoutout !so`   | `!so` (add `!shoutout` on a second line if wanted) | Basic / Start   | Twitch Message | leave open  |
| `Clip Shoutout !stop` | `!stop`                                            | Basic / Exact   | Twitch Message | leave open  |

Permissions stay open on purpose: the C# checks `isModerator` or the
broadcaster's user id, so no Streamer.bot group has to be kept in sync with the
Twitch mod list. Set a global cooldown of 5 s on `!so` to stop double fires.

## 2. Actions (Actions & Queues > Actions, right-click > Add)

For each action: right-click in **Sub-Actions** > Core > C# > **Execute C# Code**,
replace the template with the file's contents, click **Find Refs** (adds
`Newtonsoft.Json.dll` and the Twitch model assembly for the `using` lines),
then **Compile** (must report success) and **Save and Compile**.

| Action name            | Code              | Triggers (right-click in Triggers)                                                                        |
| ---------------------- | ----------------- | --------------------------------------------------------------------------------------------------------- |
| `Clip Shoutout`        | `ClipShoutout.cs` | Core > Commands > **Command Triggered** > `Clip Shoutout !so`; and Twitch > Raid > **Raid** (range min 1) |
| `Clip Shoutout - Stop` | `ClipStop.cs`     | Core > Commands > **Command Triggered** > `Clip Shoutout !stop`                                           |
| `Clip Reel - Fetch`    | `ClipReel.cs`     | none (the overlay runs it)                                                                                |

Leave each action enabled and on the default queue. If Find Refs misses one,
add it by hand in the code window's References tab: `Newtonsoft.Json.dll` from
the Streamer.bot folder, `System.Net.Http.dll` from the .NET Framework folder (the shoutout only), and the assembly that holds `Twitch.Common.Models.Api`
(the compile error names it).

The actions also accept **Twitch > Chat > Chat Message** as the trigger in place of the
commands: they then read `!so`, `!shoutout` and `!stop` from the message themselves, and no
command (or command cooldown) exists.

## What each action does

- **Clip Shoutout**, on `!so name` from a mod or the broadcaster, or on an
  incoming raid: looks the channel up, posts the chat line (bot account, falls
  back to broadcaster), sends Twitch's official shoutout (Twitch rejects it when
  offline or on cooldown, 2 min global and 60 min per channel; that is logged as
  a warning and everything else still runs), picks a clip (see
  "How the clip is chosen" in ../README.md), then broadcasts:
  `{"kind":"dz.clip","type":"shoutout","reason":"so|raid","viewers":n,"user":{login,display,avatar,game},"clip":{id,title,duration,creator,views}|null}`
- **Clip Shoutout - Stop**, on `!stop` from a mod or the broadcaster: broadcasts
  `{"kind":"dz.clip","type":"stop"}`. The overlay hides the clip and drops the queue.
- **Clip Reel - Fetch**: the reel overlay sends `DoAction` with
  `{channel, count, played, requestId}`, where `played` lists the clips shown before, oldest
  first and comma-separated; this answers with
  `{"kind":"dz.clip","type":"reel","channel":..,"requestId":..,"clips":[..]}`
  in playing order (see "How the BRB reel is ordered" in ../README.md).

All broadcasts use `CPH.WebsocketBroadcastJson`, which reaches WebSocket clients
subscribed to `General.Custom`.

## Signatures used (docs.streamer.bot, checked 2026-11-30)

`GetClipsForUserById(string userId, TimeSpan duration, int count, Boolean? isFeatured)`,
`GetClipsForUserById(string userId, int count, Boolean? isFeatured)`,
`GetClipsForUser(string userName, int count, Boolean? isFeatured)` and its
`TimeSpan` overload. In all of these `isFeatured` defaults to **true**, so the
code passes `null` to get all clips.
`TwitchGetExtendedUserInfoByLogin(string)` / `TwitchGetExtendedUserInfoById(string)`
(`UserId`, `UserLogin`, `UserName`, `Game`, `GameId`, `ProfileImageUrl`),
`GetGlobalVar<T>(string, bool persisted)`, `SetGlobalVar(string, object, bool persisted)`,
`TwitchSendShoutoutById(string userId)` returning `bool`,
`SendMessage(string message, bool useBot = true, bool fallback = true)`,
`WebsocketBroadcastJson(string data)`, `TryGetArg<T>(string, out T)`.
Trigger args: Command Triggered gives `command`, `input0`, `isModerator`, `userId`,
`broadcastUserId`, `broadcastUserName`; Raid gives `user`, `userName`, `userId`, `viewers`.
The code compiles at C# 7.3 against stubs with these signatures; it has not been
compiled inside Streamer.bot yet.
