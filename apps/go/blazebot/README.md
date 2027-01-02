# Blazebot

Discord bot written in Go, replacing the third-party bots on the Dotablaze server (MEE6, Streamcord, carl-bot). This app
is the wiring; features live as modules in [`libs/go/blazebot`](../../../libs/go/blazebot). Today it has `/ping`,
welcome messages with auto-roles, XP levels, Twitch go-live alerts, posts for members' own streams, the Live role and the
audit log.

## Configuration

| Env                    | Purpose                                                                         |
| ---------------------- | ------------------------------------------------------------------------------- |
| `DISCORD_BOT_TOKEN`    | Required                                                                        |
| `MODE`                 | `local` (default), `non` or `production`                                        |
| `WHITELISTED_GUILDS`   | Comma-separated guild IDs. Enforced whenever set; required outside `production` |
| `DATABASE_URL`         | A `postgres://` DSN. Any other form (such as `jdbc:`) is ignored                |
| `DATABASE_HOST`        | With the next four, used instead (TLS required) when there is no `postgres://`  |
| `DATABASE_PORT`        | Default `5432`                                                                  |
| `DATABASE_NAME`        |                                                                                 |
| `DATABASE_USER`        |                                                                                 |
| `DATABASE_PASSWORD`    |                                                                                 |
| `GUILD_CONFIG_FILE`    | Default `/etc/blazebot/guilds.json`; only the default path may be missing       |
| `TWITCH_CLIENT_ID`     | Optional. Twitch features are off unless both Twitch values are non-empty       |
| `TWITCH_CLIENT_SECRET` | Optional                                                                        |
| `API_PORT`             | Probe port, default `8080`                                                      |
| `DEBUG`                | `true` for debug logs                                                           |

With no `WHITELISTED_GUILDS` (production only) the bot serves every guild it is in and registers commands globally.
Otherwise it ignores events from other guilds and registers commands per listed guild.

The Discord application needs the Server Members, Presence and Message Content privileged intents enabled.

## Guild config

Declarative and not secret: which features are on in which guild. Postgres holds state only. Every guild, channel and
role ID is a **string**.

Each module reads its section once at startup. A section that does not decode, including one with a key the module does
not know, is logged as an error and leaves that module off for the guild; the rest of the bot keeps running.

```json
{
  "guilds": {
    "111111111111111111": {
      "audit": { "channel_id": "222222222222222222" },
      "welcome": { "channel_id": "333333333333333333" }
    }
  }
}
```

The section names and fields above are illustrative: each module defines and decodes its own section, and an absent or
`null` section means the module is off for that guild.

### `welcome`

```json
"welcome": {
  "channel_id": "1577610160975642777",
  "template": "Hey {user}, welcome to **{server}**!",
  "auto_role_ids": ["1577610507244933120"],
  "server_name": "Blazebot Test (non)"
}
```

| Key             | Meaning                                                                            |
| --------------- | ---------------------------------------------------------------------------------- |
| `channel_id`    | Where new members are welcomed, as they join. Omit for no message                  |
| `template`      | `{user}` mentions the member, `{server}` is the guild name. Has a default          |
| `auto_role_ids` | Roles given once the member is past rules screening. Other roles are never touched |
| `server_name`   | Used for `{server}` only when the guild name is not cached                         |

- Bots are skipped. A member who leaves and rejoins is welcomed and granted again.
- The welcome carries a built-in banner image, which needs Attach Files and Embed Links in the channel; if Discord
  refuses it, the text is posted alone.
- As the guild's member list loads, non-pending members who joined in the last 7 days and have no recorded grant get
  any missing auto-role, up to 100 per guild load, so joins during downtime are not missed. Older members are never
  changed. After a grant, a role a moderator removes stays removed. Joins the bot was offline for get no welcome
  message.
