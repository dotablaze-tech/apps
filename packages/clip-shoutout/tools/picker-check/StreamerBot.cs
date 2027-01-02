// Stand-ins for the parts of Streamer.bot that ClipShoutout.cs and ClipReel.cs use.
using System;
using System.Collections.Generic;
using System.Linq;
using System.Net;
using System.Net.Http;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;

namespace Twitch.Common.Models.Api
{
    public class ClipData
    {
        public string Id, Title, CreatorName, VideoId, GameId;
        public int ViewCount;
        public float Duration;
        public DateTime CreatedAt;
    }
}

public class UserInfo
{
    public string UserId, UserLogin, UserName, Game, GameId, ProfileImageUrl;
}

public class FakeCph
{
    public static readonly DateTime Now = DateTime.UtcNow;
    public List<Twitch.Common.Models.Api.ClipData> Clips = new List<Twitch.Common.Models.Api.ClipData>();
    public Dictionary<string, object> Args = new Dictionary<string, object>();
    public Dictionary<string, object> Globals = new Dictionary<string, object>();
    public List<string> Log = new List<string>();
    public List<string> Sent = new List<string>();
    public string GameId = "rocket";
    public bool ClipsFail;

    public bool TryGetArg<T>(string name, out T value)
    {
        bool found = Args.TryGetValue(name, out object raw) && raw is T;
        value = found ? (T)raw : default(T);
        return found;
    }

    public UserInfo TwitchGetExtendedUserInfoById(string id) =>
        new UserInfo { UserId = id, UserLogin = "friend", UserName = "Friend", Game = "A Game", GameId = GameId };
    public UserInfo TwitchGetExtendedUserInfoByLogin(string login) => TwitchGetExtendedUserInfoById("1");

    public List<Twitch.Common.Models.Api.ClipData> GetClipsForUserById(string id, TimeSpan age, int count, bool? isFeatured = true) =>
        Page(Clips.Where(c => Now - c.CreatedAt <= age), count);
    public List<Twitch.Common.Models.Api.ClipData> GetClipsForUserById(string id, int count, bool? isFeatured = true) =>
        Page(Clips, count);
    public List<Twitch.Common.Models.Api.ClipData> GetClipsForUser(string login, TimeSpan age, int count, bool? isFeatured = true) =>
        GetClipsForUserById(login, age, count, isFeatured);
    public List<Twitch.Common.Models.Api.ClipData> GetClipsForUser(string login, int count, bool? isFeatured = true) =>
        GetClipsForUserById(login, count, isFeatured);
    List<Twitch.Common.Models.Api.ClipData> Page(IEnumerable<Twitch.Common.Models.Api.ClipData> clips, int count)
    {
        if (ClipsFail) throw new Exception("Twitch is down");
        return clips.OrderByDescending(c => c.ViewCount).Take(count).ToList();
    }

    public T GetGlobalVar<T>(string name, bool persisted = true) =>
        Globals.TryGetValue(name, out object v) ? (T)v : default(T);
    public void SetGlobalVar(string name, object value, bool persisted = true) => Globals[name] = value;
    public void SendMessage(string message, bool useBot = true, bool fallback = true) { }
    public bool TwitchSendShoutoutById(string id) => true;
    public void WebsocketBroadcastJson(string json) => Sent.Add(json);
    public void LogInfo(string line) => Log.Add(line);
    public void LogWarn(string line) => Log.Add(line);
}

// Answers the label lookup the way Twitch does.
public class FakeTwitch : HttpMessageHandler
{
    public static Dictionary<string, string> Labels = new Dictionary<string, string>();
    public static bool Down;
    public static int EmptyAnswers;

    protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken token)
    {
        if (Down) return new HttpResponseMessage(HttpStatusCode.ServiceUnavailable);
        if (EmptyAnswers-- > 0) return new HttpResponseMessage(HttpStatusCode.OK) { Content = new StringContent("{\"data\":{}}") };
        string query = (string)Newtonsoft.Json.Linq.JObject.Parse(await request.Content.ReadAsStringAsync())["query"];
        var clips = Regex.Matches(query, "(c\\d+):clip\\(slug:\"([^\"]+)\"\\)");
        if (clips.Count == 0 || clips.Count > 15) return new HttpResponseMessage(HttpStatusCode.BadRequest);
        var answers = clips.Select(m => $"\"{m.Groups[1].Value}\":{{\"contentClassificationLabels\":["
            + (Labels.TryGetValue(m.Groups[2].Value, out string label) ? $"{{\"id\":\"{label}\"}}" : "") + "]}");
        return new HttpResponseMessage(HttpStatusCode.OK) { Content = new StringContent("{\"data\":{" + string.Join(",", answers) + "}}") };
    }
}

public partial class CPHInline
{
    static CPHInline() { Web = new HttpClient(new FakeTwitch()); }

    public FakeCph CPH = new FakeCph();
    public Dictionary<string, object> args => CPH.Args;
}

namespace Reel
{
    public partial class CPHInline
    {
        public FakeCph CPH = new FakeCph();
    }
}
