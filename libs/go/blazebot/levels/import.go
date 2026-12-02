package levels

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// ImportStore is what an import reads and writes.
type ImportStore interface {
	Members(ctx context.Context, guildID string) ([]Member, error)
	// Import records players as guildID's snapshot and sets their XP and
	// message counts to match, all or nothing. Unless allowDecrease, it fails
	// with ErrWouldDecrease if either number would go down for anyone.
	Import(ctx context.Context, guildID string, players []Player, at time.Time, allowDecrease bool) error
}

// ErrWouldDecrease means an import would lower a member's XP or message count,
// typically undoing what they earned since an earlier import.
var ErrWouldDecrease = errors.New("import would lower XP or message counts")

// ImportRequest says which MEE6 leaderboard to copy into which guild. The two
// differ when rehearsing in a test server.
type ImportRequest struct {
	Source string
	Target string
	DryRun bool
	// AllowDecrease lets MEE6 overwrite higher XP or message counts.
	AllowDecrease bool
}

// Import copies a leaderboard into the store, writing what it changes to out.
// MEE6 wins over any XP already held, though lowering it needs AllowDecrease;
// members it does not list are left alone.
// After writing it fetches the leaderboard again and fails if any row differs.
func Import(ctx context.Context, source Leaderboard, store ImportStore, req ImportRequest, now time.Time, out io.Writer) error {
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format+"\n", args...) }

	players, err := source.Players(ctx, req.Source)
	if err != nil {
		return err
	}
	if len(players) == 0 {
		return errors.New("MEE6 returned no players; check the source guild ID")
	}
	held, err := held(ctx, store, req.Target)
	if err != nil {
		return err
	}

	var added, unchanged int
	var changed, decreases []string
	for _, p := range players {
		m, ok := held[p.ID]
		switch {
		case !ok:
			added++
		case m.XP == p.XP && m.Messages == p.Messages:
			unchanged++
		default:
			line := fmt.Sprintf("%s %s: xp %d -> %d, messages %d -> %d",
				p.ID, p.Username, m.XP, p.XP, m.Messages, p.Messages)
			changed = append(changed, "changed "+line)
			if p.XP < m.XP || p.Messages < m.Messages {
				decreases = append(decreases, "decrease "+line)
			}
		}
	}
	say("MEE6 %s -> guild %s: %d players", req.Source, req.Target, len(players))
	say("added %d, changed %d, unchanged %d, decreases %d", added, len(changed), unchanged, len(decreases))
	for _, line := range append(changed, decreases...) {
		say("%s", line)
	}
	refused := len(decreases) > 0 && !req.AllowDecrease
	if req.DryRun {
		if refused {
			say("a real run would refuse these decreases without --allow-decrease")
		}
		say("dry run: nothing written")
		return nil
	}
	if refused {
		return fmt.Errorf("%w: %d rows, nothing written; --allow-decrease overwrites them", ErrWouldDecrease, len(decreases))
	}
	if err := store.Import(ctx, req.Target, players, now, req.AllowDecrease); err != nil {
		return err
	}
	say("imported %d players", len(players))

	if err := verify(ctx, source, store, req, say); err != nil {
		return fmt.Errorf("the import was written, but verification failed: %w", err)
	}
	return nil
}

func verify(ctx context.Context, source Leaderboard, store ImportStore, req ImportRequest, say func(string, ...any)) error {
	fresh, err := source.Players(ctx, req.Source)
	if err != nil {
		return err
	}
	held, err := held(ctx, store, req.Target)
	if err != nil {
		return err
	}
	var differs []string
	for _, p := range fresh {
		m, ok := held[p.ID]
		switch {
		case !ok:
			differs = append(differs, fmt.Sprintf("differs %s %s: not imported; MEE6 xp %d, messages %d",
				p.ID, p.Username, p.XP, p.Messages))
		case m.XP != p.XP || m.Messages != p.Messages:
			differs = append(differs, fmt.Sprintf("differs %s %s: xp %d, messages %d; MEE6 xp %d, messages %d",
				p.ID, p.Username, m.XP, m.Messages, p.XP, p.Messages))
		}
	}
	say("verification: %d rows differ from MEE6", len(differs))
	for _, line := range differs {
		say("%s", line)
	}
	if len(differs) > 0 {
		return fmt.Errorf("%d rows differ from MEE6; members chatting meanwhile can cause this, so check them before running again", len(differs))
	}
	return nil
}

func held(ctx context.Context, store ImportStore, guildID string) (map[string]Member, error) {
	members, err := store.Members(ctx, guildID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Member, len(members))
	for _, m := range members {
		out[m.UserID] = m
	}
	return out, nil
}
