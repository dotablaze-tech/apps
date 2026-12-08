package twitch

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTestHelix(f *fakeTwitch, c *clock) *helix {
	return newHelix("client-id", "s3cret", f.srv.Client(), f.tokenURL(), f.apiURL(), c.now)
}

func streams(t *testing.T, h *helix, logins ...string) map[string]stream {
	t.Helper()
	got, err := h.streams(context.Background(), logins)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTokenIsRequestedWithTheSecretInTheBodyOnly(t *testing.T) {
	f := newFakeTwitch(t)
	streams(t, newTestHelix(f, &clock{}), "dotablaze")

	form := f.tokenForms[0]
	if form.Get("client_id") != "client-id" || form.Get("client_secret") != "s3cret" || form.Get("grant_type") != "client_credentials" {
		t.Fatalf("form %v", form)
	}
	if strings.Contains(f.tokenURLs[0], "s3cret") {
		t.Fatalf("secret in URL %q", f.tokenURLs[0])
	}
	if f.auth[0] != "Bearer token-1" || f.clientIDs[0] != "client-id" {
		t.Fatalf("auth %q client id %q", f.auth[0], f.clientIDs[0])
	}
}

func TestTokenIsCachedUntilShortlyBeforeExpiry(t *testing.T) {
	f := newFakeTwitch(t)
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h := newTestHelix(f, c)

	streams(t, h, "a")
	c.t = c.t.Add(50 * time.Minute)
	streams(t, h, "a")
	if f.tokens != 1 {
		t.Fatalf("tokens requested %d, want 1", f.tokens)
	}

	c.t = c.t.Add(9*time.Minute + 30*time.Second)
	streams(t, h, "a")
	if f.tokens != 2 || f.auth[len(f.auth)-1] != "Bearer token-2" {
		t.Fatalf("tokens requested %d, last auth %q", f.tokens, f.auth[len(f.auth)-1])
	}
}

func TestRejectedTokenIsRefreshedOnce(t *testing.T) {
	f := newFakeTwitch(t)
	f.rejected["Bearer token-1"] = true
	f.goLive("a", "A", "1")

	got := streams(t, newTestHelix(f, &clock{}), "a")

	if got["a"].ID != "1" || f.tokens != 2 || len(f.streamCalls) != 2 {
		t.Fatalf("got %v, tokens %d, calls %d", got, f.tokens, len(f.streamCalls))
	}
}

func TestPersistentUnauthorisedFailsWithoutLooping(t *testing.T) {
	f := newFakeTwitch(t)
	f.rejectAll = true

	_, err := newTestHelix(f, &clock{}).streams(context.Background(), []string{"a"})

	if err == nil || f.tokens != 2 || len(f.streamCalls) != 2 {
		t.Fatalf("err %v, tokens %d, calls %d", err, f.tokens, len(f.streamCalls))
	}
}

func TestTokenFailureNeverEchoesTheSecret(t *testing.T) {
	f := newFakeTwitch(t)
	f.tokenStatus = http.StatusBadRequest
	h := newTestHelix(f, &clock{})

	_, err := h.streams(context.Background(), []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "400") || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err %v", err)
	}

	h.tokenURL = "http://127.0.0.1:1/oauth2/token"
	_, err = h.streams(context.Background(), []string{"a"})
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err %v", err)
	}
}

func TestStreamsParsesLiveStreamsByLogin(t *testing.T) {
	f := newFakeTwitch(t)
	f.goLive("dotablaze", "Dotablaze", "42")

	got := streams(t, newTestHelix(f, &clock{}), "dotablaze", "imnoura")

	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	s := got["dotablaze"]
	if s.ID != "42" || s.UserName != "Dotablaze" || s.GameName != "Fortnite" || s.ViewerCount != 7 ||
		!s.StartedAt.Equal(time.Date(2026, 11, 29, 8, 38, 0, 0, time.UTC)) ||
		!strings.Contains(s.ThumbnailURL, "{width}x{height}") || !strings.HasPrefix(s.Title, "Fortnite Treasure") {
		t.Fatalf("stream %+v", s)
	}
	if got := f.streamCalls[0]["user_login"]; !slices.Equal(got, []string{"dotablaze", "imnoura"}) {
		t.Fatalf("logins %v", got)
	}
}

// Helix returns 20 streams per page unless asked for more.
func TestStreamsBatchesAHundredLoginsPerCall(t *testing.T) {
	f := newFakeTwitch(t)
	var logins []string
	for i := range 150 {
		logins = append(logins, "u"+strconv.Itoa(i))
	}
	f.goLive("u0", "U0", "1")
	f.goLive("u149", "U149", "2")

	got := streams(t, newTestHelix(f, &clock{}), logins...)

	if len(got) != 2 || len(f.streamCalls) != 2 {
		t.Fatalf("got %v in %d calls", got, len(f.streamCalls))
	}
	if len(f.streamCalls[0]["user_login"]) != 100 || len(f.streamCalls[1]["user_login"]) != 50 {
		t.Fatal("wrong batch sizes")
	}
	if f.streamCalls[0].Get("first") != "100" {
		t.Fatalf("first %q", f.streamCalls[0].Get("first"))
	}
}

func TestStreamsReportsHelixErrors(t *testing.T) {
	f := newFakeTwitch(t)
	f.streamsStatus = http.StatusServiceUnavailable

	if _, err := newTestHelix(f, &clock{}).streams(context.Background(), []string{"a"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestUserIsFetchedOncePerLogin(t *testing.T) {
	f := newFakeTwitch(t)
	f.users["dotablaze"] = user{ID: "100", DisplayName: "Dotablaze", ProfileImageURL: "https://img/p.png"}
	h := newTestHelix(f, &clock{})

	for range 2 {
		u, err := h.user(context.Background(), "dotablaze")
		if err != nil || u.ID != "100" || u.DisplayName != "Dotablaze" || u.ProfileImageURL != "https://img/p.png" {
			t.Fatalf("user %+v err %v", u, err)
		}
	}
	if len(f.userCalls) != 1 {
		t.Fatalf("calls %d", len(f.userCalls))
	}
}

func TestAnUnknownUserIsAskedAboutOnlyHourly(t *testing.T) {
	f := newFakeTwitch(t)
	f.unknown["ghost"] = true
	c := &clock{}
	h := newTestHelix(f, c)

	for range 3 {
		if _, err := h.user(context.Background(), "ghost"); !errors.Is(err, errUserNotFound) {
			t.Fatalf("err %v", err)
		}
	}
	if len(f.userCalls) != 1 {
		t.Fatalf("calls %d", len(f.userCalls))
	}

	f.unknown["ghost"] = false
	f.users["ghost"] = user{DisplayName: "Ghost"}
	c.t = c.t.Add(time.Hour - time.Second)
	if _, err := h.user(context.Background(), "ghost"); !errors.Is(err, errUserNotFound) {
		t.Fatalf("err %v", err)
	}
	c.t = c.t.Add(time.Second)
	if u, err := h.user(context.Background(), "ghost"); err != nil || u.DisplayName != "Ghost" {
		t.Fatalf("user %+v err %v", u, err)
	}
}

func TestUserRequestFailuresAreNotCached(t *testing.T) {
	f := newFakeTwitch(t)
	f.usersStatus = http.StatusInternalServerError
	h := newTestHelix(f, &clock{})

	if _, err := h.user(context.Background(), "dotablaze"); err == nil {
		t.Fatal("expected an error")
	}
	f.usersStatus = 0
	if u, err := h.user(context.Background(), "dotablaze"); err != nil || u.ID == "" {
		t.Fatalf("user %+v err %v", u, err)
	}
}
