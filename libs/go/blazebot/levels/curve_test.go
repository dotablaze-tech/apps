package levels

import (
	"encoding/json"
	"os"
	"testing"
)

type fixtureRow struct {
	Username string   `json:"username"`
	XP       int64    `json:"xp"`
	Level    int      `json:"level"`
	Detailed [3]int64 `json:"detailed_xp"`
}

// The fixture is the live MEE6 leaderboard with member identities replaced, so
// matching it row for row means members keep their level after the move.
func TestCurveMatchesEveryMEE6Row(t *testing.T) {
	raw, err := os.ReadFile("testdata/mee6_leaderboard.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Players []fixtureRow `json:"players"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Players) != 152 {
		t.Fatalf("fixture has %d rows", len(file.Players))
	}
	for _, p := range file.Players {
		level, into, needed := progress(p.XP)
		if level != p.Level || into != p.Detailed[0] || needed != p.Detailed[1] || p.XP != p.Detailed[2] {
			t.Errorf("%s with %d XP: level %d [%d %d], MEE6 level %d %v", p.Username, p.XP, level, into, needed, p.Level, p.Detailed)
		}
	}
}

func TestCurveBoundaries(t *testing.T) {
	for _, c := range []struct {
		xp           int64
		level        int
		into, needed int64
	}{
		{0, 0, 0, 100},
		{99, 0, 99, 100},
		{100, 1, 0, 155},
		{254, 1, 154, 155},
		{255, 2, 0, 220},
		{60986, 28, 4636, 5420},
	} {
		level, into, needed := progress(c.xp)
		if level != c.level || into != c.into || needed != c.needed {
			t.Errorf("progress(%d) = %d, %d, %d; want %d, %d, %d", c.xp, level, into, needed, c.level, c.into, c.needed)
		}
	}
}
