package twitch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	defaultTokenURL = "https://id.twitch.tv/oauth2/token"
	defaultAPIURL   = "https://api.twitch.tv/helix"

	// The most logins one Helix request takes, and the page size that returns
	// all of them; the default page is 20.
	maxLogins = 100
	// How long before expiry a token is replaced.
	tokenMargin = time.Minute
	maxBody     = 1 << 20
	// How long a login Twitch does not know is left alone, so a typo does not
	// cost a request on every poll.
	missingRetry = time.Hour
)

var errUserNotFound = errors.New("twitch user not found")

type stream struct {
	ID          string    `json:"id"`
	UserLogin   string    `json:"user_login"`
	UserName    string    `json:"user_name"`
	GameName    string    `json:"game_name"`
	Title       string    `json:"title"`
	ViewerCount int       `json:"viewer_count"`
	StartedAt   time.Time `json:"started_at"`
	// ThumbnailURL holds {width} and {height} placeholders.
	ThumbnailURL string `json:"thumbnail_url"`
}

type user struct {
	// ID survives account renames, unlike the login.
	ID              string `json:"id"`
	DisplayName     string `json:"display_name"`
	ProfileImageURL string `json:"profile_image_url"`
}

// helix is a Twitch API client using an app access token. It is not safe for
// concurrent use: only the poll loop calls it.
type helix struct {
	clientID string
	secret   string
	tokenURL string
	apiURL   string
	client   *http.Client
	now      func() time.Time

	token   string
	expires time.Time
	users   map[string]user
	// missing holds, per unknown login, when to ask Twitch again.
	missing map[string]time.Time
}

func newHelix(clientID, secret string, client *http.Client, tokenURL, apiURL string, now func() time.Time) *helix {
	return &helix{
		clientID: clientID,
		secret:   secret,
		tokenURL: tokenURL,
		apiURL:   apiURL,
		client:   client,
		now:      now,
		users:    map[string]user{},
		missing:  map[string]time.Time{},
	}
}

// streams returns the live streams among logins, keyed by login. Any failed
// request fails the whole call, so that a missing key always means offline.
func (h *helix) streams(ctx context.Context, logins []string) (map[string]stream, error) {
	live := map[string]stream{}
	for batch := range slices.Chunk(logins, maxLogins) {
		var out struct {
			Data []stream `json:"data"`
		}
		query := url.Values{"user_login": batch, "first": {fmt.Sprint(maxLogins)}}
		if err := h.get(ctx, "/streams", query, &out); err != nil {
			return nil, err
		}
		for _, s := range out.Data {
			live[strings.ToLower(s.UserLogin)] = s
		}
	}
	return live, nil
}

// user returns login's profile, fetched once per process. A login Twitch does
// not know fails with errUserNotFound and is asked about again only after
// missingRetry.
func (h *helix) user(ctx context.Context, login string) (user, error) {
	if u, ok := h.users[login]; ok {
		return u, nil
	}
	if retryAt, ok := h.missing[login]; ok && h.now().Before(retryAt) {
		return user{}, errUserNotFound
	}
	var out struct {
		Data []user `json:"data"`
	}
	if err := h.get(ctx, "/users", url.Values{"login": {login}}, &out); err != nil {
		return user{}, err
	}
	if len(out.Data) == 0 {
		h.missing[login] = h.now().Add(missingRetry)
		return user{}, errUserNotFound
	}
	delete(h.missing, login)
	h.users[login] = out.Data[0]
	return out.Data[0], nil
}

func (h *helix) get(ctx context.Context, path string, query url.Values, out any) error {
	for retried := false; ; retried = true {
		token, err := h.accessToken(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.apiURL+path+"?"+query.Encode(), nil)
		if err != nil {
			return fmt.Errorf("twitch %s: %w", path, err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Client-Id", h.clientID)
		err = h.do(req, out)
		// A token can be revoked before it expires.
		var status statusError
		if errors.As(err, &status) && status == http.StatusUnauthorized && !retried {
			h.token = ""
			continue
		}
		if err != nil {
			return fmt.Errorf("twitch %s: %w", path, err)
		}
		return nil
	}
}

func (h *helix) accessToken(ctx context.Context) (string, error) {
	if h.token != "" && h.now().Before(h.expires) {
		return h.token, nil
	}
	// The secret goes in the body: URLs end up in error messages and logs.
	form := url.Values{
		"client_id":     {h.clientID},
		"client_secret": {h.secret},
		"grant_type":    {"client_credentials"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("twitch token: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := h.do(req, &out); err != nil {
		return "", fmt.Errorf("twitch token: %w", err)
	}
	if out.AccessToken == "" {
		return "", errors.New("twitch token: empty response")
	}
	h.token = out.AccessToken
	h.expires = h.now().Add(time.Duration(out.ExpiresIn)*time.Second - tokenMargin)
	return h.token, nil
}

// statusError is a non-200 response. The body is left out of the message as it
// is not ours to vouch for in logs.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("status %d", int(e)) }

func (h *helix) do(req *http.Request, out any) error {
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return statusError(resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}
