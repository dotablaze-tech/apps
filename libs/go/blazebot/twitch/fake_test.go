package twitch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"
)

// fakeTwitch serves the token endpoint and the two Helix endpoints.
type fakeTwitch struct {
	srv *httptest.Server

	mu   sync.Mutex
	live map[string]stream
	// users overrides the profile otherwise made up for any login.
	users         map[string]user
	unknown       map[string]bool
	expiresIn     int
	tokenStatus   int
	streamsStatus int
	usersStatus   int
	// rejected tokens get 401 from Helix.
	rejected    map[string]bool
	rejectAll   bool
	tokens      int
	tokenForms  []url.Values
	tokenURLs   []string
	streamCalls []url.Values
	userCalls   []url.Values
	auth        []string
	clientIDs   []string
	// onStreams, when set, is called after each streams request.
	onStreams func()
}

func newFakeTwitch(t *testing.T) *fakeTwitch {
	t.Helper()
	f := &fakeTwitch{
		live:      map[string]stream{},
		users:     map[string]user{},
		unknown:   map[string]bool{},
		rejected:  map[string]bool{},
		expiresIn: 3600,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/token", f.serveToken)
	mux.HandleFunc("GET /helix/streams", f.serveStreams)
	mux.HandleFunc("GET /helix/users", f.serveUsers)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTwitch) tokenURL() string { return f.srv.URL + "/oauth2/token" }
func (f *fakeTwitch) apiURL() string   { return f.srv.URL + "/helix" }

func (f *fakeTwitch) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// goLive makes login live with the given stream ID.
func (f *fakeTwitch) goLive(login, name, id string) {
	f.set(func() {
		f.live[login] = stream{
			ID:           id,
			UserLogin:    login,
			UserName:     name,
			GameName:     "Fortnite",
			Title:        "Fortnite Treasure Hours | !discord !socials !tc26",
			ViewerCount:  7,
			StartedAt:    time.Date(2026, 11, 29, 8, 38, 0, 0, time.UTC),
			ThumbnailURL: "https://static-cdn.jtvnw.net/previews-ttv/live_user_" + login + "-{width}x{height}.jpg",
		}
	})
}

func (f *fakeTwitch) goOffline(login string) { f.set(func() { delete(f.live, login) }) }

func (f *fakeTwitch) serveToken(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = r.ParseForm()
	f.tokenForms = append(f.tokenForms, r.PostForm)
	f.tokenURLs = append(f.tokenURLs, r.URL.String())
	if f.tokenStatus != 0 {
		http.Error(w, `{"message":"invalid client"}`, f.tokenStatus)
		return
	}
	f.tokens++
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": "token-" + strconv.Itoa(f.tokens),
		"expires_in":   f.expiresIn,
		"token_type":   "bearer",
	})
}

func (f *fakeTwitch) authorised(w http.ResponseWriter, r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	f.auth = append(f.auth, auth)
	f.clientIDs = append(f.clientIDs, r.Header.Get("Client-Id"))
	if f.rejectAll || f.rejected[auth] {
		http.Error(w, `{"message":"invalid token"}`, http.StatusUnauthorized)
		return false
	}
	return true
}

func (f *fakeTwitch) serveStreams(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onStreams != nil {
		defer f.onStreams()
	}
	f.streamCalls = append(f.streamCalls, r.URL.Query())
	if !f.authorised(w, r) {
		return
	}
	if f.streamsStatus != 0 {
		w.WriteHeader(f.streamsStatus)
		return
	}
	data := []stream{}
	for _, login := range r.URL.Query()["user_login"] {
		if s, ok := f.live[login]; ok {
			data = append(data, s)
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func (f *fakeTwitch) serveUsers(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userCalls = append(f.userCalls, r.URL.Query())
	if !f.authorised(w, r) {
		return
	}
	if f.usersStatus != 0 {
		w.WriteHeader(f.usersStatus)
		return
	}
	login := r.URL.Query().Get("login")
	data := []user{}
	if !f.unknown[login] {
		u, ok := f.users[login]
		if !ok {
			u = user{DisplayName: login}
		}
		if u.ID == "" {
			u.ID = "id-" + login
		}
		data = append(data, u)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}
