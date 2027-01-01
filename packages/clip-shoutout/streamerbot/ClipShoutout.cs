// Action "Clip Shoutout". Triggers: Twitch > Chat > Chat Message (reads !so / !shoutout itself)
// or Command !so, and Twitch > Raid > Raid.
// Posts the chat shoutout, sends Twitch's official /shoutout, and broadcasts a clip
// to the overlay (overlay/index.html) over the Streamer.bot WebSocket server.
using System;
using System.Collections.Generic;
using System.Linq;
using Newtonsoft.Json;
using Newtonsoft.Json.Linq;
using Twitch.Common.Models.Api;

public class CPHInline
{
    const int LastStreamDays = 14;
    const int LastStreamHours = 12;
    const int RecentDays = 90;
    const int YearDays = 365;
    // One page of Twitch's clip list, which is sorted by views.
    const int ClipPool = 100;
    const int EnoughClips = 3;
    const double MinClipSeconds = 7;
    const double MaxClipSeconds = 30;
    // More than one pick can choose from, or clips would repeat before the others had a turn.
    const int ShownPerChannel = 300;
    const string ShownVar = "clipShoutoutShown";
    static readonly Random Rng = new Random();

    public bool Execute()
    {
        bool isCommand = args.ContainsKey("command");
        string login, userId;
        string chatTarget = null;

        // Installed on the Chat Message trigger so no Streamer.bot command has to exist:
        // every chat line arrives here and anything that is not !so / !shoutout is ignored.
        if (!isCommand && args.ContainsKey("message"))
        {
            string[] parts = (args["message"]?.ToString() ?? "").Trim()
                .Split(new[] { ' ' }, StringSplitOptions.RemoveEmptyEntries);
            if (parts.Length == 0) return false;
            string word = parts[0].ToLowerInvariant();
            if (word != "!so" && word != "!shoutout") return false;
            isCommand = true;
            chatTarget = parts.Length > 1 ? parts[1] : "";
        }

        if (isCommand)
        {
            CPH.TryGetArg("isModerator", out bool isMod);
            CPH.TryGetArg("userId", out string callerId);
            CPH.TryGetArg("broadcastUserId", out string broadcasterId);
            // Command permissions are left open in the UI and enforced here, so no
            // Streamer.bot user group has to be maintained.
            if (!isMod && callerId != broadcasterId)
                return false;

            string input = chatTarget;
            if (input == null) CPH.TryGetArg("input0", out input);
            login = (input ?? "").Trim().TrimStart('@').ToLowerInvariant();
            if (login.Length == 0)
            {
                CPH.SendMessage("Usage: !so <channel>", true, true);
                return false;
            }
            if (login == (CPH.TryGetArg("broadcastUserName", out string me) ? me : "").ToLowerInvariant())
                return false;

            var found = CPH.TwitchGetExtendedUserInfoByLogin(login);
            if (found == null)
            {
                CPH.SendMessage($"Could not find a Twitch channel called {login}.", true, true);
                return false;
            }
            userId = found.UserId;
        }
        else
        {
            CPH.TryGetArg("userName", out login);
            CPH.TryGetArg("userId", out userId);
            if (string.IsNullOrEmpty(userId))
                return false;
        }

        CPH.LogInfo($"[ClipShoutout] triggered by {(isCommand ? "command" : "raid")} for {login}");

        var info = CPH.TwitchGetExtendedUserInfoById(userId);
        string display = info?.UserName ?? login;
        login = info?.UserLogin ?? login;
        string game = info?.Game ?? "";
        CPH.TryGetArg("viewers", out int viewers);

        string playing = game.Length > 0 ? $" They were last playing {game}." : "";
        CPH.SendMessage(isCommand
            ? $"Go show {display} some love at twitch.tv/{login}!{playing}"
            : $"Thank you for the raid, {display}! Everyone go follow them at twitch.tv/{login}.{playing}", true, true);

        // Twitch rejects this when offline or on cooldown (2 min global, 60 min per channel);
        // the chat message and clip still go out.
        try
        {
            if (!CPH.TwitchSendShoutoutById(userId))
                CPH.LogWarn($"[ClipShoutout] official shoutout for {login} was not accepted");
        }
        catch (Exception e) { CPH.LogWarn($"[ClipShoutout] official shoutout failed: {e.Message}"); }

        ClipData clip = PickClip(userId, info?.GameId);
        var payload = new JObject
        {
            ["kind"] = "dz.clip",
            ["type"] = "shoutout",
            ["reason"] = isCommand ? "so" : "raid",
            ["viewers"] = viewers,
            ["user"] = new JObject
            {
                ["login"] = login,
                ["display"] = display,
                ["avatar"] = info?.ProfileImageUrl ?? "",
                ["game"] = game,
            },
            ["clip"] = clip == null ? JValue.CreateNull() : (JToken)ClipJson(clip),
        };
        CPH.LogInfo($"[ClipShoutout] sent to overlay: {login}, viewers={viewers}, clip={(clip == null ? "none" : clip.Id)}");

        CPH.WebsocketBroadcastJson(payload.ToString(Formatting.None));
        return true;
    }

