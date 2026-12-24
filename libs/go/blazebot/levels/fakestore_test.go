package levels_test

import (
	"context"
	"sync"
	"time"

	"libs/go/blazebot/levels"
)

type row struct {
	xp, messages int64
	lastAward    time.Time
}

// fakeStore mirrors the SQL store's rules in memory.
type fakeStore struct {
	mu   sync.Mutex
	rows map[[2]string]*row
	err  error
	// names stands in for the imported usernames.
	names   map[string]string
	imports int
}

func newStore() *fakeStore { return &fakeStore{rows: map[[2]string]*row{}, names: map[string]string{}} }

func (s *fakeStore) set(guild, user string, xp int64) {
	s.rows[[2]string{guild, user}] = &row{xp: xp}
}

func (s *fakeStore) setRecent(guild, user string, xp int64, lastAward time.Time) {
	s.rows[[2]string{guild, user}] = &row{xp: xp, lastAward: lastAward}
}

func (s *fakeStore) get(guild, user string) row {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.rows[[2]string{guild, user}]; r != nil {
		return *r
	}
	return row{}
}

func (s *fakeStore) Award(_ context.Context, guild, user string, xp int64, now time.Time, cooldown time.Duration) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, false, s.err
	}
	r := s.rows[[2]string{guild, user}]
	if r == nil {
		r = &row{}
		s.rows[[2]string{guild, user}] = r
	}
	if !r.lastAward.IsZero() && now.Sub(r.lastAward) < cooldown {
		return 0, false, nil
	}
	r.messages++
	r.xp += xp
	r.lastAward = now
	return r.xp, true, nil
}

func (s *fakeStore) Members(_ context.Context, guild string) ([]levels.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	var out []levels.Member
	for k, r := range s.rows {
		if k[0] == guild {
			out = append(out, levels.Member{UserID: k[1], XP: r.xp, Messages: r.messages})
		}
	}
	sortMembers(out)
	return out, nil
}

func (s *fakeStore) AwardedSince(_ context.Context, guild string, since time.Time) ([]levels.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	var out []levels.Member
	for k, r := range s.rows {
		if k[0] == guild && !r.lastAward.Before(since) {
			out = append(out, levels.Member{UserID: k[1], XP: r.xp, Messages: r.messages})
		}
	}
	return out, nil
}

func (s *fakeStore) XP(_ context.Context, guild, user string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	if r := s.rows[[2]string{guild, user}]; r != nil {
		return r.xp, nil
	}
	return 0, nil
}

func (s *fakeStore) Rank(ctx context.Context, guild, user string) (levels.Member, int, bool, error) {
	all, err := s.Members(ctx, guild)
	if err != nil {
		return levels.Member{}, 0, false, err
	}
	for i, m := range all {
		if m.UserID == user {
			return m, i + 1, true, nil
		}
	}
	return levels.Member{}, 0, false, nil
}

func (s *fakeStore) Page(ctx context.Context, guild string, offset, limit int) ([]levels.Member, int, error) {
	all, err := s.Members(ctx, guild)
	if err != nil {
		return nil, 0, err
	}
	page := all[min(offset, len(all)):min(offset+limit, len(all))]
	for i := range page {
		page[i].Username = s.names[page[i].UserID]
	}
	return page, len(all), nil
}
