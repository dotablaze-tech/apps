package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	errOffline      = errors.New("stream is offline")
	errClipsBlocked = errors.New("clipping is not allowed for this channel")
	errUpstream     = errors.New("twitch request failed")
	errBadToken     = errors.New("twitch token unusable")
	errRefused      = errors.New("twitch refused the chat subscription")
)

// The token must carry exactly these: fewer and the bot cannot work, more and
// a leak costs more than it needs to. Kept sorted for comparison.
var wantScopes = []string{"clips:edit", "user:read:chat", "user:write:chat"}

type twitchClient struct {
	http         *http.Client
	authURL      string
	apiURL       string
	clientID     string
	clientSecret string
	refreshToken string
	broadcaster  string
	botID        string
	log          *slog.Logger
	// refreshRejected reports that the refresh token stopped working, wherever
	// that was noticed.
	refreshRejected chan error

	mu          sync.Mutex
	accessToken string
	expiry      time.Time
	now         func() time.Time
	poll        time.Duration
}

// The token is the bot account's; broadcaster is the channel it works in.
// Nothing here revokes a token: the account has authorizations besides ours.
func newTwitchClient(clientID, secret, refresh, broadcaster, botID string, log *slog.Logger) *twitchClient {
	return &twitchClient{
		http:         &http.Client{Timeout: 10 * time.Second},
		authURL:      "https://id.twitch.tv",
		apiURL:       "https://api.twitch.tv/helix",
		clientID:     clientID,
		clientSecret: secret,
		refreshToken: refresh,
		broadcaster:  broadcaster,
		botID:        botID,
		log:          log,

		refreshRejected: make(chan error, 1),

		now:  time.Now,
		poll: 2 * time.Second,
	}
}

// token returns a cached access token, refreshing it a minute before expiry or
// when it is the one Twitch just rejected. Naming the rejected token keeps
// concurrent callers from refreshing once each.
//
// A replaced refresh token is kept in memory only: this service cannot write
// its own secret.
func (c *twitchClient) token(ctx context.Context, rejected string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.accessToken != "" && c.accessToken != rejected && c.now().Add(time.Minute).Before(c.expiry) {
		return c.accessToken, nil
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.refreshToken},
		"client_id":     {c.clientID},
		"client_secret": {c.clientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.authURL+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: refresh: %v", errUpstream, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		// Also drop the access token: it must not keep the bot looking healthy.
		c.accessToken = ""
		err := fmt.Errorf("%w: refresh rejected with %d, the refresh token was replaced or revoked, or the client secret is wrong", errBadToken, resp.StatusCode)
		select {
		case c.refreshRejected <- err:
		default:
		}
		return "", err
	default:
		return "", fmt.Errorf("%w: refresh returned %d", errUpstream, resp.StatusCode)
	}
	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil || body.AccessToken == "" {
		return "", fmt.Errorf("%w: refresh response unreadable", errUpstream)
	}
	if body.RefreshToken != "" && body.RefreshToken != c.refreshToken {
		c.refreshToken = body.RefreshToken
		c.log.Warn("Twitch replaced the refresh token; the new one is held in memory only, so a restart may need a new authorization")
	}
	c.accessToken = body.AccessToken
	c.expiry = c.now().Add(time.Duration(body.ExpiresIn) * time.Second)
	return c.accessToken, nil
}

