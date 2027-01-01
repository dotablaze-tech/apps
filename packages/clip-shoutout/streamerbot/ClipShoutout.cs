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
    const int RecentDays = 90;
    const int ClipPool = 40;
    const double MinClipSeconds = 5;
    static readonly TimeSpan Cooldown = TimeSpan.FromSeconds(5);
    static readonly Random Rng = new Random();
    static readonly object CooldownLock = new object();
    static DateTime lastCommandUtc = DateTime.MinValue;

    public bool Execute()
    {
        bool isCommand = args.ContainsKey("command");
        string login, userId;
        string chatTarget = null;
        int viewers = 0;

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
            if (!isMod && (string.IsNullOrEmpty(callerId) || callerId != broadcasterId))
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
            // After the lookup, so a mistyped name does not block the corrected one.
            if (!StartCooldown())
            {
                CPH.LogInfo($"[ClipShoutout] !so for {login} ignored: cooldown");
                return false;
            }
            userId = found.UserId;
        }
        else
        {
            CPH.TryGetArg("userName", out login);
            CPH.TryGetArg("userId", out userId);
            // Read before the user lookup below, which may overwrite the raid's arguments.
            CPH.TryGetArg("viewers", out viewers);
            if (string.IsNullOrEmpty(userId))
                return false;
        }

        CPH.LogInfo($"[ClipShoutout] triggered by {(isCommand ? "command" : "raid")} for {login}");

        var info = CPH.TwitchGetExtendedUserInfoById(userId);
        string display = info?.UserName ?? login;
        login = info?.UserLogin ?? login;
        string game = info?.Game ?? "";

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

        ClipData clip = PickClip(userId);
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

    static bool StartCooldown()
    {
        lock (CooldownLock)
        {
            DateTime now = DateTime.UtcNow;
            // Absolute, so a clock set back cannot block !so until it catches up.
            if ((now - lastCommandUtc).Duration() < Cooldown) return false;
            lastCommandUtc = now;
            return true;
        }
    }

    ClipData PickClip(string userId)
    {
        List<ClipData> clips = null;
        // isFeatured defaults to true in these overloads; null means all clips.
        try { clips = CPH.GetClipsForUserById(userId, TimeSpan.FromDays(RecentDays), ClipPool, null); }
        catch (Exception e) { CPH.LogWarn($"[ClipShoutout] recent clips failed: {e.Message}"); }
        if (clips == null || clips.Count == 0)
        {
            try { clips = CPH.GetClipsForUserById(userId, ClipPool, null); }
            catch (Exception e) { CPH.LogWarn($"[ClipShoutout] top clips failed: {e.Message}"); }
        }
        var usable = (clips ?? new List<ClipData>()).Where(c => c.Duration >= MinClipSeconds).ToList();
        if (usable.Count == 0) usable = clips ?? new List<ClipData>();
        return usable.Count == 0 ? null : usable[Rng.Next(usable.Count)];
    }

    static JObject ClipJson(ClipData c)
    {
        return new JObject
        {
            ["id"] = c.Id,
            ["title"] = c.Title,
            ["duration"] = c.Duration,
            ["creator"] = c.CreatorName,
            ["views"] = c.ViewCount,
        };
    }
}