    // Best group first: last stream in the game they last played, that game, anything else.
    // Older clips join only while there are too few to choose from, and a clip is not
    // repeated until the others found have had a turn.
    ClipData PickClip(string userId, string gameId)
    {
        var groups = new List<List<ClipData>>();
        var names = new List<string>();
        var seen = new HashSet<string>();
        var tooShort = new List<ClipData>();
        Func<ClipData, bool> sameGame = c => !string.IsNullOrEmpty(gameId) && c.GameId == gameId;

        Action<string, IEnumerable<ClipData>> add = (name, clips) =>
        {
            var fresh = clips.Where(c => c.Duration >= MinClipSeconds && seen.Add(c.Id)).ToList();
            if (fresh.Count == 0) return;
            groups.Add(fresh);
            names.Add(name);
        };

        add("last stream", LastStream(Fetch(userId, LastStreamDays)).Where(sameGame));
        foreach (int days in new[] { RecentDays, YearDays, 0 })
        {
            var clips = Fetch(userId, days);
            string age = days == 0 ? "any age" : $"{days} days";
            add($"same game, {age}", clips.Where(sameGame));
            add($"any game, {age}", clips);
            tooShort.AddRange(clips.Where(c => c.Duration < MinClipSeconds));
            if (seen.Count >= EnoughClips) break;
        }
        if (groups.Count == 0 && tooShort.Count > 0)
        {
            groups.Add(tooShort.GroupBy(c => c.Id).Select(g => g.First()).ToList());
            names.Add("only short clips");
        }
        if (groups.Count == 0) return null;

        JObject history = LoadShown();
        var shown = (history[userId] as JArray ?? new JArray()).Select(t => t.ToString()).ToList();
        if (groups.All(g => g.All(c => shown.Contains(c.Id))))
        {
            string last = shown[shown.Count - 1];
            shown.Clear();
            if (groups.Sum(g => g.Count) > 1) shown.Add(last);
        }

        int i = groups.FindIndex(g => g.Any(c => !shown.Contains(c.Id)));
        var pool = groups[i].Where(c => !shown.Contains(c.Id)).ToList();
        // Twitch reports fractions, so a 30 second clip can read as slightly more.
        var rightLength = pool.Where(c => c.Duration < MaxClipSeconds + 1).ToList();
        if (rightLength.Count > 0) pool = rightLength;
        ClipData pick = pool[Rng.Next(pool.Count)];

        shown.Add(pick.Id);
        history[userId] = new JArray(shown.Skip(Math.Max(0, shown.Count - ShownPerChannel)));
        CPH.SetGlobalVar(ShownVar, history.ToString(Formatting.None), true);
        CPH.LogInfo($"[ClipShoutout] picked from {names[i]} ({pool.Count} to choose from), {pick.Duration:0}s, made {pick.CreatedAt:yyyy-MM-dd}");
        return pick;
    }

    // days 0 means any age.
    List<ClipData> Fetch(string userId, int days)
    {
        try
        {
            // isFeatured defaults to true in these overloads; null means all clips.
            return (days > 0
                ? CPH.GetClipsForUserById(userId, TimeSpan.FromDays(days), ClipPool, null)
                : CPH.GetClipsForUserById(userId, ClipPool, null)) ?? new List<ClipData>();
        }
        catch (Exception e)
        {
            CPH.LogWarn($"[ClipShoutout] clips for {days} days failed: {e.Message}");
            return new List<ClipData>();
        }
    }

    // The stream their newest clip came from. Twitch leaves VideoId empty when the channel
    // keeps no VODs, so clips made close to the newest one count too.
    static IEnumerable<ClipData> LastStream(List<ClipData> clips)
    {
        if (clips.Count == 0) return clips;
        ClipData newest = clips.OrderByDescending(c => c.CreatedAt).First();
        return clips.Where(c => string.IsNullOrEmpty(newest.VideoId) || string.IsNullOrEmpty(c.VideoId)
            ? newest.CreatedAt - c.CreatedAt <= TimeSpan.FromHours(LastStreamHours)
            : c.VideoId == newest.VideoId);
    }

    JObject LoadShown()
    {
        try { return JObject.Parse(CPH.GetGlobalVar<string>(ShownVar, true) ?? "{}"); }
        catch (Exception) { return new JObject(); }
    }

    static JObject ClipJson(ClipData c)
    {
        return new JObject
        {
            ["id"] = c.Id,
            ["title"] = c.Title,
            // The overlay shows the clip for this long, so this is also what cuts a long one.
            ["duration"] = Math.Min(c.Duration, MaxClipSeconds),
            ["creator"] = c.CreatorName,
            ["views"] = c.ViewCount,
        };
    }
}
