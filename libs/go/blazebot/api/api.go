// Package api serves the container's liveness and readiness probes.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Pinger checks the database; *sql.DB satisfies it.
type Pinger interface {
	PingContext(ctx context.Context) error
}

// maxDown is how long the gateway may stay lost before liveness fails and the
// pod is restarted. discordgo retries on its own with a backoff of up to ten
// minutes, so this leaves room for one full retry.
const maxDown = 15 * time.Minute

// Server answers /liveness and /readiness.
type Server struct {
	db    atomic.Pointer[Pinger]
	log   *slog.Logger
	ready atomic.Bool
	// up reports whether the gateway is connected now. It is read at each probe
	// rather than tracked from events: discordgo runs every handler on its own
	// goroutine, so a Disconnect can be handled after the Ready that followed it.
	up atomic.Pointer[func() bool]
	// lostAt is when a probe first found the gateway down, in Unix nanoseconds,
	// or 0 while it is up.
	lostAt atomic.Int64
	now    func() time.Time
}

// New returns a Server that is not ready until SetDB and OnReady have been
// called. It can serve before then, so a slow database or migration does not
// fail the liveness probe.
func New(log *slog.Logger) *Server {
	return &Server{log: log, now: time.Now}
}

// SetDB supplies the database readiness checks, once it is usable.
func (s *Server) SetDB(db Pinger) { s.db.Store(&db) }

// SetGateway supplies the check of whether the gateway is connected now.
// Without one, the gateway counts as connected from READY on.
func (s *Server) SetGateway(up func() bool) { s.up.Store(&up) }

// OnReady records that the gateway sent READY. Register it with
// bot.On(router, server.OnReady).
func (s *Server) OnReady(context.Context, *discordgo.Ready) { s.ready.Store(true) }

// connected reports whether the gateway is up, and notes when it was found
// down. Before the first READY it is not up, but not lost either.
func (s *Server) connected() bool {
	if !s.ready.Load() {
		return false
	}
	up := s.up.Load()
	if up == nil || (*up)() {
		s.lostAt.Store(0)
		return true
	}
	s.lostAt.CompareAndSwap(0, s.now().UnixNano())
	return false
}

// Handler returns the probe routes. Liveness is 200 while the process serves,
// unless the gateway has been lost for longer than maxDown. Readiness is 200
// while the gateway is connected and the database answers.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /liveness", s.liveness)
	mux.HandleFunc("GET /readiness", s.readiness)
	return mux
}

func (s *Server) liveness(w http.ResponseWriter, _ *http.Request) {
	s.connected()
	if at := s.lostAt.Load(); at != 0 {
		if down := s.now().Sub(time.Unix(0, at)); down > maxDown {
			http.Error(w, "discord gateway lost for "+down.Round(time.Second).String(), http.StatusServiceUnavailable)
			return
		}
	}
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) readiness(w http.ResponseWriter, r *http.Request) {
	if !s.connected() {
		http.Error(w, "discord gateway not connected", http.StatusServiceUnavailable)
		return
	}
	db := s.db.Load()
	if db == nil {
		http.Error(w, "database not ready", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := (*db).PingContext(ctx); err != nil {
		s.log.Warn("readiness: database ping failed", "error", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok\n"))
}

// Serve serves on ln until ctx is cancelled, then shuts down and returns nil.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	shut := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		shut <- srv.Shutdown(timeout)
	})
	defer stop()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-shut
}
