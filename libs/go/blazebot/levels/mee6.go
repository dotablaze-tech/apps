package levels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	// Far beyond any server this runs against; stops a leaderboard that never
	// returns an empty page.
	maxPages = 50
	maxBody  = 16 << 20
)

// Player is one row of MEE6's leaderboard.
type Player struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	XP       int64  `json:"xp"`
	Messages int64  `json:"message_count"`
	Level    int    `json:"level"`
}

// Leaderboard reads another bot's XP for a guild.
type Leaderboard interface {
	Players(ctx context.Context, guildID string) ([]Player, error)
}

// MEE6 reads MEE6's public leaderboard.
type MEE6 struct {
	BaseURL string
	Client  *http.Client
}

// NewMEE6 returns a client for mee6.xyz.
func NewMEE6() *MEE6 {
	return &MEE6{BaseURL: "https://mee6.xyz", Client: &http.Client{Timeout: 30 * time.Second}}
}

// Players implements Leaderboard. It returns every player or an error, never
// part of the leaderboard.
func (m *MEE6) Players(ctx context.Context, guildID string) ([]Player, error) {
	var out []Player
	seen := map[string]bool{}
	for page := range maxPages {
		players, err := m.page(ctx, guildID, page)
		if err != nil {
			return nil, fmt.Errorf("mee6 page %d: %w", page, err)
		}
		if len(players) == 0 {
			return out, nil
		}
		for _, p := range players {
			if p.ID == "" {
				return nil, fmt.Errorf("mee6 page %d: a player has no id", page)
			}
			if !seen[p.ID] {
				seen[p.ID] = true
				out = append(out, p)
			}
		}
	}
	return nil, fmt.Errorf("mee6: still returning players after %d pages", maxPages)
}

func (m *MEE6) page(ctx context.Context, guildID string, page int) ([]Player, error) {
	u := fmt.Sprintf("%s/api/plugins/levels/leaderboard/%s?page=%d&limit=1000", m.BaseURL, url.PathEscape(guildID), page)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	// Go's default agent is commonly refused.
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; blazebot/1.0)")
	req.Header.Set("Accept", "application/json")
	resp, err := m.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	var body struct {
		Players []Player `json:"players"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return body.Players, nil
}
