// Action "Podium - Fetch". No trigger: the overlay calls it by name over the WebSocket when it
// connects, and gets the current podium back as a broadcast, because DoAction itself only
// answers {"status":"ok"}.
using System;
using System.Linq;
using Newtonsoft.Json;
using Newtonsoft.Json.Linq;

public class CPHInline
{
    const string Key = "dzPodium";
    // Same cut-off as Podium - Redeem: never show an earlier stream's podium.
    static readonly TimeSpan MaxAge = TimeSpan.FromHours(12);

    public bool Execute()
    {
        JObject podium;
        try { podium = JObject.Parse(CPH.GetGlobalVar<string>(Key, true) ?? "{}"); }
        catch { podium = new JObject(); }

        var list = new JArray();
        foreach (var p in podium.Properties())
        {
            if (Fresh(p.Value["at"]))
                list.Add(new JObject { ["place"] = int.Parse(p.Name), ["user"] = p.Value });
        }

        var payload = new JObject
        {
            ["kind"] = "dz.podium",
            ["type"] = "state",
            ["podium"] = list,
        };
        CPH.WebsocketBroadcastJson(payload.ToString(Formatting.None));
        return true;
    }

    // "at" is Unix seconds, so it survives JObject.Parse without date conversion.
    static bool Fresh(JToken at)
    {
        long secs;
        return at != null && long.TryParse(at.ToString(), out secs)
            && DateTimeOffset.UtcNow.ToUnixTimeSeconds() - secs <= (long)MaxAge.TotalSeconds;
    }
}
