#!/usr/bin/env python3
"""Fake Streamer.bot for exercising overlay/index.html off the rig. Standard library only.

- HTTP on 127.0.0.1:7474 serves overlay/ at /clipso/ (same path the runbook maps in
  Streamer.bot's HTTP server).
- WebSocket on 127.0.0.1:8080 speaks the subset the overlay uses: Hello on connect,
  Subscribe, DoAction, and General.Custom broadcasts to subscribed clients.
- DoAction "Clip Reel - Fetch" answers with a fixture clip list, as ClipReel.cs would.
- Control endpoints fire the same payloads ClipShoutout.cs / ClipStop.cs broadcast:
    GET /_test/so?login=somechannel[&clip=<real clip slug>&dur=<seconds>]
    GET /_test/raid?login=x&viewers=42
    GET /_test/noclip?login=x            GET /_test/stop
"""
import argparse, asyncio, base64, hashlib, json, mimetypes, os, struct, sys, uuid
from datetime import datetime, timezone
from urllib.parse import urlparse, parse_qs, unquote

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
MOUNTS = {'/clipso/': os.path.join(ROOT, 'overlay')}
GUID = '258EAFA5-E914-47DA-95CA-C5AB0DC85B11'

# Fixture ids are not real clips; headless runs only check layout, not playback.
REEL = [{'id': f'FixtureClip{i}', 'title': t, 'duration': d, 'creator': 'dotablaze', 'views': v}
        for i, (t, d, v) in enumerate([('Clutch 1v3 on Ascent', 28.0, 412), ('Chat picks my loadout', 41.5, 233),
                                       ('Worst parachute landing ever', 19.0, 198), ('GG raid train', 30.0, 87)])]

clients = {}  # writer -> subscribed?
AUTOFIRE = None  # payload factory sent to each new subscriber


def user(login):
    return {'login': login, 'display': login.capitalize() if login.islower() else login,
            'avatar': '', 'game': 'Grand Theft Auto V'}


def shoutout(login, reason='so', viewers=0, clip=True, clip_id='FixtureShoutoutClip', dur=12.0):
    return {'kind': 'dz.clip', 'type': 'shoutout', 'reason': reason, 'viewers': viewers, 'user': user(login),
            'clip': {'id': clip_id, 'title': f'{login} best moment', 'duration': dur,
                     'creator': 'someone', 'views': 50} if clip else None}


# ---------------- WebSocket ----------------
def frame(text):
    b = text.encode()
    n = len(b)
    hdr = bytes([0x81, n]) if n < 126 else bytes([0x81, 126]) + struct.pack('>H', n) if n < 65536 else bytes([0x81, 127]) + struct.pack('>Q', n)
    return hdr + b


async def read_frame(r):
    h = await r.readexactly(2)
    op, n = h[0] & 0x0F, h[1] & 0x7F
    if n == 126: n = struct.unpack('>H', await r.readexactly(2))[0]
    elif n == 127: n = struct.unpack('>Q', await r.readexactly(8))[0]
    mask = await r.readexactly(4) if h[1] & 0x80 else b'\0\0\0\0'
    data = bytes(c ^ mask[i % 4] for i, c in enumerate(await r.readexactly(n)))
    return op, data


async def broadcast_custom(payload):
    # Envelope mirrors what @streamerbot/client routes as General.Custom.
    msg = frame(json.dumps({'timeStamp': datetime.now(timezone.utc).isoformat(),
                            'event': {'source': 'General', 'type': 'Custom'}, 'data': payload}))
    for w, sub in list(clients.items()):
        if sub:
            try: w.write(msg); await w.drain()
            except Exception: clients.pop(w, None)
    print(f'broadcast {payload["type"]} to {sum(clients.values())} subscribed client(s)', flush=True)


