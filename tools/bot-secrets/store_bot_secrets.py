#!/usr/bin/env -S python3 -I
"""Stores the Twitch and Discord keys of clipbot and blazebot as Kubernetes Secrets.

Reads two values from private card files, has the bot account authorize the Twitch app in a
browser on this machine, checks everything, and only then writes four Secrets. No value is ever
printed, logged or passed as an argument. Needs python3 and kubectl. See README.md.
"""

import argparse
import base64
import ctypes
import http.server
import json
import os
import resource
import secrets
import signal
import stat
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

KUBE_CONTEXT = "admin@core"
# A context name can be pointed at another cluster; this ID cannot.
KUBE_SYSTEM_UID = "bfdf06bb-62c3-4c2e-862b-578b54bc38f2"
NON, PRD = "dotablaze-tech-non", "dotablaze-tech-prd"

TWITCH_CLIENT_ID = "siulydbm51lbhnrwpznaaxjqyyybpu"  # gitleaks:allow, public
TWITCH_BROADCASTER_ID = "38316195"
TWITCH_BOT_ID = "1536971170"
SCOPES = {"clips:edit", "user:read:chat", "user:write:chat"}
TWITCH = "https://id.twitch.tv/oauth2"
CALLBACK_PORT = 3000  # registered with the Twitch app
AUTHORIZE_SECONDS = 600

DISCORD = "https://discord.com/api/v10"
TEST_DISCORD_APP_ID = "1577908643762806794"
DISCORD_SERVER_ID = "713609851506262143"  # gitleaks:allow, public
# Manage Roles, View Audit Log, View Channel, Send Messages, Embed Links, Attach Files, Read Message History.
INVITE_PERMISSIONS = 268553344
# Each intent has two flag bits: verified apps use the first, small ones the second.
INTENTS = {
    "Presence": 1 << 12 | 1 << 13,
    "Server Members": 1 << 14 | 1 << 15,
    "Message Content": 1 << 18 | 1 << 19,
}

FILE_OPTIONS = ("--twitch-secret-file", "--discord-token-file")
CARD_DIR = os.path.expanduser("~/.t3/userdata/secrets/files")


class Stop(Exception):
    """Ends the run with a message that holds no value."""


def harden():
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
    PR_SET_DUMPABLE = 4
    if ctypes.CDLL(None, use_errno=True).prctl(PR_SET_DUMPABLE, 0, 0, 0, 0) != 0:
        raise Stop("could not protect this process's memory")
    for s in (signal.SIGHUP, signal.SIGINT, signal.SIGTERM):
        signal.signal(s, lambda *_: sys.exit("interrupted; check the four Secrets before running again"))


def card_paths(argv):
    """The card files named in argv, found even when the arguments are wrong."""
    paths = []
    for i, arg in enumerate(argv):
        name, eq, value = arg.partition("=")
        if name in FILE_OPTIONS:
            paths += [value] if eq else argv[i + 1 : i + 2]
    return paths


def is_card(path, info):
    # Keeps a mistyped path from sending or deleting something that is not a card.
    if os.path.realpath(os.path.dirname(os.path.abspath(path))) != os.path.realpath(CARD_DIR):
        return False
    return stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid() and info.st_nlink == 1 and info.st_size <= 4096


def delete_cards(paths):
    kept = []
    for path in paths:
        try:
            if is_card(path, os.lstat(path)):
                os.unlink(path)
            else:
                kept.append(path)
        except FileNotFoundError:
            pass
        except OSError:
            kept.append(path)
    for path in kept:
        print(f"NOT deleted, look at it yourself: {path}", file=sys.stderr)


def read_card(path, what):
    try:
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC)
    except OSError as e:
        raise Stop(f"cannot open the card file for the {what}: {e.strerror}") from None
    with open(fd, "rb") as f:
        if not is_card(path, os.fstat(fd)):
            raise Stop(f"the file for the {what} is not a card file")
        raw = f.read()
    try:
        value = raw.decode("ascii").strip()
    except UnicodeDecodeError:
        value = ""
    if not value or any(c.isspace() or not c.isprintable() for c in value):
        raise Stop(f"the {what} is empty or holds a character that cannot be in one")
    return value


