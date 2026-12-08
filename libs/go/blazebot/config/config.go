// Package config loads blazebot's environment settings and its declarative
// per-guild config file.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Mode is the deployment the bot runs in.
type Mode string

// Accepted MODE values.
const (
	ModeProduction Mode = "production"
	ModeNon        Mode = "non"
	ModeLocal      Mode = "local"
)

// DefaultGuildConfigFile is where the chart mounts the guild config.
const DefaultGuildConfigFile = "/etc/blazebot/guilds.json"

// App is the process configuration read from the environment.
type App struct {
	Mode     Mode
	Debug    bool
	APIPort  string
	BotToken string
	// WhitelistedGuilds limits the bot to these guilds in every mode when
	// non-empty. Load requires it outside production.
	WhitelistedGuilds []string
	// DatabaseURL is a postgres:// DSN.
	DatabaseURL     string
	GuildConfigFile string
	// TwitchClientID and TwitchClientSecret are optional; see TwitchEnabled.
	TwitchClientID     string
	TwitchClientSecret string
}

// GuildAllowed reports whether the bot may act in guildID.
func (a App) GuildAllowed(guildID string) bool {
	return len(a.WhitelistedGuilds) == 0 || slices.Contains(a.WhitelistedGuilds, guildID)
}

// TwitchEnabled reports whether both Twitch credentials are set. Twitch
// features must switch themselves off when it is false.
func (a App) TwitchEnabled() bool { return a.TwitchClientID != "" && a.TwitchClientSecret != "" }

// Load reads App from the environment.
func Load() (App, error) { return load(os.Getenv) }

func load(getenv func(string) string) (App, error) {
	or := func(key, fallback string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return fallback
	}
	a := App{
		// Production is never the default: there an empty allowlist means every
		// guild the bot is in, and commands are overwritten globally.
		Mode:               Mode(or("MODE", string(ModeLocal))),
		APIPort:            or("API_PORT", "8080"),
		BotToken:           getenv("DISCORD_BOT_TOKEN"),
		GuildConfigFile:    or("GUILD_CONFIG_FILE", DefaultGuildConfigFile),
		TwitchClientID:     getenv("TWITCH_CLIENT_ID"),
		TwitchClientSecret: getenv("TWITCH_CLIENT_SECRET"),
	}
	for _, id := range strings.Split(getenv("WHITELISTED_GUILDS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			a.WhitelistedGuilds = append(a.WhitelistedGuilds, id)
		}
	}

	switch a.Mode {
	case ModeProduction, ModeNon, ModeLocal:
	default:
		return App{}, fmt.Errorf("MODE %q: want production, non or local", a.Mode)
	}
	if v := getenv("DEBUG"); v != "" {
		debug, err := strconv.ParseBool(v)
		if err != nil {
			return App{}, fmt.Errorf("DEBUG %q: want true or false", v)
		}
		a.Debug = debug
	}
	if a.BotToken == "" {
		return App{}, errors.New("DISCORD_BOT_TOKEN is required")
	}
	// A test deployment sharing a bot with real servers must never act in them.
	if a.Mode != ModeProduction && len(a.WhitelistedGuilds) == 0 {
		return App{}, fmt.Errorf("WHITELISTED_GUILDS is required when MODE=%s", a.Mode)
	}

	dsn, err := databaseURL(getenv)
	if err != nil {
		return App{}, err
	}
	a.DatabaseURL = dsn
	return a, nil
}

// databaseURL prefers a postgres:// DATABASE_URL. Any other form (such as a
// jdbc: URL shared with other services) is ignored in favour of the parts.
func databaseURL(getenv func(string) string) (string, error) {
	if v := getenv("DATABASE_URL"); strings.HasPrefix(v, "postgres://") || strings.HasPrefix(v, "postgresql://") {
		return v, nil
	}
	host, name, user := getenv("DATABASE_HOST"), getenv("DATABASE_NAME"), getenv("DATABASE_USER")
	if host == "" || name == "" || user == "" {
		return "", errors.New("set DATABASE_HOST, DATABASE_NAME and DATABASE_USER, or a postgres:// DATABASE_URL")
	}
	port := getenv("DATABASE_PORT")
	if port == "" {
		port = "5432"
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, getenv("DATABASE_PASSWORD")),
		Host:   net.JoinHostPort(host, port),
		Path:   "/" + name,
	}
	return u.String(), nil
}
