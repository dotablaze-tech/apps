#!/usr/bin/env bash
# Authorizes clipbot for clips:edit and writes every secret to Vault in one go.
# Run it in your own terminal, never through an agent: it handles the client
# secret and mints a refresh token, and nothing here prints either of them.
#
# Usage: TWITCH_CLIENT_ID=<id> TWITCH_BROADCASTER_ID=<id> ./seed-vault.sh
# Needs: curl, jq, python3 and a Vault token (it runs `vault login` if needed).
set +x # tracing would echo the secrets
set -euo pipefail

: "${TWITCH_CLIENT_ID:?set TWITCH_CLIENT_ID}"
: "${TWITCH_BROADCASTER_ID:?set TWITCH_BROADCASTER_ID}"
VAULT_PATH="${VAULT_PATH:-kv/dotablaze-tech-clipbot}"
export VAULT_ADDR="${VAULT_ADDR:-https://vault.jdwlabs.com}"
# The listener below answers this redirect, so it must stay on localhost.
REDIRECT_URI="http://localhost:3000/callback"

die() {
  echo "$*" >&2
  exit 1
}

vault token lookup >/dev/null 2>&1 || vault login -no-print || die "vault login failed"

# `vault kv put` replaces the whole secret, so any read failure other than
# "nothing there yet" must stop here rather than replace the clip key and break
# the chat command. The version read is checked again on write, so a change
# made meanwhile is never overwritten.
errors=$(mktemp)
trap 'rm -f "$errors"' EXIT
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

read -rsp "Twitch client secret: " client_secret
echo
[ -n "$client_secret" ] || die "no client secret given; nothing written"
state=$(openssl rand -hex 16)
auth_url="https://id.twitch.tv/oauth2/authorize?response_type=code&client_id=${TWITCH_CLIENT_ID}&redirect_uri=${REDIRECT_URI}&scope=clips:edit&force_verify=true&state=${state}"
# Twitch redirects the browser to localhost:3000; this listener reads the code
# from that request, so nothing has to be copied by hand. It only works when
# port 3000 of the browser's machine reaches this one. Requests without the
# right state are ignored, and the timeout stops an idle connection blocking it.
listener() {
  STATE="$state" python3 -I -c '
import http.server, os, sys, time, urllib.parse
result = []
class H(http.server.BaseHTTPRequestHandler):
    timeout = 3
    def do_GET(self):
        q = urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query)
        ours = q.get("state") == [os.environ["STATE"]]
        code = q.get("code", [""])[0]
        self.send_response(200 if ours else 400); self.end_headers()
        if ours:
            result.append(code)
            self.wfile.write(b"Done, you can close this tab." if code else b"Twitch returned no code, see the terminal.")
    def log_message(self, *a): pass
class S(http.server.HTTPServer):
    timeout = 1
    def handle_error(self, *a): pass
try:
    server = S(("127.0.0.1", 3000), H)
except OSError as e:
    sys.exit(f"cannot listen on port 3000: {e.strerror}")
print("ready", flush=True)
deadline = time.monotonic() + 600
while not result and time.monotonic() < deadline:
    server.handle_request()
print(result[0] if result else "", flush=True)'
}
coproc LISTEN { listener; }
# bash unsets LISTEN as soon as the listener exits, so keep our own copy of its fd.
exec {listen_fd}<&"${LISTEN[0]}"
read -r ready <&"$listen_fd" || die "the listener did not start; nothing written"
[ "$ready" = ready ] || die "the listener did not start; nothing written"
echo "Approve clipbot in the browser (signed in as the broadcaster), within 10 minutes:"
echo "$auth_url"
read -r code <&"$listen_fd" || die "the listener stopped; nothing written"
[ -n "$code" ] || die "no code returned (did you click Authorize?); nothing written"

# Secrets travel by env and stdin, never argv, so the process list cannot show them.
# jq -j, not -r: a trailing newline lands in the last form field and Twitch rejects the grant.
token_json=$(CS="$client_secret" CODE="$code" jq -jn --arg ci "$TWITCH_CLIENT_ID" --arg r "$REDIRECT_URI" \
  '"client_id=\($ci|@uri)&client_secret=\(env.CS|@uri)&code=\(env.CODE|@uri)&grant_type=authorization_code&redirect_uri=\($r|@uri)"' |
  curl -sf -X POST https://id.twitch.tv/oauth2/token --data-binary @-) || die "token exchange failed; nothing written"
refresh_token=$(printf '%s' "$token_json" | jq -r '.refresh_token // empty')
scopes=$(printf '%s' "$token_json" | jq -r '.scope // [] | join(" ")')
[ -n "$refresh_token" ] || die "no refresh token returned; nothing written"
[ "$scopes" = "clips:edit" ] || die "unexpected scopes: ${scopes}; nothing written"

# Whoever clicked Authorize owns the token, so a second signed-in account would
# otherwise be stored under the broadcaster's ID.
account=$(printf '%s' "$token_json" | jq -r '"Authorization: OAuth " + .access_token' |
  curl -sf -H @- https://id.twitch.tv/oauth2/validate | jq -r '.user_id // empty') ||
  die "could not check which account authorized; nothing written"
[ "$account" = "$TWITCH_BROADCASTER_ID" ] ||
  die "Twitch account ${account:-unknown} authorized, not ${TWITCH_BROADCASTER_ID}; nothing written"

# Re-running keeps the existing clip key, so the StreamElements command keeps working.
printf '%s\n' "$existing" |
  NEW_KEY=$(openssl rand -hex 24) CS="$client_secret" RT="$refresh_token" \
    jq --arg ci "$TWITCH_CLIENT_ID" --arg bi "$TWITCH_BROADCASTER_ID" \
    '. + {clip_key: (if (.clip_key // "") == "" then env.NEW_KEY else .clip_key end),
      client_id: $ci, client_secret: env.CS, refresh_token: env.RT, broadcaster_id: $bi}' |
  vault kv put -cas="$version" "$VAULT_PATH" - >/dev/null ||
  die "could not write ${VAULT_PATH}; if it changed since it was read, run this again"
echo "Wrote clip_key, client_id, client_secret, refresh_token, broadcaster_id to ${VAULT_PATH}."
echo "Read the key for the StreamElements command with: vault kv get -field=clip_key ${VAULT_PATH}"