// validate checks that the token is live, carries exactly the wanted scopes
// and belongs to the bot account.
func (c *twitchClient) validate(ctx context.Context) error {
	resp, err := c.authorized(ctx, "OAuth ", func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, c.authURL+"/oauth2/validate", nil)
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: a fresh access token does not validate", errBadToken)
	default:
		return fmt.Errorf("%w: validate returned %d", errUpstream, resp.StatusCode)
	}
	var body struct {
		Scopes []string `json:"scopes"`
		UserID string   `json:"user_id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return fmt.Errorf("%w: validate response unreadable", errUpstream)
	}
	slices.Sort(body.Scopes)
	if !slices.Equal(body.Scopes, wantScopes) {
		return fmt.Errorf("%w: scopes are [%s], need exactly [%s]", errBadToken,
			strings.Join(body.Scopes, " "), strings.Join(wantScopes, " "))
	}
	if body.UserID != c.botID {
		return fmt.Errorf("%w: it does not belong to TWITCH_BOT_ID", errBadToken)
	}
	return nil
}

// authorized sends the request build makes, refreshing the access token and
// sending a new one once if Twitch rejects it.
func (c *twitchClient) authorized(ctx context.Context, scheme string, build func() (*http.Request, error)) (*http.Response, error) {
	rejected := ""
	for {
		tok, err := c.token(ctx, rejected)
		if err != nil {
			return nil, err
		}
		req, err := build()
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", scheme+tok)
		req.Header.Set("Client-Id", c.clientID)
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errUpstream, err)
		}
		if resp.StatusCode == http.StatusUnauthorized && rejected == "" {
			resp.Body.Close()
			rejected = tok
			continue
		}
		return resp, nil
	}
}

func (c *twitchClient) helix(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	target := c.apiURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return c.authorized(ctx, "Bearer ", func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
		if err == nil && body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, err
	})
}

// errorMessage returns Twitch's explanation of a failed call, safe to log.
func (c *twitchClient) errorMessage(resp *http.Response) string {
	var body struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, secret := range []string{c.clientSecret, c.refreshToken, c.accessToken} {
		if secret != "" {
			body.Message = strings.ReplaceAll(body.Message, secret, "[redacted]")
		}
	}
	return body.Message[:min(len(body.Message), 200)]
}

// subscribe asks for the channel's chat on a WebSocket session, reading as the
// bot account.
func (c *twitchClient) subscribe(ctx context.Context, sessionID string) error {
	resp, err := c.helix(ctx, http.MethodPost, "/eventsub/subscriptions", nil, map[string]any{
		"type":      "channel.chat.message",
		"version":   "1",
		"condition": map[string]string{"broadcaster_user_id": c.broadcaster, "user_id": c.botID},
		"transport": map[string]string{"method": "websocket", "session_id": sessionID},
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusAccepted:
		return nil
	case http.StatusForbidden:
		return fmt.Errorf("%w: status 403: %s (is the bot account banned from the channel?)", errRefused, c.errorMessage(resp))
	default:
		return fmt.Errorf("%w: subscribe returned %d", errUpstream, resp.StatusCode)
	}
}

// sendChat replies to a message as the bot account. Twitch answers 200 even
// when it drops a message, so the body decides.
func (c *twitchClient) sendChat(ctx context.Context, text, replyTo string) error {
	resp, err := c.helix(ctx, http.MethodPost, "/chat/messages", nil, map[string]string{
		"broadcaster_id":          c.broadcaster,
		"sender_id":               c.botID,
		"message":                 text,
		"reply_parent_message_id": replyTo,
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: send returned %d", errUpstream, resp.StatusCode)
	}
	var sent struct {
		Data []struct {
			IsSent     bool `json:"is_sent"`
			DropReason *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"drop_reason"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sent); err != nil || len(sent.Data) == 0 {
		return fmt.Errorf("%w: send response unreadable", errUpstream)
	}
	if d := sent.Data[0]; !d.IsSent {
		if d.DropReason == nil {
			return fmt.Errorf("%w: message dropped", errUpstream)
		}
		return fmt.Errorf("%w: message dropped, drop_reason %s: %s", errUpstream, d.DropReason.Code, d.DropReason.Message)
	}
	return nil
}

// createClip makes a clip of the live stream and waits until Twitch can serve
// it, bounded by ctx, so the returned link is not a 404.
func (c *twitchClient) createClip(ctx context.Context) (string, error) {
	resp, err := c.helix(ctx, http.MethodPost, "/clips", url.Values{"broadcaster_id": {c.broadcaster}}, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusAccepted:
	case http.StatusNotFound:
		return "", errOffline
	case http.StatusForbidden:
		return "", fmt.Errorf("%w: status 403: %s", errClipsBlocked, c.errorMessage(resp))
	default:
		return "", fmt.Errorf("%w: create returned %d", errUpstream, resp.StatusCode)
	}
	var created struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&created); err != nil || len(created.Data) == 0 {
		return "", fmt.Errorf("%w: create response unreadable", errUpstream)
	}
	id := created.Data[0].ID
	if c.waitReady(ctx, id) {
		return "https://clips.twitch.tv/" + id, nil
	}
	return "", fmt.Errorf("%w: clip %s not ready in time", errUpstream, id)
}

func (c *twitchClient) waitReady(ctx context.Context, id string) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(c.poll):
		}
		resp, err := c.helix(ctx, http.MethodGet, "/clips", url.Values{"id": {id}}, nil)
		if err != nil {
			return false
		}
		var got struct {
			Data []struct{ ID string } `json:"data"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&got)
		resp.Body.Close()
		if err == nil && len(got.Data) > 0 {
			return true
		}
	}
}
