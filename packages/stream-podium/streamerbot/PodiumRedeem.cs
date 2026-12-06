// Action "Podium - Redeem". Triggers: Twitch > Channel Reward > Reward Redemption, once each
// for the First, Second and Third rewards. Posts the chat callout, stores the place and
// broadcasts the whole podium to the overlay.
using System;
using System.Linq;
using Newtonsoft.Json;
using Newtonsoft.Json.Linq;

public class CPHInline
{
    const string Key = "dzPodium";
    // A podium older than this belongs to an earlier stream even if Stream Online was missed
    // (Streamer.bot started after going live).
    static readonly TimeSpan MaxAge = TimeSpan.FromHours(12);

    // Actions run concurrently on the default queue, so two claims in the same second would
    // both read the old podium and the later write would drop the other place.
    static readonly object Gate = new object();

    static readonly string[] Words = { "", "FIRST", "SECOND", "THIRD" };
    static readonly string[] Medals = { "", "\U0001F947", "\U0001F948", "\U0001F949" };

    public bool Execute()
    {
        CPH.TryGetArg("rewardName", out string reward);
        int place = Array.FindIndex(new[] { "", "first", "second", "third" },
            w => w.Length > 0 && w == (reward ?? "").Trim().ToLowerInvariant());
        if (place < 1)
        {
            CPH.LogWarn("[Podium] reward '" + reward + "' is not First, Second or Third");
            return false;
        }

        CPH.TryGetArg("userId", out string userId);
        CPH.TryGetArg("userName", out string login);
        CPH.TryGetArg("user", out string display);
        string avatar = "";
        try
        {
            var info = string.IsNullOrEmpty(userId) ? null : CPH.TwitchGetExtendedUserInfoById(userId);
            if (info != null)
            {
                avatar = info.ProfileImageUrl ?? "";
                display = string.IsNullOrEmpty(info.UserName) ? display : info.UserName;
                login = string.IsNullOrEmpty(info.UserLogin) ? login : info.UserLogin;
            }
        }
        catch (Exception e) { CPH.LogWarn("[Podium] user lookup failed: " + e.Message); }
        if (string.IsNullOrEmpty(display)) display = login ?? "someone";

        lock (Gate)
        {
            JObject podium = Load();
            // Twitch allows each reward once per stream, so a place that is already taken means
            // this is a new stream: start a fresh podium.
            if (podium[place.ToString()] != null) podium = new JObject();
            podium[place.ToString()] = new JObject
            {
                ["login"] = (login ?? display).ToLowerInvariant(),
                ["display"] = display,
                ["avatar"] = avatar,
                ["at"] = DateTimeOffset.UtcNow.ToUnixTimeSeconds(),
            };
            CPH.SetGlobalVar(Key, podium.ToString(Formatting.None), true);

            // "silent" is only passed by a manual DoAction, to test or correct the podium without
            // posting in chat.
            CPH.TryGetArg("silent", out bool silent);
            if (!silent)
                CPH.SendMessage(Medals[place] + " " + display + " was " + Words[place] + "!", true, true);

            var payload = new JObject
            {
                ["kind"] = "dz.podium",
                ["type"] = "claim",
                ["place"] = place,
                ["podium"] = ToList(podium),
            };
            CPH.WebsocketBroadcastJson(payload.ToString(Formatting.None));
        }
        return true;
    }

    JObject Load()
    {
        JObject podium;
        try { podium = JObject.Parse(CPH.GetGlobalVar<string>(Key, true) ?? "{}"); }
        catch { podium = new JObject(); }
        foreach (var p in podium.Properties().ToList())
        {
            if (!Fresh(p.Value["at"])) p.Remove();
        }
        return podium;
    }

    static JArray ToList(JObject podium)
    {
        var list = new JArray();
        foreach (var p in podium.Properties())
            list.Add(new JObject { ["place"] = int.Parse(p.Name), ["user"] = p.Value });
        return list;
    }

    // "at" is Unix seconds, so it survives JObject.Parse without date conversion.
    static bool Fresh(JToken at)
    {
        long secs;
        return at != null && long.TryParse(at.ToString(), out secs)
            && DateTimeOffset.UtcNow.ToUnixTimeSeconds() - secs <= (long)MaxAge.TotalSeconds;
    }
}