def check_not_swapped(twitch_secret, discord_token):
    # Either value sent to the other service would have to be replaced.
    if "." in twitch_secret or discord_token.count(".") != 2:
        raise Stop("a card holds the wrong kind of value; were the two cards swapped?")


# ---------- Twitch and Discord ----------


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_):
        return None  # a redirect would carry the credentials to another host


def call(url, what, form=None, headers=None):
    """Returns (status, parsed body). Error text never includes the request or the reply."""
    data = urllib.parse.urlencode(form).encode() if form else None
    agent = {"User-Agent": "DiscordBot (https://github.com/dotablaze-tech/apps, 1.0)"}
    request = urllib.request.Request(url, data=data, headers={**agent, **(headers or {})})
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect)
    try:
        with opener.open(request, timeout=20) as reply:
            status, body = reply.status, reply.read()
    except urllib.error.HTTPError as e:
        return e.code, {}
    except OSError:
        raise Stop(f"could not reach {what}") from None
    try:
        parsed = json.loads(body)
    except ValueError:
        parsed = None
    if not isinstance(parsed, dict):
        raise Stop(f"{what} sent an unreadable answer")
    return status, parsed


def check_twitch_app(client_secret):
    form = {"client_id": TWITCH_CLIENT_ID, "client_secret": client_secret, "grant_type": "client_credentials"}
    status, _ = call(f"{TWITCH}/token", "Twitch", form)
    if status != 200:
        raise Stop(f"Twitch refused the client secret (HTTP {status})")
    print("Twitch accepts the client secret.")


def check_discord_app_id(app_id):
    if not (app_id.isascii() and app_id.isdigit() and 17 <= len(app_id) <= 20):
        raise Stop("the Discord application ID is a number of 17 to 20 digits")
    if app_id == TEST_DISCORD_APP_ID:
        raise Stop("that is the test bot's Discord application; production needs its own")


def check_discord_bot(token, app_id):
    status, app = call(f"{DISCORD}/applications/@me", "Discord", headers={"Authorization": f"Bot {token}"})
    if status != 200:
        raise Stop(f"Discord refused the bot token (HTTP {status})")
    if app.get("id") != app_id:
        raise Stop("the bot token belongs to another Discord application")
    flags = app.get("flags") or 0
    off = [name for name, bits in INTENTS.items() if not flags & bits]
    if off:
        raise Stop(f"turn these on for the Discord app, under Bot: {', '.join(off)}")
    print("Discord accepts the bot token, and it belongs to the right application.")


def invite_url(app_id):
    query = {
        "client_id": app_id,
        "permissions": INVITE_PERMISSIONS,
        "scope": "bot applications.commands",
        "guild_id": DISCORD_SERVER_ID,
        "disable_guild_select": "true",
    }
    return "https://discord.com/oauth2/authorize?" + urllib.parse.urlencode(query, quote_via=urllib.parse.quote)


def authorize():
    """Waits for the bot account's click and returns the one-time code."""
    state = secrets.token_hex(16)
    answer = {}

    class Callback(http.server.BaseHTTPRequestHandler):
        timeout = 3

        def do_GET(self):
            url = urllib.parse.urlparse(self.path)
            query = urllib.parse.parse_qs(url.query)
            ours = url.path == "/callback" and secrets.compare_digest(query.get("state", [""])[0].encode(), state.encode())
            code = query.get("code", [""])[0] if ours else ""
            text = b"Received. Return to the agent, which checks it now." if code else b"Nothing was authorized."
            try:
                self.send_response(200 if ours else 400)
                self.send_header("Content-Type", "text/plain")
                self.end_headers()
                self.wfile.write(text)
            finally:
                if ours:
                    answer.setdefault("code", code)

        def log_message(self, *_):
            pass  # the request line holds the code

    # Threads, so a connection that sends nothing cannot hold up the real click.
    class Server(http.server.ThreadingHTTPServer):
        timeout = 0.2

        def handle_error(self, *_):
            pass

    try:
        server = Server(("127.0.0.1", CALLBACK_PORT), Callback)
    except OSError as e:
        raise Stop(f"cannot listen on port {CALLBACK_PORT}: {e.strerror}") from None
    with server:
        query = {
            "response_type": "code",
            "client_id": TWITCH_CLIENT_ID,
            "redirect_uri": f"http://localhost:{CALLBACK_PORT}/callback",
            "scope": " ".join(sorted(SCOPES)),
            "force_verify": "true",
            "state": state,
        }
        print(f"Open this in the browser window for DotablazeBot, within {AUTHORIZE_SECONDS // 60} minutes:")
        print(f"{TWITCH}/authorize?" + urllib.parse.urlencode(query, quote_via=urllib.parse.quote), flush=True)
        deadline = time.monotonic() + AUTHORIZE_SECONDS
        while "code" not in answer:
            if time.monotonic() > deadline:
                raise Stop("nobody clicked Authorize in time")
            server.handle_request()
    if not answer["code"]:
        raise Stop("Twitch returned no code; Authorize was not clicked")
    return answer["code"]


