#!/usr/bin/env bash
# Starts OBS 33 with Aitum Multistream and Vertical, plus three RTMP servers.
# Only the obs-websocket port leaves the container, and only on 127.0.0.1.
# `RIG_NAME=<name> up.sh down` removes the containers of that run.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
panel=$(cd "$here/../../panel" && pwd)
# Names and folder are per run, so a run never touches what another left.
name=${RIG_NAME:-multistream-$$}
containers=("$name-obs" "$name-twitch" "$name-youtube" "$name-kick")
mediamtx=bluenviron/mediamtx:1.23.0@sha256:f4834aaaae8fc4ddd120c19e2355d970a3d261202a9050c4fa69e56c55ef8b4a

docker rm -f "${containers[@]}" >/dev/null 2>&1 || true
[ "${1:-}" = down ] && exit 0

# A private folder; a caller starting several OBS instances passes its own.
work=${RIG_DIR:-$(mktemp -d)}
mkdir -p "$work/debs"

# A file takes its final name only once its checksum matches.
get() {
  local out="$work/debs/$3"
  [ -f "$out" ] && echo "$2  $out" | sha256sum -c --status && return
  curl -fsSL -o "$out.part" "https://github.com/$1/$3"
  echo "$2  $out.part" | sha256sum -c --status || {
    echo "checksum mismatch: $3" >&2
    exit 1
  }
  mv "$out.part" "$out"
}
get obsproject/obs-studio/releases/download/33.0.3 \
  5056f517efafcf720047fb3848e5c04398ddbd9caea548f5e2024ed32c97689a \
  OBS-Studio-33.0.3-Ubuntu-26.04-x86_64.deb
get Aitum/obs-aitum-multistream/releases/download/1.1.0 \
  dec4369a8785c170d2326189831ee1e7a6ef5c214555057623925e3536b5587b \
  aitum-multistream-linux-gnu.deb
get Aitum/obs-vertical-canvas/releases/download/1.6.9 \
  88a24519a57713950463295082fe080386ad00c83fb1ebad3335105d21d4310a \
  vertical-canvas-ubuntu-26.04.deb
docker build -q -t multistream-obs:rig -f "$here/Dockerfile" "$work/debs" >/dev/null

cfg=$work/obs-studio
rm -rf "$cfg"
mkdir -p "$cfg"/basic/profiles/Untitled "$cfg"/plugin_config/{obs-websocket,aitum-multistream,vertical-canvas}
printf '[General]\nFirstRun=true\nLastVersion=%s\nEnableAutoUpdates=false\n' $((33 << 24 | 3)) >"$cfg/global.ini"
cat >"$cfg/user.ini" <<INI
[General]
FirstRun=true
[Basic]
Profile=Untitled
ProfileDir=Untitled
[BasicWindow]
ExtraBrowserDocks=[{"title":"Multistream","url":"file:///panel/index.html","uuid":"0123456789abcdef0123456789abcdef"}]
INI
cat >"$cfg/basic/profiles/Untitled/basic.ini" <<INI
[General]
Name=Untitled
[Video]
BaseCX=640
BaseCY=360
OutputCX=640
OutputCY=360
FPSType=0
FPSCommon=10
[Output]
Mode=Simple
Reconnect=true
RetryDelay=1
MaxRetries=${MAX_RETRIES:-20}
[SimpleOutput]
VBitrate=400
ABitrate=96
StreamEncoder=x264
UseAdvanced=true
x264Settings=keyint=20 scenecut=0
INI
echo '{"type":"rtmp_custom","settings":{"server":"rtmp://127.0.0.1:19351/live","key":"demo-twitch"}}' \
  >"$cfg/basic/profiles/Untitled/service.json"
echo '{"first_load":false,"server_enabled":true,"server_port":4455,"alerts_enabled":false,"auth_required":true,"server_password":"demo-password"}' \
  >"$cfg/plugin_config/obs-websocket/config.json"
cat >"$cfg/plugin_config/aitum-multistream/config.json" <<JSON
{"profiles":[{"name":"Untitled","outputs":[
 {"name":"YouTube","stream_server":"rtmp://127.0.0.1:19352/live","stream_key":"demo-youtube","enabled":true},
 {"name":"Kick","stream_server":"rtmp://127.0.0.1:19353/live","stream_key":"demo-kick","enabled":true}]}]}
JSON

# One output on the vertical canvas's own stream button; idle unless a test starts it.
echo '{"canvas":[{"width":1080,"height":1920,"stream_outputs":[{"name":"Vertical","stream_server":"rtmp://127.0.0.1:19352/vertical","stream_key":"demo-vertical","enabled":true}]}]}' \
  >"$cfg/plugin_config/vertical-canvas/config.json"

docker run -d --name "$name-obs" --memory 3g --cpus 3 --user "$(id -u):$(id -g)" \
  -p 127.0.0.1:4455:4455 -v "$cfg:/home/obs/.config/obs-studio" -v "$panel:/panel:ro" \
  multistream-obs:rig sleep 3600 >/dev/null
port=19351
for server in twitch youtube kick; do
  printf 'rtmp: yes\nrtmpAddress: 127.0.0.1:%s\nrtsp: no\nhls: no\nwebrtc: no\nsrt: no\nmoq: no\npaths:\n  all_others:\n' \
    "$port" >"$work/$server.yml"
  docker create --name "$name-$server" --network "container:$name-obs" "$mediamtx" >/dev/null
  docker cp "$work/$server.yml" "$name-$server:/mediamtx.yml" >/dev/null
  docker start "$name-$server" >/dev/null
  port=$((port + 1))
done
docker exec -d "$name-obs" sh -c 'xvfb-run -n 99 -s "-screen 0 1600x1000x24" obs >/tmp/obs.log 2>&1'
for _ in $(seq 60); do
  docker exec "$name-obs" grep -q 'Server started successfully' /tmp/obs.log 2>/dev/null && break
  sleep 1
done
sleep 3
echo 'OBS is up on ws://127.0.0.1:4455 (password demo-password)'
echo "stop with: RIG_NAME=$name $here/up.sh down; its files are in $work"
