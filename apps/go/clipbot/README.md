# Clipbot

Go service behind a Twitch chat `!clip` command. It runs as its own Twitch account, reads the channel's chat over an
EventSub WebSocket, creates a clip of the live stream and replies in chat with the link. It only makes outgoing
connections, and has no public address.

## Configuration

| Env                     | Purpose                                                                        |
| ----------------------- | ------------------------------------------------------------------------------ |
| `CLIP_COMMAND`          | Required, no default: `!` plus letters or digits, such as `!clip`              |
| `CLIP_ALLOW`            | Required: `everyone` or `broadcaster` (the channel owner), who may make a clip |
| `TWITCH_CLIENT_ID`      | Twitch application client ID                                                   |
| `TWITCH_CLIENT_SECRET`  | Twitch application client secret (confidential app)                            |
| `TWITCH_REFRESH_TOKEN`  | The bot account's refresh token with exactly the scopes below                  |
| `TWITCH_BROADCASTER_ID` | Numeric Twitch user ID of the channel to read and clip                         |
| `TWITCH_BOT_ID`         | Numeric Twitch user ID of the bot account; must differ from the channel's      |
| `PORT`                  | Probe port, default `8080`                                                     |

Two instances on one channel must use different commands, or both answer.

## Authorization

The bot account authorizes the application, not the channel owner. It needs exactly `clips:edit user:read:chat
user:write:chat`. The service checks the scopes, and that the token belongs to `TWITCH_BOT_ID`, when it connects and every
hour after. Otherwise it stays not ready and retries every 5 minutes. It never revokes a token.

The chat scopes are not limited to one channel by Twitch; this service reads and writes only the configured one. The
account should be a VIP or moderator of the channel (see Behavior), must not be banned from it, and the channel's clip
settings must allow it to clip.

## Behavior

- A command is a message whose first word equals `CLIP_COMMAND`, ignoring case. A `!clip` typed as a reply to another
  message starts with `@name` and does not count.
- The bot account's own messages are ignored.
- One clip per 30s for the channel and one per 60s per viewer, silent in between. An offline or failed attempt uses the
  cooldown too.
- `!clip off` and `!clip on` (with the configured command) work for the channel owner and moderators, at any time. Only
  those two words alone count: `!clip off the wall play` asks for a clip. Only a change is confirmed. Off is held in
  memory, so a restart turns clipping on again.
- It sends nothing until a command arrives. Each instance keeps its replies at least 2s apart and at most 4 per 30s, and
  skips a reply over that.
- Twitch allows a normal account one message per second in a channel and 20 per 30s, counted across every app and
  instance using the account, and ignores it for an hour past that. The limiter is per instance and cannot see the others,
  so make the bot account a VIP or moderator of the channel: Twitch exempts those from the hour-long ignore.
- Ignored: messages older than 30s, repeats, and commands typed in another channel during a shared chat. Replies sent
  during a shared chat show in every channel in it.
- Replies are fixed sentences plus the viewer's login and the clip link. Chat text is never logged or repeated.
- A lost connection is reconnected with increasing delays. Twitch does not replay what was typed meanwhile.
- State is in memory, so run one replica and stop the old one before starting a new one.
- If Twitch replaces the refresh token, the new one is used until restart and a warning is logged. The stored one may then
  no longer work, here or in another instance sharing it, and needs a new authorization.

## Probes

`GET /liveness` is always `200` while the process runs. `GET /readiness` is `200` only while subscribed to chat.
`main healthcheck` checks liveness for the container.

## Seeding secrets

See [`tools/bot-secrets`](../../../tools/bot-secrets/README.md): it has the bot account authorize the scopes above and stores
the values as Kubernetes Secrets.

## Commands

```bash
npx nx run-many -t lint test build -p clipbot
```

## End-to-end scenarios

```bash
TWITCH_CLI=/path/to/twitch go test -tags e2e -parallel 40 ./e2e
```

Linux only. These run the built bot, unchanged, against a stand-in for Twitch: clips, permissions, bans, token refresh, rate limits and
lost connections. They need no account and take about a minute. `TWITCH_CLI` adds a run against Twitch's own
[test tool](https://dev.twitch.tv/docs/cli/). `CLIPBOT_BINARY` tests another build, and `CLIPBOT_LONG=1` with
`-timeout 95m` adds an hour-long stream. CI does not run them.
