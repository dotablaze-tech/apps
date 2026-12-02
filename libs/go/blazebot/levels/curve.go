// Package levels awards XP for messages, hands out tier roles and carries the
// MEE6 leaderboard over.
package levels

// step is the XP needed to go from level to level+1 on MEE6's curve.
func step(level int) int64 {
	l := int64(level)
	return 5*l*l + 50*l + 100
}

// progress splits total XP into the level reached, the XP gathered towards the
// next one and the XP that next level takes.
func progress(total int64) (level int, into, needed int64) {
	into = total
	for into >= step(level) {
		into -= step(level)
		level++
	}
	return level, into, step(level)
}
