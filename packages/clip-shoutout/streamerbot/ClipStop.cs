// Action "Clip Shoutout - Stop". Trigger: Twitch > Chat > Chat Message (reads !stop itself) or Command !stop.
// Hides the clip that is playing and clears any queued shoutouts.
using System;

public class CPHInline
{
    public bool Execute()
    {
        if (!args.ContainsKey("command") && args.ContainsKey("message")
            && (args["message"]?.ToString() ?? "").Trim().ToLowerInvariant() != "!stop")
            return false;

        CPH.TryGetArg("isModerator", out bool isMod);
        CPH.TryGetArg("userId", out string callerId);
        CPH.TryGetArg("broadcastUserId", out string broadcasterId);
        if (!isMod && (string.IsNullOrEmpty(callerId) || callerId != broadcasterId))
            return false;

        CPH.WebsocketBroadcastJson("{\"kind\":\"dz.clip\",\"type\":\"stop\"}");
        return true;
    }
}
