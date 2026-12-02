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

// Server answers /liveness and /readiness.
type Server struct {
	db    atomic.Pointer[Pinger]
	log   *slog.Logger
	ready atomic.Bool
}

// New returns a Server that is not ready until SetDB and OnReady have been
// called. It can serve before then, so a slow database or migration does not
// fail the liveness probe.
func New(log *slog.Logger) *Server {
	return &Server{log: log}
}

// SetDB supplies the database readiness checks, once it is usable.
func (s *Server) SetDB(db Pinger) { s.db.Store(&db) }

// OnReady records that the gateway sent READY. Register it with
// bot.On(router, server.OnReady).
func (s *Server) OnReady(context.Context, *discordgo.Ready) { s.ready.Store(true) }

// Handler returns the probe routes. Liveness is 200 while the process serves;
// readiness is 200 once READY has arrived and while the database answers.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /liveness", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readiness", s.readiness)
	return mux
}

func (s *Server) readiness(w http.ResponseWriter, r *http.Request) {
	if !s.ready.Load() {
		http.Error(w, "discord gateway not ready", http.StatusServiceUnavailable)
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