def refresh_token_for(code, client_secret):
    form = {
        "client_id": TWITCH_CLIENT_ID,
        "client_secret": client_secret,
        "code": code,
        "grant_type": "authorization_code",
        "redirect_uri": f"http://localhost:{CALLBACK_PORT}/callback",
    }
    status, tokens = call(f"{TWITCH}/token", "Twitch", form)
    if status != 200 or not tokens.get("access_token") or not tokens.get("refresh_token"):
        raise Stop(f"Twitch gave no login for that click (HTTP {status})")
    status, owner = call(f"{TWITCH}/validate", "Twitch", headers={"Authorization": f"OAuth {tokens['access_token']}"})
    if status != 200 or owner.get("client_id") != TWITCH_CLIENT_ID:
        raise Stop("could not check which account authorized")
    if owner.get("user_id") != TWITCH_BOT_ID:
        raise Stop("another Twitch account authorized, not DotablazeBot; disconnect the app in that account's Twitch settings")
    if set(owner.get("scopes") or []) != SCOPES:
        raise Stop("the permissions are not exactly the three we asked for")
    print("DotablazeBot authorized the app with exactly the three permissions.")
    return tokens["refresh_token"]


# ---------- Kubernetes ----------


def kubectl(*args, stdin=None):
    # A clean environment, so no setting from the caller can turn on request logging.
    env = {k: os.environ[k] for k in ("HOME", "PATH", "KUBECONFIG") if k in os.environ}
    try:
        return subprocess.run(
            ["kubectl", "--context", KUBE_CONTEXT, "--request-timeout=20s", *args],
            input=stdin, stdin=subprocess.DEVNULL if stdin is None else None,
            capture_output=True, text=True, env=env, timeout=60,
        )
    except (OSError, subprocess.TimeoutExpired):
        raise Stop("kubectl did not run or did not answer") from None


def check_cluster():
    found = kubectl("get", "namespace", "kube-system", "-o", "jsonpath={.metadata.uid}")
    if found.returncode != 0:
        raise Stop("could not reach the cluster")
    if found.stdout != KUBE_SYSTEM_UID:
        raise Stop("kubectl points at another cluster")


def read_secret(namespace, name):
    """The stored Secret, or None when there is none. Any other failure stops the run."""
    found = kubectl("get", "secret", name, "-n", namespace, "--ignore-not-found", "-o", "json")
    if found.returncode != 0:
        raise Stop(f"could not read {namespace}/{name}")
    if not found.stdout.strip():
        return None
    try:
        secret = json.loads(found.stdout)
        secret["metadata"]["resourceVersion"]
    except (ValueError, KeyError, TypeError):
        raise Stop(f"could not read {namespace}/{name}") from None
    if secret["metadata"].get("ownerReferences"):
        raise Stop(f"{namespace}/{name} is managed by something else")
    return secret


def encoded(values):
    return {k: base64.b64encode(v.encode()).decode() for k, v in values.items()}


