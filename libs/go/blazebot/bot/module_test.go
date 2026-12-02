package bot_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"libs/go/blazebot/bot"
)

type module struct {
	name string
	init func(*bot.Router, bot.Deps) error
}

func (m module) Name() string                         { return m.name }
func (m module) Init(r *bot.Router, d bot.Deps) error { return m.init(r, d) }

type runner struct {
	module
	run func(context.Context) error
}

func (r runner) Run(ctx context.Context) error { return r.run(ctx) }

func TestInitModulesNamesLoggerAndFailure(t *testing.T) {
	var out bytes.Buffer
	deps := bot.Deps{Log: slog.New(slog.NewTextHandler(&out, nil))}
	boom := errors.New("bad config")
	var later bool

	err := bot.InitModules(router(), deps,
		module{"good", func(_ *bot.Router, d bot.Deps) error { d.Log.Info("hello"); return nil }},
		module{"broken", func(*bot.Router, bot.Deps) error { return boom }},
		module{"later", func(*bot.Router, bot.Deps) error { later = true; return nil }},
	)

	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("err %v", err)
	}
	if later {
		t.Fatal("modules after a failure must not initialise")
	}
	if !strings.Contains(out.String(), "module=good") {
		t.Fatalf("log %q", out.String())
	}
}

func TestStartRunners(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	nop := func(*bot.Router, bot.Deps) error { return nil }
	stopped := make(chan struct{})

	wait := bot.StartRunners(ctx, log,
		module{"passive", nop},
		runner{module{"loop", nop}, func(ctx context.Context) error {
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		}},
		runner{module{"failing", nop}, func(context.Context) error { return errors.New("poll broke") }},
		runner{module{"panicking", nop}, func(context.Context) error { panic("kaboom") }},
	)
	cancel()
	wait()

	select {
	case <-stopped:
	default:
		t.Fatal("wait returned before the loop stopped")
	}
	got := out.String()
	for _, want := range []string{"poll broke", "kaboom"} {
		if !strings.Contains(got, want) {
			t.Errorf("log missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "module=loop") {
		t.Errorf("a cancelled runner is a normal stop: %s", got)
	}
}
