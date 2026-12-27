// Action "Clip Reel - Fetch". No trigger: the overlay in reel mode calls it with a
// WebSocket DoAction request (args: channel, count, requestId) and gets the clip list
// back as a broadcast, because DoAction itself only answers {"status":"ok"}.
using System;
using System.Collections.Generic;
using System.Linq;
using Newtonsoft.Json;
using Newtonsoft.Json.Linq;
using Twitch.Common.Models.Api;

public class CPHInline
{
    public bool Execute()
    {
        CPH.TryGetArg("channel", out string channel);
        CPH.TryGetArg("requestId", out string requestId);
        if (!CPH.TryGetArg("count", out int count) || count <= 0) count = 40;
        count = Math.Min(count, 100);
        channel = string.IsNullOrWhiteSpace(channel) ? "dotablaze" : channel.Trim().ToLowerInvariant();

        // Top clips by views plus the last 60 days, so new clips enter the reel before they
        // have the views to make the all-time list. isFeatured null means all clips.
        var all = new List<ClipData>();
        try { all.AddRange(CPH.GetClipsForUser(channel, count, null) ?? new List<ClipData>()); }
        catch (Exception e) { CPH.LogWarn($"[ClipReel] top clips failed: {e.Message}"); }
        try { all.AddRange(CPH.GetClipsForUser(channel, TimeSpan.FromDays(60), 20, null) ?? new List<ClipData>()); }
        catch (Exception e) { CPH.LogWarn($"[ClipReel] recent clips failed: {e.Message}"); }

        var clips = new JArray();
        foreach (var c in all.GroupBy(c => c.Id).Select(g => g.First()).Where(c => c.Duration >= 5))
        {
            clips.Add(new JObject
            {
                ["id"] = c.Id,
                ["title"] = c.Title,
                ["duration"] = c.Duration,
                ["creator"] = c.CreatorName,
                ["views"] = c.ViewCount,
            });
        }

        var payload = new JObject
        {
            ["kind"] = "dz.clip",
            ["type"] = "reel",
            ["channel"] = channel,
            ["requestId"] = requestId ?? "",
            ["clips"] = clips,
        };
        CPH.WebsocketBroadcastJson(payload.ToString(Formatting.None));
        return true;
    }
}
