"""Runs the script against a fake kubectl and a fake Twitch and Discord. Needs only python3."""

import base64
import contextlib
import http.server
import importlib.util
import io
import json
import os
import pathlib
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import urllib.error
import urllib.parse
import urllib.request

SCRIPT = pathlib.Path(__file__).resolve().parent / "store_bot_secrets.py"
APP_ID = "1600000000000000001"
VALUES = {"twitch": "TWITCH-SECRET-value", "discord": "DISCORD.token.value", "refresh": "REFRESH-value", "access": "ACCESS-value", "code": "CODE-value"}

FAKE_KUBECTL = r"""#!/usr/bin/env python3
import json, os, pathlib, sys
state = pathlib.Path(__file__).parent
args = sys.argv[1:]
text = "" if sys.stdin.isatty() else sys.stdin.read()
with open(state / "calls", "a") as f:
    f.write(json.dumps({"args": args, "stdin": bool(text), "env": sorted(os.environ)}) + "\n")
fail = (state / "fail").read_text().split() if (state / "fail").exists() else []
if "kube-system" in args:
    print((state / "uid").read_text(), end=""); sys.exit(0)
if "get" in args:
    name = args[args.index("secret") + 1]
    if "read:" + name in fail:
        print("Forbidden", file=sys.stderr); sys.exit(1)
    stored = state / (name + ".json")
    print(stored.read_text() if stored.exists() else "", end=""); sys.exit(0)
body = json.loads(text); name = body["metadata"]["name"]; stored = state / (name + ".json")
dry = "--dry-run=server" in args
if ("dry:" if dry else "write:") + name in fail:
    print("rejected " + text, file=sys.stderr); sys.exit(1)
if ("create" in args) == stored.exists():
    sys.exit(1)
if stored.exists():
    old = json.loads(stored.read_text())["metadata"]["resourceVersion"]
    if body["metadata"].get("resourceVersion") != old: sys.exit(1)
if not dry:
    body["metadata"]["resourceVersion"] = str(int(body["metadata"].get("resourceVersion", "0")) + 1)
    body["metadata"]["ns"] = args[args.index("-n") + 1] if "-n" in args else body["metadata"]["namespace"]
    stored.write_text(json.dumps(body))
print("secret/" + name)
"""


