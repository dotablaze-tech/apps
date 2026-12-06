// Action "Podium - Reset". Trigger: Twitch > General > Stream Online. Clears the podium so a
// new stream starts with three open places.
using Newtonsoft.Json.Linq;

public class CPHInline
{
    public bool Execute()
    {
        CPH.SetGlobalVar("dzPodium", "{}", true);
        CPH.WebsocketBroadcastJson(new JObject
        {
            ["kind"] = "dz.podium",
            ["type"] = "reset",
        }.ToString(Newtonsoft.Json.Formatting.None));
        return true;
    }
}