async def ws_conn(r, w):
    req = await r.readuntil(b'\r\n\r\n')
    key = next((l.split(b':', 1)[1].strip() for l in req.split(b'\r\n') if l.lower().startswith(b'sec-websocket-key')), b'')
    acc = base64.b64encode(hashlib.sha1(key + GUID.encode()).digest()).decode()
    w.write(f'HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: {acc}\r\n\r\n'.encode())
    w.write(frame(json.dumps({'timestamp': datetime.now(timezone.utc).isoformat(), 'session': str(uuid.uuid4()), 'request': 'Hello',
                              'info': {'instanceId': 'fake', 'name': 'Streamer.bot', 'version': '1.0.7', 'source': 'websocketServer'}})))
    clients[w] = False
    print('ws client connected', flush=True)
    try:
        while True:
            op, data = await read_frame(r)
            if op == 8: break
            if op == 9: w.write(bytes([0x8A, 0])); continue
            if op != 1: continue
            m = json.loads(data)
            print('ws <-', json.dumps(m), flush=True)
            if m.get('request') == 'Subscribe':
                clients[w] = True
                w.write(frame(json.dumps({'id': m.get('id'), 'status': 'ok', 'events': m.get('events')})))
                if AUTOFIRE:
                    asyncio.get_running_loop().call_later(0.5, lambda: asyncio.ensure_future(broadcast_custom(AUTOFIRE())))
            elif m.get('request') == 'DoAction':
                w.write(frame(json.dumps({'id': m.get('id'), 'status': 'ok'})))
                a = m.get('args') or {}
                if (m.get('action') or {}).get('name') == 'Clip Reel - Fetch':
                    await asyncio.sleep(0.2)
                    await broadcast_custom({'kind': 'dz.clip', 'type': 'reel', 'channel': a.get('channel', 'dotablaze'),
                                            'requestId': a.get('requestId', ''), 'clips': REEL})
            await w.drain()
    except (asyncio.IncompleteReadError, ConnectionError):
        pass
    finally:
        clients.pop(w, None)
        w.close()
        print('ws client gone', flush=True)


# ---------------- HTTP ----------------
async def http_conn(r, w):
    try:
        req = await r.readuntil(b'\r\n\r\n')
    except Exception:
        w.close(); return
    path = req.split(b' ')[1].decode()
    u = urlparse(path); qs = {k: v[0] for k, v in parse_qs(u.query).items()}
    status, body, ctype = 404, b'not found', 'text/plain'
    if u.path.startswith('/_test/'):
        cmd, login = u.path[7:], qs.get('login', 'somechannel')
        cid, dur = qs.get('clip', 'FixtureShoutoutClip'), float(qs.get('dur', 12))
        p = {'so': lambda: shoutout(login, clip_id=cid, dur=dur), 'raid': lambda: shoutout(login, 'raid', int(qs.get('viewers', 0))),
             'noclip': lambda: shoutout(login, clip=False), 'stop': lambda: {'kind': 'dz.clip', 'type': 'stop'}}.get(cmd)
        if p:
            await broadcast_custom(p()); status, body = 200, b'ok'
    else:
        for prefix, d in MOUNTS.items():
            if u.path.startswith(prefix):
                f = os.path.normpath(os.path.join(d, unquote(u.path[len(prefix):]) or 'index.html'))
                if f.startswith(d) and os.path.isfile(f):
                    status, body = 200, open(f, 'rb').read()
                    ctype = mimetypes.guess_type(f)[0] or 'application/octet-stream'
    w.write(f'HTTP/1.1 {status} X\r\nContent-Type: {ctype}\r\nContent-Length: {len(body)}\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n'.encode() + body)
    await w.drain(); w.close()


async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--ws-port', type=int, default=8080)
    ap.add_argument('--http-port', type=int, default=7474)
    ap.add_argument('--autofire', choices=['so', 'raid', 'noclip'], help='send this event to every client right after it subscribes')
    a = ap.parse_args()
    global AUTOFIRE
    AUTOFIRE = {'so': lambda: shoutout('dotablazefriend'), 'raid': lambda: shoutout('raidcaptain', 'raid', 42),
                'noclip': lambda: shoutout('brandnewstreamer', clip=False), None: None}[a.autofire]
    s1 = await asyncio.start_server(ws_conn, '127.0.0.1', a.ws_port)
    s2 = await asyncio.start_server(http_conn, '127.0.0.1', a.http_port)
    print(f'fake Streamer.bot: ws://127.0.0.1:{a.ws_port}/  http://127.0.0.1:{a.http_port}/clipso/', flush=True)
    async with s1, s2:
        await asyncio.gather(s1.serve_forever(), s2.serve_forever())


if __name__ == '__main__':
    try: asyncio.run(main())
    except KeyboardInterrupt: sys.exit(0)
