// Action "Clip Reel - Fetch". No trigger: the overlay in reel mode calls it with a
// WebSocket DoAction request (args: channel, count, played, requestId) and gets a playlist
// back as a broadcast, because DoAction itself only answers {"status":"ok"}.
using System;
using System.Collections.Generic;
using System.Linq;
using Newtonsoft.Json;
using Newtonsoft.Json.Linq;
using Twitch.Common.Models.Api;

public class CPHInline
{
    const double MinClipSeconds = 5;
    // One page of Twitch's clip list, which is sorted by views.
    const int ClipPool = 100;
    const int LastStreamDays = 14;
    const int LastStreamHours = 12;
    const double SameMomentSeconds = 90;
    static readonly Random Rng = new Random();

    public bool Execute()
    {
        CPH.TryGetArg("channel", out string channel);
        CPH.TryGetArg("requestId", out string requestId);
        CPH.TryGetArg("played", out string played);
        if (!CPH.TryGetArg("count", out int count) || count <= 0) count = 40;
        channel = string.IsNullOrWhiteSpace(channel) ? "dotablaze" : channel.Trim().ToLowerInvariant();

        // Each list is cut at 100 by views, so the shorter spans keep new clips in.
        var found = Fetch(channel, LastStreamDays).Concat(Fetch(channel, 365)).Concat(Fetch(channel, 0))
            .Where(c => c.Duration >= MinClipSeconds);
        var ids = (played ?? "").Split(new[] { ',' }, StringSplitOptions.RemoveEmptyEntries);
        var clips = new JArray(Playlist(OnePerMoment(found), ids, CurrentGame(channel)).Take(count).Select(c => new JObject
        {
            ["id"] = c.Id,
            ["title"] = c.Title,
            ["duration"] = c.Duration,
            ["creator"] = c.CreatorName,
            ["views"] = c.ViewCount,
        }));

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

    // Clips of the latest stream lead. The rest are drawn like raffle tickets rather than in
    // strict groups: with few recent clips, groups would show the same two at every break.
    List<ClipData> Playlist(List<ClipData> clips, string[] played, string gameId)
    {
        // `played` is oldest first. A clip returns once half of the others have had a turn.
        int resting = clips.Count / 2;
        var order = played.Reverse().Distinct().Where(id => clips.Any(c => c.Id == id)).Take(resting).ToList();
        var rested = clips.Where(c => !order.Contains(c.Id)).ToList();
        var latest = LastStream(clips.Where(c => Age(c) <= LastStreamDays).ToList()).Intersect(rested).ToList();

        var list = latest.OrderByDescending(c => c.CreatedAt).ToList();
        list.AddRange(rested.Except(latest).OrderByDescending(c => Math.Pow(Rng.NextDouble(), 1 / Tickets(c, gameId))));
        int fresh = list.Count;
        list.AddRange(clips.Where(c => order.Contains(c.Id)).OrderByDescending(c => order.IndexOf(c.Id)));
        CPH.LogInfo($"[ClipReel] {latest.Count} from the latest stream, {fresh - latest.Count} drawn, {order.Count} played lately");
        return list;
    }

    static double Tickets(ClipData c, string gameId)
    {
        double tickets = Math.Sqrt(1 + Math.Max(0, c.ViewCount));
        double age = Age(c);
        tickets *= age <= 90 ? 4 : age <= 365 ? 3 : age <= 3 * 365 ? 2 : 1;
        if (!string.IsNullOrEmpty(gameId) && c.GameId == gameId) tickets *= 3;
        return tickets;
    }

    static double Age(ClipData c) => (DateTime.UtcNow - c.CreatedAt.ToUniversalTime()).TotalDays;

    // Several viewers often clip the same play; the most watched copy stands for all of them.
    static List<ClipData> OnePerMoment(IEnumerable<ClipData> clips)
    {
        var kept = new List<ClipData>();
        foreach (var c in clips.OrderByDescending(c => c.ViewCount))
            if (!kept.Any(k => k.Id == c.Id || Math.Abs((k.CreatedAt - c.CreatedAt).TotalSeconds) <= SameMomentSeconds))
                kept.Add(c);
        return kept;
    }

    // Twitch leaves VideoId empty when the channel keeps no VODs, so clips made close to the
    // newest one count as the same stream too.
    static List<ClipData> LastStream(List<ClipData> clips)
    {
        if (clips.Count == 0) return clips;
        ClipData newest = clips.OrderByDescending(c => c.CreatedAt).First();
        return clips.Where(c => string.IsNullOrEmpty(newest.VideoId) || string.IsNullOrEmpty(c.VideoId)
            ? newest.CreatedAt - c.CreatedAt <= TimeSpan.FromHours(LastStreamHours)
            : c.VideoId == newest.VideoId).ToList();
    }

    string CurrentGame(string channel)
    {
        try { return CPH.TwitchGetExtendedUserInfoByLogin(channel)?.GameId; }
        catch (Exception e) { CPH.LogWarn($"[ClipReel] current game failed: {e.Message}"); return null; }
    }

    // days 0 means any age.
    List<ClipData> Fetch(string channel, int days)
    {
        try
        {
            // isFeatured defaults to true in these overloads; null means all clips.
            return (days > 0
                ? CPH.GetClipsForUser(channel, TimeSpan.FromDays(days), ClipPool, null)
                : CPH.GetClipsForUser(channel, ClipPool, null)) ?? new List<ClipData>();
        }
        catch (Exception e)
        {
            CPH.LogWarn($"[ClipReel] clips for {days} days failed: {e.Message}");
            return new List<ClipData>();
        }
    }
}