- A role Discord refuses with a 403 (missing permission, or above the bot's role) is logged. If the member got or held
  none of the auto-roles, nothing is recorded and the catch-up above retries at the next start or reconnect; fix the
  cause within the 7 days. Otherwise the grant is recorded, as it is for a deleted role, so a retry cannot put back a
  removed role. Network and server errors are retried on the member's next update or the next restart.
- The bot needs Manage Roles, with its own role above every auto-role.
- Outside `MODE=production`, `/simulate-join` (Manage Server) forgets your record and runs the join again for you.

### `levels`

XP on MEE6's curve: 15 to 25 XP for a message, at most once a minute per member. Bots, webhooks, system notices, direct
messages and excluded channels (and their threads) earn nothing.

```json
"levels": {
  "levelup_channel_id": "444444444444444444",
  "excluded_channel_ids": ["555555555555555555"],
  "bot_channel_ids": ["444444444444444444"],
  "tiers": [
    { "level": 5, "role_id": "666666666666666666", "name": "Spark" },
    { "level": 10, "role_id": "777777777777777777", "name": "Ember" }
  ],
  "stack_tiers": false,
  "shadow": false,
  "levelup_message": "GG {user}, you just advanced to level {level}!"
}
```

| Key                    | Meaning                                                                                 |
| ---------------------- | --------------------------------------------------------------------------------------- |
| `levelup_channel_id`   | Where level-ups are announced. Omit to announce nothing                                 |
| `excluded_channel_ids` | Channels that earn no XP                                                                |
| `bot_channel_ids`      | Channels where level commands reply publicly, as in the level-up channel                |
| `tiers`                | Roles granted from a level up                                                           |
| `stack_tiers`          | `false` (default): only the highest tier, lower ones are removed. `true`: keep them all |
| `shadow`               | Count XP but post nothing and change no roles; intended changes are logged              |
| `levelup_message`      | `{user}` and `{level}` are replaced. Defaults to the text above                         |

Tier roles are applied on level-up and, for everyone with XP, whenever the guild becomes available (each start). A role
above a member's level is never removed, so members keep a tier they earned before its threshold was raised; without
`stack_tiers`, tiers they have reached are not held beside it, and the same goes for a higher tier given by hand.
Announcements, `/rank` and `/levels stats` go by level, not by the role held. Roles not listed in `tiers` are never
touched. The bot needs Manage Roles and its own role above the tier roles.

A tier whose `name` is Spark, Ember, Flame, Blaze or Inferno (any case) shows its emblem on the level-up that reaches it
and in `/rank` while it is the member's highest tier (replacing the avatar); announcing it needs Embed Links and Attach
Files in the level-up channel. If Discord refuses the upload with a 403, the level-up is posted without the emblem.

`/rank [user]` shows level, progress, total XP and place; `/leaderboard [page]` lists ten members a page. Replies are
visible only to the caller outside `bot_channel_ids` and the level-up channel.

### Growing the levels

`/levels stats` (needs Manage Server, visible only to the caller) shows how many members earned XP in the last 30 days
and how many of them hold each tier as their highest. It leaves out the median time to Spark, which the `member_xp`
table can't answer because it keeps only totals.

| Sign                                                    | Do this                                |
| ------------------------------------------------------- | -------------------------------------- |
| Someone nears Inferno                                   | Add tiers on top                       |
| More than 10% of monthly chatters are at Blaze or above | Add tiers on top                       |
| New members reach Spark in under a week                 | Add a step below it; don't raise Spark |
| Fewer than 10% of monthly chatters hold any tier        | Add XP sources before changing tiers   |

Levers, least disruptive first:

1. Tiers on top.
2. Tier perks.
3. New XP sources: voice, Twitch chat, events.
4. XP events, tried in shadow mode first.
5. Seasonal leaderboards.
6. Raising thresholds, last.

### Importing from MEE6

```bash
blazebot import-mee6 --source-guild <MEE6 server id> --target-guild <server to write> [--dry-run] [--allow-decrease]
```

Copies MEE6's public leaderboard into the database; it reads the same environment as the bot and does not connect to
Discord. MEE6's XP and message counts replace what is held for each listed member; others are left alone. Like a boot,
it first creates any missing schema. Source and target differ when rehearsing in a test server. In the cluster:
`kubectl exec -n <namespace> deploy/<deployment> -- /app/main import-mee6 ...`.

- `--dry-run` prints what would be added, changed or lowered and writes no XP.
- If anyone's XP or message count would go down, the run writes nothing and exits non-zero. `--allow-decrease`
  overwrites them anyway; read the `decrease` rows of a dry run first, because what they lose cannot be recovered from
  the bot. Shadow mode counting beside MEE6 can leave a few members ahead of it.
- Import once, at cutover. Importing again after the bot has taken over from MEE6 is normally wrong: MEE6's numbers are
  stale by then, and `--allow-decrease` would throw away XP earned since.
- After a real run it fetches the leaderboard again and lists every row that differs, exiting non-zero if any does.
- **Then restart the bot** (`kubectl rollout restart -n <namespace> deploy/<deployment>`). Tier roles for imported XP
  are granted by the backfill that runs at start, not by the import.

### `promo`: members' own streams

Posts a member's Twitch stream, link and title, when their Discord presence starts showing it. Off unless the section
sets all three keys:

```json
"promo": {
  "enabled": true,
  "channel_id": "888888888888888888",
  "min_level": 5
}
```

`min_level` is the [level](#levels) a member needs when the stream starts; 5 matches the Spark tier.
Members are posted at most once every 6 hours and once per stream, and nobody is pinged. `/promo off` opts the caller out
and `/promo on` back in.

Only members who show their streams in Discord (a connected Twitch account with activity sharing on) can be posted. A
stream that began while the bot was not running is never posted. One that vanishes from the presence for under 30
minutes counts as the same stream; that is kept in memory, so a stream longer than 6 hours can be posted twice if the
bot restarts during such a gap.

### `twitch`: go-live alerts

Needs both Twitch credentials; without them the module logs one warning and stays off. Channels are polled every minute
and each stream is announced once per guild, including across restarts. State follows the Twitch account, not its name;
after a rename, update `login`.

Delivery is at least once, because a missed alert is worse than a rare duplicate. A stream can be posted twice if the
bot crashes between sending and saving, or if a send times out after Discord accepted it. A stream already live at the
first deploy is announced once, so cut over from the old bot while the channels are offline.

A stream that drops and returns under a new Twitch stream ID within 15 minutes of when it was last seen live (a weak
mobile signal does this) is the same session: the earlier alert stays, with its start time, nothing is posted and the
role is not pinged again. The last-seen time is refreshed every 5 minutes, so in practice the window is 10 to 15
minutes. The last-seen time is stored with the stream state, so a bot restart inside the window stays quiet too. The first
poll after this change reads the old rows' last write as the last-seen time.

The `full` alert shows the brand banner (built into the binary) as the embed image and the Twitch stream preview as its
thumbnail; if Discord refuses the upload with a 403, the alert is posted without the banner. `compact` has no art.

```json
"twitch": {
  "subscriptions": [
    { "login": "dotablaze", "channel_id": "222222222222222222", "ping_role_id": "333333333333333333", "style": "full" },
    { "login": "imnoura", "channel_id": "444444444444444444", "style": "compact" }
  ]
}
```

| Key            | Purpose                                                                                |
| -------------- | -------------------------------------------------------------------------------------- |
| `login`        | Twitch login, once per guild                                                           |
| `channel_id`   | Where the alert is posted                                                              |
| `ping_role_id` | Optional role the `full` alert mentions; `compact` ignores it and warns at start       |
| `style`        | `full` (default): text, embed and Watch Stream button. `compact`: three lines, no ping |

The bot needs View Channel, Send Messages, Embed Links and Attach Files (for the banner) there, and permission to mention the ping role (a mentionable
role, or Mention Everyone).

A login Twitch does not know is logged once and looked up again hourly (or at the next restart); until then it costs no
request.

### `live`: Live role

Members have the role while their Discord presence shows them streaming. Bots are skipped.

**The role is entirely bot-managed**: while a member streams they have it, otherwise the bot removes it, including from
someone given it by hand and on startup. Use a role that means nothing else.

Every five minutes the bot re-checks all members, so a change Discord failed to make is retried. After a refusal that
retrying will not fix (HTTP 400, 403 or 404, such as a role above the bot's) that member is left alone for ten minutes
and the failure is logged once.

```json
"live": { "role_id": "555555555555555555" }
```

The bot needs Manage Roles, and its own role must sit above this one.

Because the bot strips the role from everyone else, it refuses to manage one that is `@everyone` (the guild ID), is
managed by an integration or bot, or grants any permission. It logs an error and leaves the module off for that guild
until the role is fixed. The role is checked when the guild loads and again whenever it is edited.

### `audit`: the server logs

Posts one embed per event to each log channel: joins, leaves and kicks, role and nickname changes, bans, message edits
and deletes (single and bulk), and role creation, changes and deletion.

```json
"audit": {
  "outputs": [
    { "channel_id": "222222222222222222", "scope": "public" },
    { "channel_id": "333333333333333333", "scope": "all" }
  ],
  "ignored_channel_ids": ["444444444444444444"],
  "private_channel_ids": ["555555555555555555"],
  "retention_days": 7
}
```

| Key                   | Meaning                                                                                 |
| --------------------- | --------------------------------------------------------------------------------------- |
| `outputs`             | The log channels. `scope` is `public` (default) or `all`; an unknown scope means public |
| `channel_id`          | Shorthand for one `public` output, kept for older configs; it combines with `outputs`   |
| `ignored_channel_ids` | Optional. Messages there (and in their threads) are neither cached nor logged           |
| `private_channel_ids` | Optional. Private channels (and their threads) that `public` logs show too              |
| `retention_days`      | Optional, default 7. How long message copies are kept to show edits and deletes         |

At least one output with a `channel_id` is needed, or the audit log is off for the guild.

Two logs split who reads what:

- A `public` log is the staff log, for Mods, Admins and up. It shows every server event, plus messages in channels
  @everyone can see.
- An `all` log is the Board log, for the owner and the Board role only. It also shows messages in private channels and
  private threads, so its channel must be hidden from everyone else.

The bot needs View Audit Log in the server, and View Channel, Send Messages and Embed Links in each log channel.

- The bot posts nothing to an `all` log whose channel @everyone can view (or is not in the server). It logs one error
  when the guild loads or at the first post, and uses the channel again once it is hidden. Entries refused meanwhile
  are not posted later. Other logs carry on.
- Messages are copied to `message_cache` as they arrive, bot messages included, so that an edit or delete can show what
  was said. Log channels and blazebot's own messages are never copied or logged.
- A channel is private when it is a private thread, when @everyone is denied View Channel (including by a synced
  category), or when it is a thread of such a channel. Only `all` logs show it unless it is listed in
  `private_channel_ids`. A channel the bot has no information about is logged nowhere; `ignored_channel_ids` always
  wins.
- Each event is fetched and matched once, then posted to every log that covers its channel.
- "by <someone>" comes from the audit log. A post waits up to 5 seconds for the matching entry and goes out without it
  otherwise, which is normal for self-deletes and self-assigned roles.
- Discord counts a moderator's further deletes of the same author's messages on the first audit entry without
  announcing it again, so only the first of such a run names the moderator.
- Deleting a message that was never cached (older than the retention, or sent while the bot was down) logs only the
  channel and message ID.
- At most 100 posts wait per log channel; more are dropped with a warning. Each log has its own queue, so a slow or
  failing log channel does not hold up the other.
- An edit that removes attachments lists their names.
- A deleted message's copy is removed once every log it went to has posted it. If any post fails, the copy stays until
  retention.
- Quick successive edits of one role may be logged as a single change, because Discord's events can be handled out of
  order and carry no version.
- On shutdown, waiting posts go out without an executor, within 5 seconds; any left over are counted in the log.

## Permission check

When a guild first loads after a start, the bot logs one `missing Discord permissions` warning listing what the
switched-on features lack there: channel permissions, Manage Roles, roles not below the bot's highest role, View Audit
Log, and a ping role it cannot mention. With nothing missing it logs `Discord permissions are complete`. It only reads,
never stops the bot, and does not check again until the next start.

## Running locally

```bash
docker run --rm -d --name blazebot-pg -e POSTGRES_PASSWORD=local -p 127.0.0.1:5432:5432 postgres:18

export DATABASE_URL='postgres://postgres:local@127.0.0.1:5432/postgres?sslmode=disable'
export MODE=local WHITELISTED_GUILDS=<test guild id> GUILD_CONFIG_FILE=./guilds.json
echo '{"guilds":{}}' > guilds.json # an explicitly named config file must exist
read -rsp 'Bot token: ' DISCORD_BOT_TOKEN && export DISCORD_BOT_TOKEN

go run ./apps/go/blazebot
```

Run those from the workspace root. The schema is created on boot.

- `GET /liveness`: 200 while the process runs, including during migrations. 503 once the Discord gateway has been lost
  for more than 15 minutes, so the pod restarts instead of staying up offline.
- `GET /readiness`: 200 once the gateway has sent READY, while it is connected and the database answers.
- `main healthcheck`: the container's HEALTHCHECK.

## Adding a module

A module is a package under `libs/go/blazebot` implementing `bot.Module`, listed in `modules()` in
[`main.go`](main.go). [`ping`](../../../libs/go/blazebot/ping/ping.go) is the smallest example.

```go
type module struct{}

func New() bot.Module { return module{} }

func (module) Name() string { return "welcome" }

func (module) Init(r *bot.Router, d bot.Deps) error {
	bot.On(r, func(ctx context.Context, e *discordgo.GuildMemberAdd) {
		var cfg struct {
			RoleID string `json:"role_id"`
		}
		ok, err := d.Guilds.Section(e.GuildID, "welcome", &cfg)
		if err != nil {
			d.Log.Error("guild config", "error", err)
		}
		if !ok {
			return
		}
		if err := d.Discord.GuildMemberRoleAdd(e.GuildID, e.User.ID, cfg.RoleID, discordgo.WithContext(ctx)); err != nil {
			d.Log.Error("add role", "error", err)
		}
	})
	return nil
}
```

- Slash commands: `r.Command(&discordgo.ApplicationCommand{...}, handler)`.
- Background loops: also implement `bot.Runner`.
- Call Discord only through `d.Discord`. A missing method is added to `bot.Discord` and `bottest.FakeDiscord`.
- Handlers run concurrently across events.
- Events from disallowed guilds never reach handlers, but `Ready` and `d.State` still list every guild: check
  `d.Cfg.GuildAllowed` before acting on those.

Test with the fake gateway:

```go
gw := bottest.NewGatewayWith(t, bottest.Options{
	GuildsJSON: `{"guilds":{"1":{"welcome":{"role_id":"2"}}}}`,
}, welcome.New())
gw.Send(&discordgo.GuildMemberAdd{Member: &discordgo.Member{GuildID: "1", User: &discordgo.User{ID: "3"}}})
// gw.Discord.Calls now holds GuildMemberRoleAdd("1", "3", "2")
```

## Adding a migration

Add `libs/go/blazebot/store/migrations/NNNN_name.sql`. Files run once each on boot, in filename order, each in its own
transaction, tracked in `blazebot.schema_migrations`. Tables live in the `blazebot` schema (the connection's
`search_path`).

`0001_core` to `0005_welcome` ship the whole first-release schema: audit's message cache, member XP and the MEE6
import snapshot, Twitch stream state and the welcome record. A schema change is a migration review on its own, so the
feature modules built on these tables rather than adding files; `0006_promo` came later, with its module. A lower number
can run after a higher one, so a new file may depend only on files already released. Never edit a file that has shipped.

The real-database migration test is skipped without a server URL. It creates a database of its own (the user needs
CREATEDB), migrates it and drops it, so it leaves every other database alone:

```bash
BLAZEBOT_TEST_DATABASE_URL="postgres://postgres:x@127.0.0.1:55432/postgres?sslmode=disable" go test -count=1 ./libs/go/blazebot/store/
```

The store tests of the feature modules write rows to the shared tables, so they still need a loopback URL and
`BLAZEBOT_TEST_DATABASE_THROWAWAY=1`.

## Seeding secrets

For now the Twitch keys, and production's Discord token, go into Kubernetes Secrets instead of Vault, together with
clipbot's: see [`tools/bot-secrets`](../../../tools/bot-secrets/README.md). The test bot's Discord token stays in Vault
(`kv/dotablaze-tech-blazebot`).

## Commands

```bash
npx nx run-many -t lint test build -p blazebot go-blazebot
```
