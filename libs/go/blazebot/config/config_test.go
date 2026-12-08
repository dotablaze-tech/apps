package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func env(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func base(extra map[string]string) map[string]string {
	kv := map[string]string{
		"DISCORD_BOT_TOKEN": "tok",
		"DATABASE_URL":      "postgres://u:p@localhost:5432/db?sslmode=disable",
	}
	for k, v := range extra {
		kv[k] = v
	}
	return kv
}

func TestLoadDefaults(t *testing.T) {
	got, err := load(env(base(map[string]string{"WHITELISTED_GUILDS": "1"})))
	if err != nil {
		t.Fatal(err)
	}
	want := App{
		Mode:              ModeLocal,
		WhitelistedGuilds: []string{"1"},
		APIPort:           "8080",
		BotToken:          "tok",
		DatabaseURL:       "postgres://u:p@localhost:5432/db?sslmode=disable",
		GuildConfigFile:   DefaultGuildConfigFile,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLoadOverrides(t *testing.T) {
	got, err := load(env(base(map[string]string{
		"MODE":                 "non",
		"DEBUG":                "true",
		"API_PORT":             "9000",
		"WHITELISTED_GUILDS":   " 1, 2 ,,",
		"GUILD_CONFIG_FILE":    "/tmp/g.json",
		"TWITCH_CLIENT_ID":     "cid",
		"TWITCH_CLIENT_SECRET": "sec",
	})))
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != ModeNon || !got.Debug || got.APIPort != "9000" || got.GuildConfigFile != "/tmp/g.json" ||
		got.TwitchClientID != "cid" || got.TwitchClientSecret != "sec" {
		t.Fatalf("unexpected config %+v", got)
	}
	if !reflect.DeepEqual(got.WhitelistedGuilds, []string{"1", "2"}) {
		t.Fatalf("whitelist %q", got.WhitelistedGuilds)
	}
}

func TestLoadBuildsDSNFromPartsAndIgnoresJDBCURL(t *testing.T) {
	got, err := load(env(map[string]string{
		"DISCORD_BOT_TOKEN": "tok",
		"MODE":              "production",
		"DATABASE_URL":      "jdbc:postgresql://elsewhere:5432/x",
		"DATABASE_HOST":     "db.example",
		"DATABASE_NAME":     "dotablazetech_non",
		"DATABASE_USER":     "app",
		"DATABASE_PASSWORD": "p@ss/word?#",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := "postgres://app:p%40ss%2Fword%3F%23@db.example:5432/dotablazetech_non"
	if got.DatabaseURL != want {
		t.Fatalf("got %q, want %q", got.DatabaseURL, want)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want string
	}{
		"no token":                 {base(map[string]string{"DISCORD_BOT_TOKEN": ""}), "DISCORD_BOT_TOKEN"},
		"unknown mode":             {base(map[string]string{"MODE": "prd"}), "MODE"},
		"non without whitelist":    {base(map[string]string{"MODE": "non"}), "WHITELISTED_GUILDS"},
		"local with blank entries": {base(map[string]string{"MODE": "local", "WHITELISTED_GUILDS": " , "}), "WHITELISTED_GUILDS"},
		"bad debug":                {base(map[string]string{"DEBUG": "yes please"}), "DEBUG"},
		"no database":              {base(map[string]string{"MODE": "production", "DATABASE_URL": ""}), "DATABASE_HOST"},
		// A local run with a shared token must not act in every guild.
		"default without whitelist": {base(nil), "WHITELISTED_GUILDS"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := load(env(tc.env))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error mentioning %s", err, tc.want)
			}
		})
	}
}

func TestGuildAllowed(t *testing.T) {
	if !(App{}).GuildAllowed("9") {
		t.Fatal("empty whitelist must allow every guild")
	}
	a := App{Mode: ModeProduction, WhitelistedGuilds: []string{"1"}}
	if !a.GuildAllowed("1") || a.GuildAllowed("9") {
		t.Fatal("a non-empty whitelist is enforced in every mode")
	}
}

func TestTwitchEnabledNeedsBothCredentials(t *testing.T) {
	for app, want := range map[[2]string]bool{
		{"id", "secret"}: true,
		{"id", ""}:       false,
		{"", "secret"}:   false,
		{"", ""}:         false,
	} {
		a := App{TwitchClientID: app[0], TwitchClientSecret: app[1]}
		if got := a.TwitchEnabled(); got != want {
			t.Errorf("%q: got %v", app, got)
		}
	}
}

type auditCfg struct {
	ChannelID string `json:"channel_id"`
	Keep      int    `json:"keep"`
}

const guildsJSON = `{"guilds":{
	"2":{"levels":{}},
	"1":{"audit":{"channel_id":"c1"},"welcome":null,"bad":{"keep":"many"},"typo":{"chanel_id":"c1"}}
}}`

func TestSection(t *testing.T) {
	g, err := ParseGuilds([]byte(guildsJSON))
	if err != nil {
		t.Fatal(err)
	}
	cfg := auditCfg{Keep: 7}
	ok, err := g.Section("1", "audit", &cfg)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if cfg.ChannelID != "c1" || cfg.Keep != 7 {
		t.Fatalf("decode must keep preset defaults, got %+v", cfg)
	}
	for _, absent := range [][2]string{{"1", "twitch"}, {"1", "welcome"}, {"3", "audit"}} {
		if ok, err := g.Section(absent[0], absent[1], &auditCfg{}); ok || err != nil {
			t.Fatalf("%v: ok=%v err=%v", absent, ok, err)
		}
	}
	ok, err = g.Section("1", "bad", &auditCfg{})
	if ok || err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("malformed section: ok=%v err=%v", ok, err)
	}
	ok, err = g.Section("1", "typo", &auditCfg{})
	if ok || err == nil || !strings.Contains(err.Error(), "chanel_id") {
		t.Fatalf("unknown key: ok=%v err=%v", ok, err)
	}
}

func TestGuildIDsSortedAndNilSafe(t *testing.T) {
	g, err := ParseGuilds([]byte(guildsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g.IDs(), []string{"1", "2"}) {
		t.Fatalf("ids %q", g.IDs())
	}
	var none *Guilds
	if ok, err := none.Section("1", "audit", &auditCfg{}); ok || err != nil || len(none.IDs()) != 0 {
		t.Fatal("nil Guilds must behave as empty")
	}
}

func TestLoadGuilds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guilds.json")
	if _, err := LoadGuilds(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.WriteFile(path, []byte(guildsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := LoadGuilds(path)
	if err != nil || len(g.IDs()) != 2 {
		t.Fatalf("g=%v err=%v", g, err)
	}
	if _, err := ParseGuilds([]byte(`{"guilds":[]}`)); err == nil {
		t.Fatal("expected error for wrong shape")
	}
}