def load():
    spec = importlib.util.spec_from_file_location("store_bot_secrets", SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class Services(http.server.BaseHTTPRequestHandler):
    """Twitch and Discord. The server's `answers` replaces parts of the normal replies."""

    def reply(self, status, body):
        self.send_response(status)
        if status == 302:
            self.send_header("Location", "/elsewhere")
        self.end_headers()
        self.wfile.write(body if isinstance(body, bytes) else json.dumps(body).encode())

    def do_POST(self):
        form = dict(urllib.parse.parse_qsl(self.rfile.read(int(self.headers["Content-Length"])).decode()))
        kind = form["grant_type"]
        self.server.seen.append((kind, form))
        good = form["client_secret"] == VALUES["twitch"]
        if kind == "authorization_code":
            good = good and form["code"] == VALUES["code"]
        body = {"access_token": VALUES["access"], "refresh_token": VALUES["refresh"]}
        self.reply(*self.server.answers.get(kind, (200, body) if good else (403, {"message": form["client_secret"]})))

    def do_GET(self):
        self.server.seen.append((self.path, self.headers["Authorization"]))
        if self.path == "/validate":
            body = {"client_id": self.server.sbs.TWITCH_CLIENT_ID, "user_id": "1536971170",
                    "scopes": ["user:write:chat", "clips:edit", "user:read:chat"]}
        else:
            body = {"id": APP_ID, "flags": 1 << 13 | 1 << 15 | 1 << 19}
        change = self.server.answers.get(self.path, {})
        if isinstance(change, tuple):
            return self.reply(*change)
        self.reply(200, {**body, **change})

    def log_message(self, *_):
        pass


class Case(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.dir = pathlib.Path(folder.name)
        (self.dir / "kubectl").write_text(FAKE_KUBECTL)
        (self.dir / "kubectl").chmod(0o755)
        self.sbs = load()
        self.sbs.CARD_DIR = str(self.dir)
        self.sbs.AUTHORIZE_SECONDS = 15  # a missing click fails the test instead of hanging it
        self.sbs.harden = lambda: None  # would change this test process for good
        (self.dir / "uid").write_text(self.sbs.KUBE_SYSTEM_UID)
        old = dict(os.environ)
        self.addCleanup(lambda: (os.environ.clear(), os.environ.update(old)))
        os.environ["PATH"] = f"{self.dir}:{os.environ['PATH']}"

        self.web = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Services)
        self.web.answers, self.web.seen, self.web.sbs = {}, [], self.sbs
        threading.Thread(target=self.web.serve_forever, args=(0.02,), daemon=True).start()
        self.addCleanup(self.web.server_close)
        self.addCleanup(self.web.shutdown)
        self.sbs.TWITCH = self.sbs.DISCORD = f"http://127.0.0.1:{self.web.server_port}"
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            self.sbs.CALLBACK_PORT = s.getsockname()[1]
        self.click = {"code": VALUES["code"]}
        self.links = []

    def card(self, name, value):
        path = self.dir / name
        path.write_text(value)
        return str(path)

    def browser(self, out, done):
        """Opens the printed link: a wrong request first, then what `click` says."""
        while not done.wait(0.02):
            link = next((l for l in out.getvalue().splitlines() if "/authorize?" in l), None)
            if link:
                break
        else:
            return
        query = dict(urllib.parse.parse_qsl(urllib.parse.urlparse(link).query))
        self.links.append(query)
        for answer in ({"state": "wrong", "code": "forged"}, {"state": query["state"], **self.click}):
            with contextlib.suppress(urllib.error.HTTPError):
                urllib.request.urlopen(f"http://127.0.0.1:{self.sbs.CALLBACK_PORT}/callback?" + urllib.parse.urlencode(answer), timeout=5).read()

    def store(self, *extra, twitch=VALUES["twitch"] + "\n", discord=VALUES["discord"], app_id=APP_ID):
        cards = [self.card("card1", twitch), self.card("card2", discord)]
        out, err, done = io.StringIO(), io.StringIO(), threading.Event()
        clicker = threading.Thread(target=self.browser, args=(out, done))
        clicker.start()
        try:
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                code = self.sbs.main(["store", "--twitch-secret-file", cards[0], f"--discord-token-file={cards[1]}", "--discord-app-id", app_id, *extra])
        finally:
            done.set()
            clicker.join()
        self.text = out.getvalue() + err.getvalue()
        calls = (self.dir / "calls").read_text() if (self.dir / "calls").exists() else ""
        for name, value in VALUES.items():
            for form in (value, base64.b64encode(value.encode()).decode()):
                self.assertNotIn(form, self.text, f"{name} was printed")
                self.assertNotIn(form, calls, f"{name} was an argument")
        for path in cards:
            self.assertFalse(os.path.exists(path), "a card file is still there")
        self.calls = [json.loads(l) for l in calls.splitlines()]
        return code

    def stored(self, name):
        path = self.dir / f"{name}.json"
        if not path.exists():
            return None
        body = json.loads(path.read_text())
        return body["metadata"]["namespace"], {k: base64.b64decode(v).decode() for k, v in body["data"].items()}

    def put(self, name, namespace, values):
        data = {k: base64.b64encode(v.encode()).decode() for k, v in values.items()}
        meta = {"name": name, "namespace": namespace, "resourceVersion": "7"}
        (self.dir / f"{name}.json").write_text(json.dumps({"metadata": meta, "data": data}))

    def make_kubectl_fail(self, *what):
        (self.dir / "fail").write_text(" ".join(what))

    def assertNothingWritten(self):
        writes = [c for c in self.calls if {"create", "replace"} & set(c["args"]) and "--dry-run=server" not in c["args"]]
        self.assertEqual(writes, [])
        self.assertIn("nothing written", self.text)

    NAMES = ("clipbot-keys-non", "clipbot-keys-prd", "blazebot-twitch-non", "blazebot-keys-prd")


class Store(Case):
    def test_writes_the_four_secrets(self):
        self.assertEqual(self.store(), 0, self.text)
        app = {"TWITCH_CLIENT_ID": self.sbs.TWITCH_CLIENT_ID, "TWITCH_CLIENT_SECRET": VALUES["twitch"]}
        clipbot = {**app, "TWITCH_REFRESH_TOKEN": VALUES["refresh"], "TWITCH_BROADCASTER_ID": "38316195", "TWITCH_BOT_ID": "1536971170"}
        self.assertEqual(self.stored("clipbot-keys-non"), ("dotablaze-tech-non", clipbot))
        self.assertEqual(self.stored("clipbot-keys-prd"), ("dotablaze-tech-prd", clipbot))
        self.assertEqual(self.stored("blazebot-twitch-non"), ("dotablaze-tech-non", app))
        self.assertEqual(self.stored("blazebot-keys-prd"), ("dotablaze-tech-prd", {**app, "DISCORD_BOT_TOKEN": VALUES["discord"]}))

    def test_link_always_shows_the_approval_page_with_the_three_permissions(self):
        self.store()
        link = self.links[0]
        self.assertEqual(link["force_verify"], "true")
        self.assertEqual(set(link["scope"].split()), {"clips:edit", "user:read:chat", "user:write:chat"})
        self.assertGreaterEqual(len(link["state"]), 32)

    def test_kubectl_is_pinned_and_gets_a_clean_environment(self):
        os.environ["KUBECTL_LOG"] = "9"
        self.store()
        for call in self.calls:
            self.assertEqual(call["args"][:2], ["--context", "admin@core"])
            self.assertNotIn("KUBECTL_LOG", call["env"])
            self.assertNotIn("apply", call["args"])

    def test_every_dry_run_comes_before_the_first_write(self):
        self.store()
        kinds = ["dry" if "--dry-run=server" in c["args"] else "write" for c in self.calls if "create" in c["args"]]
        self.assertEqual(kinds, ["dry"] * 4 + ["write"] * 4)

    def test_existing_secret_needs_replace(self):
        self.put("clipbot-keys-prd", "dotablaze-tech-prd", {"TWITCH_CLIENT_ID": "old"})
        self.assertEqual(self.store(), 1)
        self.assertNothingWritten()
        self.assertIn("clipbot-keys-prd", self.text)
        self.assertEqual(self.links, [], "asked for a click it could not use")
        self.assertEqual(self.store("--replace"), 0, self.text)
        self.assertEqual(self.stored("clipbot-keys-prd")[1]["TWITCH_REFRESH_TOKEN"], VALUES["refresh"])
        self.assertIn("clipbot-keys-prd: replaced", self.text)

    def test_right_secret_is_left_alone(self):
        self.put("blazebot-twitch-non", "dotablaze-tech-non", {"TWITCH_CLIENT_ID": self.sbs.TWITCH_CLIENT_ID, "TWITCH_CLIENT_SECRET": VALUES["twitch"]})
        self.assertEqual(self.store(), 0, self.text)
        self.assertIn("blazebot-twitch-non: already right", self.text)
        self.assertFalse(any("replace" in c["args"] for c in self.calls))

    def test_partial_failure_is_reported_and_a_rerun_finishes(self):
        self.make_kubectl_fail("write:clipbot-keys-prd")
        self.assertEqual(self.store(), 1)
        self.assertIn("clipbot-keys-prd: FAILED", self.text)
        self.assertIsNotNone(self.stored("blazebot-keys-prd"), "stopped at the first failure")
        self.make_kubectl_fail()
        self.assertEqual(self.store("--replace"), 0, self.text)
        self.assertTrue(all(self.stored(n) for n in self.NAMES))

    def test_secret_managed_by_something_else_is_refused(self):
        self.put("blazebot-keys-prd", "dotablaze-tech-prd", {})
        path = self.dir / "blazebot-keys-prd.json"
        body = json.loads(path.read_text())
        body["metadata"]["ownerReferences"] = [{"kind": "ExternalSecret"}]
        path.write_text(json.dumps(body))
        self.assertEqual(self.store("--replace"), 1)
        self.assertNothingWritten()


class Refusals(Case):
    def refused(self, says, **kwargs):
        self.assertEqual(self.store(**kwargs), 1)
        self.assertNothingWritten()
        self.assertIn(says, self.text)

    def test_wrong_cluster(self):
        (self.dir / "uid").write_text("another")
        self.refused("another cluster")

    def test_unreadable_secret_is_not_taken_for_missing(self):
        self.make_kubectl_fail("read:blazebot-keys-prd")
        self.refused("could not read dotablaze-tech-prd/blazebot-keys-prd")

    def test_dry_run_refusal_stops_all(self):
        self.make_kubectl_fail("dry:blazebot-keys-prd")
        self.refused("would refuse dotablaze-tech-prd/blazebot-keys-prd")

    def test_wrong_twitch_secret(self):
        self.refused("Twitch refused", twitch="WRONG")

    def test_wrong_discord_token(self):
        self.web.answers["/applications/@me"] = (401, {})
        self.refused("Discord refused")

    def test_token_of_another_discord_app(self):
        self.web.answers["/applications/@me"] = {"id": "1600000000000000002"}
        self.refused("another Discord application")

    def test_missing_intent(self):
        self.web.answers["/applications/@me"] = {"flags": 1 << 13 | 1 << 15}
        self.refused("Message Content")

    def test_test_bot_app(self):
        self.refused("test bot", app_id="1577908643762806794")

    def test_app_id_that_is_not_a_number(self):
        self.refused("17 to 20 digits", app_id="16000000x")

    def test_another_twitch_account(self):
        self.web.answers["/validate"] = {"user_id": "38316195"}
        self.refused("not DotablazeBot")

    def test_more_or_fewer_permissions(self):
        for scopes in (["clips:edit"], ["clips:edit", "user:read:chat", "user:write:chat", "user:edit"], None):
            with self.subTest(scopes=scopes):
                self.web.answers["/validate"] = {"scopes": scopes}
                self.refused("not exactly the three")

    def test_token_of_another_twitch_app(self):
        self.web.answers["/validate"] = {"client_id": "other"}
        self.refused("could not check")

    def test_authorize_not_clicked(self):
        self.click = {"error": "access_denied"}
        self.refused("Authorize was not clicked")

    def test_authorize_times_out(self):
        self.sbs.AUTHORIZE_SECONDS = 1
        self.browser = lambda *_: None
        self.refused("in time")

    def test_stuck_connections_do_not_hold_up_the_click(self):
        click = self.browser

        def slow(out, done):
            while "/authorize?" not in out.getvalue() and not done.wait(0.02):
                pass
            for _ in range(3):
                s = socket.create_connection(("127.0.0.1", self.sbs.CALLBACK_PORT))
                self.addCleanup(s.close)
                s.sendall(b"GET /callback")
            started = time.monotonic()
            click(out, done)
            self.took = time.monotonic() - started

        self.browser = slow
        self.assertEqual(self.store(), 0, self.text)
        self.assertLess(self.took, 2)

    def test_proxy_settings_are_ignored(self):
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            os.environ["http_proxy"] = f"http://127.0.0.1:{s.getsockname()[1]}"
        os.environ.pop("no_proxy", None)
        try:
            self.assertEqual(self.sbs.call(f"{self.sbs.TWITCH}/validate", "Twitch")[0], 200)
        finally:
            del os.environ["http_proxy"]

    def test_busy_port(self):
        with socket.socket() as s:
            s.bind(("127.0.0.1", self.sbs.CALLBACK_PORT))
            s.listen()
            self.refused("cannot listen on port")

    def test_redirect_is_not_followed(self):
        self.web.answers["client_credentials"] = (302, {})
        self.refused("HTTP 302")
        self.assertNotIn("/elsewhere", [s[0] for s in self.web.seen])

    def test_unreadable_reply(self):
        self.web.answers["client_credentials"] = (200, b"<html>")
        self.refused("unreadable")

    def test_empty_or_broken_card(self):
        for value in ("", "\n", "two words", "caf\u00e9"):
            with self.subTest(value=value):
                self.refused("Twitch client secret is empty", twitch=value)

    def test_swapped_cards_reach_no_service(self):
        for cards in ({"twitch": VALUES["discord"], "discord": VALUES["twitch"]}, {"twitch": VALUES["discord"]}, {"discord": VALUES["twitch"]}):
            with self.subTest(cards=cards):
                self.refused("swapped", **cards)
        self.assertEqual(self.web.seen, [])

    def test_unexpected_error_shows_only_its_kind(self):
        def broken(*_):
            raise RuntimeError(VALUES["twitch"])

        self.sbs.check_twitch_app = broken
        self.assertEqual(self.store(), 1)
        self.assertIn("RuntimeError", self.text)


class Cards(Case):
    def run_main(self, *argv):
        err = io.StringIO()
        with contextlib.redirect_stderr(err), contextlib.redirect_stdout(io.StringIO()):
            try:
                code = self.sbs.main(list(argv))
            except SystemExit as e:
                code = e.code
        return code, err.getvalue()

    def test_deleted_when_the_arguments_are_wrong(self):
        a, b = self.card("a", "x"), self.card("b", "y")
        code, _ = self.run_main("store", "--twitch-secret-file", a, f"--discord-token-file={b}", "--nonsense")
        self.assertEqual(code, 2)
        self.assertFalse(os.path.exists(a) or os.path.exists(b))

    def test_something_that_is_not_a_card_is_kept(self):
        big = self.card("big", "x" * 5000)
        link = self.dir / "link"
        link.symlink_to(self.card("target", "x"))
        code, err = self.run_main("store", "--twitch-secret-file", big, "--discord-token-file", str(link), "--discord-app-id", APP_ID)
        self.assertEqual(code, 1)
        self.assertTrue(os.path.exists(big) and link.is_symlink() and (self.dir / "target").exists())
        self.assertIn("NOT deleted", err)

    def test_a_link_is_not_followed(self):
        link = self.dir / "link"
        link.symlink_to(self.card("target", "x"))
        _, err = self.run_main("store", "--twitch-secret-file", str(link), "--discord-token-file", self.card("b", "y"), "--discord-app-id", APP_ID)
        self.assertIn("cannot open the card file for the Twitch client secret", err)

    def test_file_outside_the_card_folder_is_neither_used_nor_deleted(self):
        self.sbs.CARD_DIR = str(self.dir / "cards")
        os.mkdir(self.sbs.CARD_DIR)
        a, b = self.card("a", VALUES["twitch"]), self.card("cards/b", VALUES["discord"])
        for path in (a, f"{self.sbs.CARD_DIR}/../a"):
            code, err = self.run_main("store", "--twitch-secret-file", path, "--discord-token-file", b, "--discord-app-id", APP_ID)
            self.assertEqual(code, 1)
            self.assertIn("is not a card file", err)
            self.assertIn("NOT deleted", err)
            self.assertTrue(os.path.exists(a))
        self.assertEqual(self.web.seen, [])

    def test_deleted_before_the_wait_for_a_click(self):
        left = []
        real = self.sbs.authorize
        self.sbs.authorize = lambda: (left.extend(p for p in ("card1", "card2") if (self.dir / p).exists()), real())[1]
        self.assertEqual(self.store(), 0, self.text)
        self.assertEqual(left, [])

    @staticmethod
    def peek(path):
        try:
            path.read_bytes()
            return "open"
        except PermissionError:
            return "closed"

    def test_real_process_is_protected_and_cleans_up_when_stopped(self):
        cards = self.dir / ".t3/userdata/secrets/files"
        cards.mkdir(parents=True)
        a, b = self.card(cards / "a", VALUES["twitch"]), cards / "pipe"
        os.mkfifo(b)  # opening it blocks, so the run is caught with the first card read
        run = subprocess.Popen(
            [sys.executable, "-I", str(SCRIPT), "store", "--twitch-secret-file", a, "--discord-token-file", str(b), "--discord-app-id", APP_ID],
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, env={**os.environ, "HOME": str(self.dir)},
        )
        proc = pathlib.Path(f"/proc/{run.pid}")
        deadline = time.monotonic() + 10
        while self.peek(proc / "environ") == "open":
            self.assertLess(time.monotonic(), deadline, "the process never protected itself")
            time.sleep(0.02)
        core = next(l for l in (proc / "limits").read_text().splitlines() if "core" in l)
        time.sleep(0.2)
        run.send_signal(signal.SIGTERM)
        out, _ = run.communicate(timeout=10)
        self.assertNotEqual(run.returncode, 0)
        self.assertFalse(os.path.exists(a))
        self.assertNotIn(VALUES["twitch"], out)
        self.assertEqual(core.split()[4:6], ["0", "0"])


class Invite(Case):
    def test_link(self):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            self.assertEqual(self.sbs.main(["invite", "--discord-app-id", APP_ID]), 0)
        query = dict(urllib.parse.parse_qsl(urllib.parse.urlparse(out.getvalue().strip()).query))
        self.assertEqual(query, {"client_id": APP_ID, "permissions": "268553344", "scope": "bot applications.commands",
                                 "guild_id": "713609851506262143", "disable_guild_select": "true"})


if __name__ == "__main__":
    unittest.main()
