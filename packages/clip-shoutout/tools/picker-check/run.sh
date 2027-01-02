#!/usr/bin/env bash
set -euo pipefail
pkg=$(cd "$(dirname "$0")/../.." && pwd)
# Copied inside the container so no bin/ or obj/ lands in the repo. Streamer.bot supplies
# CPH and args to the class itself, so the copy is made partial to let the stand-ins do it. Both
# actions name their class CPHInline, so the reel moves into a namespace of its own.
docker run --rm -v "$pkg:/src:ro" mcr.microsoft.com/dotnet/sdk:8.0 bash -c '
  cp -r /src /tmp/pkg && cd /tmp/pkg/tools/picker-check &&
  sed -i "s/^public class CPHInline/public partial class CPHInline/" ../../streamerbot/ClipShoutout.cs &&
  sed -i "s/^public class CPHInline/namespace Reel { public partial class CPHInline/; \$a }" ../../streamerbot/ClipReel.cs &&
  dotnet run'
