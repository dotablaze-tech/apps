using System;
using System.Collections.Generic;
using System.Linq;
using Newtonsoft.Json.Linq;
using Twitch.Common.Models.Api;

static class Program
{
    static int failed;

    static ClipData Clip(string id, double daysOld, string game = "rocket", float seconds = 20, string video = "", int views = 10) =>
        new ClipData { Id = id, Title = id, CreatedAt = FakeCph.Now.AddDays(-daysOld), GameId = game, Duration = seconds, VideoId = video, ViewCount = views };

    static CPHInline Bot(params ClipData[] clips)
    {
        var bot = new CPHInline();
        bot.CPH.Clips.AddRange(clips);
        bot.args["command"] = "!so";
        bot.args["isModerator"] = true;
        bot.args["input0"] = "friend";
        return bot;
    }

    static JToken Shout(CPHInline bot)
    {
        bot.Execute();
        return JObject.Parse(bot.CPH.Sent.Last())["clip"];
    }

    static string Ids(CPHInline bot, int times) =>
        string.Join(" ", Enumerable.Range(0, times).Select(_ => (string)Shout(bot)["id"]));

    // Picks are random, so every rule is checked many times over.
    static void Check(string what, Func<bool> holds)
    {
        bool ok = Enumerable.Range(0, 200).All(_ => holds());
        if (!ok) failed++;
        Console.WriteLine($"{(ok ? "ok  " : "FAIL")} {what}");
    }

    static int Main()
    {
        Check("last stream in their last game comes first, then that game, then others", () =>
            Ids(Bot(Clip("popular", 50, views: 999), Clip("other", 40, "chess"), Clip("last", 2)), 3) == "last popular other");
        Check("last stream in another game does not jump ahead of their last game", () =>
            Ids(Bot(Clip("chess", 2, "chess"), Clip("rocket", 50)), 1) == "rocket");
        Check("clips of one VOD count as one stream; the VOD before it does not", () =>
            Ids(Bot(Clip("new", 2, video: "b"), Clip("before", 2.3, video: "a"), Clip("same", 2.9, video: "b")), 3).EndsWith("before"));
        Check("without VODs, clips made within 12 hours count as one stream", () =>
            Ids(Bot(Clip("new", 2), Clip("before", 2.6), Clip("same", 2.4)), 3).EndsWith("before"));
        Check("a year-old clip beats a more viewed ancient one", () =>
            Ids(Bot(Clip("ancient", 1400, views: 999), Clip("y1", 150), Clip("y2", 160), Clip("y3", 290)), 9).Contains("ancient") == false);
        Check("older clips fill in when recent ones are few", () =>
            Ids(Bot(Clip("recent", 10), Clip("old", 200), Clip("ancient", 1400)), 3) == "recent old ancient");
        Check("no clip repeats until all had a turn, and never twice in a row", () =>
        {
            var ids = Ids(Bot(Clip("a", 30), Clip("b", 31), Clip("c", 32)), 12).Split(' ');
            return ids.Take(3).Distinct().Count() == 3 && ids.Zip(ids.Skip(1), (x, y) => x != y).All(x => x);
        });
        Check("a channel with 100 clips shows all of them before repeating", () =>
            Ids(Bot(Enumerable.Range(0, 100).Select(n => Clip("c" + n, 20 + n / 2.0)).ToArray()), 100).Split(' ').Distinct().Count() == 100);
        Check("a single clip can repeat", () => Ids(Bot(Clip("a", 30)), 3) == "a a a");
        Check("30 seconds or less is preferred within a group", () =>
            Ids(Bot(Clip("long", 30, seconds: 55), Clip("fits", 31, seconds: 30.2f), Clip("fits2", 32)), 2).Contains("long") == false);
        Check("a long clip is cut at 30 seconds", () => (double)Shout(Bot(Clip("long", 30, seconds: 55)))["duration"] == 30);
        Check("under 7 seconds plays only when there is nothing else", () =>
            Ids(Bot(Clip("blip", 2, seconds: 5), Clip("ok", 1400)), 2) == "ok ok" && Ids(Bot(Clip("blip", 2, seconds: 5)), 1) == "blip");
        FakeTwitch.Labels["bet"] = "Gambling";
        FakeTwitch.Labels["gta"] = "MatureGame";
        for (int n = 0; n < 40; n++) FakeTwitch.Labels["bet" + n] = "Gambling";
        Check("a clip Twitch would cover with a warning is skipped, and older ones fill in", () =>
            Ids(Bot(Clip("bet", 2), Clip("old", 200), Clip("ancient", 1400)), 2) == "old ancient");
        Check("a mature game clip is not skipped", () => Ids(Bot(Clip("gta", 2), Clip("old", 200)), 1) == "gta");
        Check("40 blocked clips in front are all got past", () =>
            Ids(Bot(Enumerable.Range(0, 40).Select(n => Clip("bet" + n, 2)).Concat(new[] { Clip("old", 200) }).ToArray()), 2) == "old old");
        Check("blocked clips stay out after the history starts over", () =>
            !Ids(Bot(Clip("bet", 2), Clip("a", 30), Clip("b", 31)), 8).Contains("bet"));
        Check("only blocked clips sends the card alone", () => Shout(Bot(Clip("bet", 2))).Type == JTokenType.Null);
        Check("an empty answer is asked again", () =>
        {
            FakeTwitch.EmptyAnswers = 1;
            return Ids(Bot(Clip("bet", 2), Clip("old", 200)), 1) == "old";
        });
        Check("a failed label check still shows a clip", () =>
        {
            FakeTwitch.Down = true;
            try { return Ids(Bot(Clip("bet", 2)), 1) == "bet"; }
            finally { FakeTwitch.Down = false; }
        });
        Check("no clips sends none", () => Shout(Bot()).Type == JTokenType.Null);
        Check("a Twitch failure still sends the card", () =>
        {
            var bot = Bot(Clip("a", 1));
            bot.CPH.ClipsFail = true;
            return Shout(bot).Type == JTokenType.Null;
        });
        Check("an unknown game still gets a clip", () =>
        {
            var bot = Bot(Clip("a", 1, game: ""));
            bot.CPH.GameId = "";
            return Ids(bot, 1) == "a";
        });
        Check("unreadable history starts over", () =>
        {
            var bot = Bot(Clip("a", 1));
            bot.CPH.Globals["clipShoutoutShown"] = "not json";
            return Ids(bot, 1) == "a";
        });
        Check("a raid picks the same way", () =>
        {
            var bot = Bot(Clip("last", 2), Clip("older", 50));
            bot.args.Clear();
            bot.args["userName"] = "friend";
            bot.args["userId"] = "1";
            bot.args["viewers"] = 12;
            return Ids(bot, 1) == "last";
        });
        Console.WriteLine(failed == 0 ? "all passed" : $"{failed} failed");
        return failed == 0 ? 0 : 1;
    }
}
