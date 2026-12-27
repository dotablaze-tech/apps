# bot-secrets

`store_bot_secrets.py` stores the Twitch and Discord keys of clipbot and blazebot as Kubernetes Secrets. It is a
temporary exception to keeping secrets in Vault.

| Secret                | Namespace            | Keys                                                                                                         |
| --------------------- | -------------------- | ------------------------------------------------------------------------------------------------------------ |
| `clipbot-keys-non`    | `dotablaze-tech-non` | `TWITCH_CLIENT_ID`, `TWITCH_CLIENT_SECRET`, `TWITCH_REFRESH_TOKEN`, `TWITCH_BROADCASTER_ID`, `TWITCH_BOT_ID` |
| `clipbot-keys-prd`    | `dotablaze-tech-prd` | the same five                                                                                                |
| `blazebot-twitch-non` | `dotablaze-tech-non` | `TWITCH_CLIENT_ID`, `TWITCH_CLIENT_SECRET`                                                                   |
| `blazebot-keys-prd`   | `dotablaze-tech-prd` | `DISCORD_BOT_TOKEN`, `TWITCH_CLIENT_ID`, `TWITCH_CLIENT_SECRET`                                              |

The test blazebot's Discord token stays in Vault.

## Running it

Only with the owner's approval for that run. The owner types the two values into private cards; the script gets the
card files, never the values.

```bash
./store_bot_secrets.py invite --discord-app-id <id>
./store_bot_secrets.py store --discord-app-id <id> --twitch-secret-file <file> --discord-token-file <file>
```

Run `store` in the background with a time limit over 15 minutes, and read the link from its output: in the foreground the
link may not show until the command ends, and a stopped command loses the click.

`store` checks the cluster, both keys and the Discord intents, then prints a link and waits up to 10 minutes. The owner
opens it signed in to Twitch as DotablazeBot, in a browser on the same machine: Twitch returns to
`http://localhost:3000/callback`, which must be the app's redirect address. Nothing is written until every check has
passed and the cluster has accepted every Secret it is about to write in a dry run.

- It reads and deletes only files directly inside `~/.t3/userdata/secrets/files`, where the private cards are kept.
- It never prints a value or passes one as an argument.
- It deletes both card files as soon as it has read them, and on every exit. If it never started, delete them yourself.
- An existing Secret that would change stops the run. `--replace` allows it. A Secret that is already right is left alone.
- If only some were written, run it again with the same values and `--replace`. That needs a new click on Authorize.

A new Twitch secret has to reach all four Secrets, so run `store` again with `--replace`. To end only our access, disconnect
the app in DotablazeBot's Twitch settings; the clip bot then needs a new `store` run.

## Tests

```bash
npx nx test bot-secrets
```

They use a fake `kubectl` and a fake Twitch and Discord on localhost, and need no cluster or account.
