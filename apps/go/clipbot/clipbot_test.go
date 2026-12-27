package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProbes(t *testing.T) {
	ready := false
	h := routes(func() bool { return ready })
	get := func(target string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		return rec.Code
	}
	if get("/liveness") != http.StatusOK || get("/readiness") != http.StatusServiceUnavailable {
		t.Error("a reconnecting bot must be alive and not ready")
	}
	ready = true
	if get("/readiness") != http.StatusOK {
		t.Error("subscribed bot not ready")
	}
	if get("/clip") != http.StatusNotFound {
		t.Error("/clip still served")
	}
}

func testClient(f *fakeTwitch) *twitchClient {
	return f.client(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestCreateClipWaitsUntilReady(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	link, err := testClient(f).createClip(ctx)
	if err != nil || link != "https://clips.twitch.tv/CLIP1" {
		t.Fatalf("got %q, %v", link, err)
	}
	if f.getCalls.Load() < 2 {
		t.Error("returned link before the clip was ready")
	}
}

func TestCreateClipRefreshesRejectedToken(t *testing.T) {
	f := newFake(t)
	f.rejectFirstToken = true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := testClient(f).createClip(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.tokenCalls.Load(); got != 2 {
		t.Errorf("token refreshed %d times, want 2", got)
	}
}

func TestCreateClipTokenIsCached(t *testing.T) {
	f := newFake(t)
	c := testClient(f)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for range 2 {
		if _, err := c.createClip(ctx); err != nil {
			t.Fatal(err)
		}
		f.getCalls.Store(0)
	}
	if got := f.tokenCalls.Load(); got != 1 {
		t.Errorf("token fetched %d times, want 1", got)
	}
}

func TestCreateClipStatusMapping(t *testing.T) {
	for status, want := range map[int]error{
		http.StatusNotFound:  errOffline,
		http.StatusForbidden: errClipsBlocked,
		http.StatusTeapot:    errUpstream,
	} {
		f := newFake(t)
		f.createStatus = status
		_, err := testClient(f).createClip(context.Background())
		if !errors.Is(err, want) {
			t.Errorf("status %d: got %v, want %v", status, err, want)
		}
	}
}

func TestCreateClipGivesUpAtDeadline(t *testing.T) {
	f := newFake(t)
	f.neverReady = true
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := testClient(f).createClip(ctx); err == nil {
		t.Fatal("expected error when clip never becomes ready in time")
	}
}
