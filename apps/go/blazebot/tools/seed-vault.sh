#!/usr/bin/env bash
# Writes blazebot's Discord and Twitch secrets to Vault and prints the bot
# invite URL. Run it in your own terminal, never through an agent: it handles
# secrets, and nothing here prints them.
#
# Usage: TWITCH_CLIENT_ID=<id> ./seed-vault.sh
#   TWITCH_CLIENT_ID    preset for the client ID prompt; else the stored one
#   SKIP_TWITCH=1       leave Twitch as it is (empty on a first run)
#   TEST_GUILD_ID=<id>  lock the invite URL to that server
#   VAULT_PATH, VAULT_ADDR override where the secrets are written
# Needs: curl, jq and a Vault token (it runs `vault login` if needed).
set +x # tracing would echo the secrets
set -euo pipefail

# Manage Roles, View Audit Log, View Channel, Send Messages, Embed Links, Attach Files, Read Message History.
INVITE_PERMISSIONS=268553344
VAULT_PATH="${VAULT_PATH:-kv/dotablaze-tech-blazebot}"
export VAULT_ADDR="${VAULT_ADDR:-https://vault.jdwlabs.com}"

die() {
  echo "$*" >&2
  exit 1
}

vault token lookup >/dev/null 2>&1 || vault login -no-print || die "vault login failed"

# `vault kv put` replaces the whole secret, so any read failure other than
# "nothing there yet" must stop here rather than wipe what is stored. The
# version read is checked again on write, so a change made meanwhile is never
# overwritten.
errors=$(mktemp)
trap 'rm -f "$errors"' EXIT
# Secrets reach jq through pipes: a here-string may be written to a temp file.
if secret=$(vault kv get -format=json "$VAULT_PATH" 2>"$errors"); then
  existing=$(printf '%s' "$secret" | jq -c '.data.data // {}')
  version=$(printf '%s' "$secret" | jq -r '.data.metadata.version')
elif grep -q "No value found" "$errors"; then
  existing='{}'
  version=0
else
  cat "$errors" >&2
  die "could not read ${VAULT_PATH}; nothing written"
fi
unset secret
[[ "$version" =~ ^[0-9]+$ ]] || die "could not read the version of ${VAULT_PATH}; nothing written"
stored() { printf '%s' "$existing" | jq -r --arg k "$1" '.[$k] // empty'; }

read -rp "Discord application ID: " app_id
[[ "$app_id" =~ ^[0-9]+$ ]] || die "the application ID is a number (Developer Portal > General Information)"
read -rsp "Discord bot token (blank keeps the stored one): " bot_token
echo
[ -n "$bot_token" ] || bot_token=$(stored discord_bot_token)
[ -n "$bot_token" ] || die "no bot token given and none stored"

# Secrets travel by builtin and stdin, never argv, so the process list cannot show them.
reply=$(printf 'Authorization: Bot %s\n' "$bot_token" |
  curl -sS -H @- -A 'DiscordBot (seed-vault, 1.0)' -w '\n%{http_code}' https://discord.com/api/v10/users/@me) ||
  die "could not reach Discord; nothing written"
status=${reply##*$'\n'}
[ "$status" = 200 ] || die "Discord rejected the bot token (HTTP ${status}); nothing written"
body=${reply%$'\n'*}
bot_id=$(jq -r '.id // empty' <<<"$body")
echo "Token is for bot $(jq -r '.username // "?"' <<<"$body") (id ${bot_id})."
[ "$bot_id" = "$app_id" ] || die "that token belongs to application ${bot_id}, not ${app_id}; nothing written"

twitch_id=$(stored twitch_client_id)
twitch_secret=$(stored twitch_client_secret)
if [ "${SKIP_TWITCH:-}" = 1 ]; then
  echo "Skipping Twitch."
else
  default_id=${TWITCH_CLIENT_ID:-$twitch_id}
  read -rp "Twitch client ID${default_id:+ [${default_id}]}: " entered_id
  twitch_id=${entered_id:-$default_id}
  [ -n "$twitch_id" ] || die "no Twitch client ID given and none stored (SKIP_TWITCH=1 skips Twitch); nothing written"
  read -rsp "Twitch client secret (blank keeps the stored one): " entered_secret
  echo
  twitch_secret=${entered_secret:-$twitch_secret}
  [ -n "$twitch_secret" ] || die "no Twitch secret given and none stored (SKIP_TWITCH=1 skips Twitch); nothing written"

  # The response holds an access token, so only the status is kept. jq -j: a
  # trailing newline would end up in grant_type and Twitch rejects it.
  status=$(TS="$twitch_secret" jq -jn --arg ci "$twitch_id" \
    '"client_id=\($ci|@uri)&client_secret=\(env.TS|@uri)&grant_type=client_credentials"' |
    curl -sS -o /dev/null -w '%{http_code}' -X POST https://id.twitch.tv/oauth2/token --data-binary @-) ||
    die "could not reach Twitch; nothing written"
  [ "$status" = 200 ] || die "Twitch rejected the client ID and secret (HTTP ${status}); nothing written"
  echo "Twitch credentials are valid."
fi

# All three properties are always written, empty if unused: External Secrets
# fails the whole Secret when one it asks for is missing.
printf '%s\n' "$existing" |
  BT="$bot_token" TI="$twitch_id" TS="$twitch_secret" \
    jq '. + {discord_bot_token: env.BT, twitch_client_id: env.TI, twitch_client_secret: env.TS}' |
  vault kv put -cas="$version" "$VAULT_PATH" - >/dev/null ||
  die "could not write ${VAULT_PATH}; if it changed since it was read, run this again"
echo "Wrote discord_bot_token, twitch_client_id, twitch_client_secret to ${VAULT_PATH}."

invite="https://discord.com/oauth2/authorize?client_id=${app_id}&permissions=${INVITE_PERMISSIONS}&scope=bot%20applications.commands"
if [ -n "${TEST_GUILD_ID:-}" ]; then
  invite+="&guild_id=${TEST_GUILD_ID}&disable_guild_select=true"
fi
cat <<MSG

Enable Server Members, Presence and Message Content intents (Developer Portal >
Bot), or the gateway refuses the connection. Then invite the bot:
${invite}
MSG