def manifest(namespace, name, values, stored):
    metadata = {"name": name, "namespace": namespace}
    if stored:
        # The write fails if anyone changed the Secret since it was read.
        metadata["resourceVersion"] = stored["metadata"]["resourceVersion"]
    return json.dumps(
        {"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "metadata": metadata, "data": encoded(values)}
    )


def write(namespace, name, values, stored, dry_run):
    verb = "replace" if stored else "create"
    extra = ["--dry-run=server"] if dry_run else []
    # kubectl's own error text can quote the manifest, so it is not shown.
    done = kubectl(verb, "-f", "-", "-o", "name", *extra, stdin=manifest(namespace, name, values, stored))
    return done.returncode == 0


# ---------- commands ----------


def store(args):
    check_discord_app_id(args.discord_app_id)
    twitch_secret = read_card(args.twitch_secret_file, "Twitch client secret")
    discord_token = read_card(args.discord_token_file, "Discord bot token")
    delete_cards([args.twitch_secret_file, args.discord_token_file])
    check_not_swapped(twitch_secret, discord_token)

    app = {"TWITCH_CLIENT_ID": TWITCH_CLIENT_ID, "TWITCH_CLIENT_SECRET": twitch_secret}
    clipbot = {**app, "TWITCH_BROADCASTER_ID": TWITCH_BROADCASTER_ID, "TWITCH_BOT_ID": TWITCH_BOT_ID}
    wanted = {
        (NON, "clipbot-keys-non"): clipbot,
        (PRD, "clipbot-keys-prd"): clipbot,
        (NON, "blazebot-twitch-non"): app,
        (PRD, "blazebot-keys-prd"): {**app, "DISCORD_BOT_TOKEN": discord_token},
    }

    check_cluster()
    stored = {key: read_secret(*key) for key in wanted}
    # A new click gives clipbot a new login, so an existing clipbot Secret always changes.
    change = [k for k, s in stored.items() if s and (wanted[k] is clipbot or s.get("data") != encoded(wanted[k]))]
    if change and not args.replace:
        raise Stop(f"these exist and would change; add --replace to allow it: {', '.join(n for _, n in change)}")

    check_twitch_app(twitch_secret)
    check_discord_bot(discord_token, args.discord_app_id)
    refresh_token = refresh_token_for(authorize(), twitch_secret)
    for key in wanted:
        if wanted[key] is clipbot:
            wanted[key] = {**clipbot, "TWITCH_REFRESH_TOKEN": refresh_token}

    todo = {k: v for k, v in wanted.items() if not stored[k] or k in change}
    for key, values in todo.items():
        if not write(*key, values, stored[key], dry_run=True):
            raise Stop(f"the cluster would refuse {'/'.join(key)}")

    failed = []
    for key in wanted:
        if key not in todo:
            print(f"{'/'.join(key)}: already right")
            continue
        try:
            ok = write(*key, todo[key], stored[key], dry_run=False)
        except Stop:
            ok = False
        print(f"{'/'.join(key)}: {('replaced' if stored[key] else 'created') if ok else 'FAILED'}")
        if not ok:
            failed.append(key[1])
    if failed:
        print("Some were written and some were not. Run this again with the same saved values and --replace.", file=sys.stderr)
        return 1
    return 0


def invite(args):
    check_discord_app_id(args.discord_app_id)
    print(invite_url(args.discord_app_id))
    return 0


def main(argv):
    try:
        harden()
        parser = argparse.ArgumentParser(allow_abbrev=False, description="Stores the clipbot and blazebot keys as Kubernetes Secrets.")
        commands = parser.add_subparsers(dest="command", required=True)
        run = commands.add_parser("store", allow_abbrev=False, help="check both keys, authorize DotablazeBot, write the four Secrets")
        for option in FILE_OPTIONS:
            run.add_argument(option, required=True, metavar="FILE", help="card file; deleted on every exit")
        run.add_argument("--discord-app-id", required=True, metavar="ID")
        run.add_argument("--replace", action="store_true", help="allow changing Secrets that exist")
        run.set_defaults(do=store)
        link = commands.add_parser("invite", allow_abbrev=False, help="print the link that adds the production bot to its server")
        link.add_argument("--discord-app-id", required=True, metavar="ID")
        link.set_defaults(do=invite)
        args = parser.parse_args(argv)
        return args.do(args)
    except Stop as e:
        print(f"stopped, nothing written: {e}", file=sys.stderr)
        return 1
    except Exception as e:
        # A traceback or message could quote a value.
        print(f"stopped by an unexpected {type(e).__name__}; check the four Secrets before running again", file=sys.stderr)
        return 1
    finally:
        delete_cards(card_paths(argv))


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
