package levels

// LevelForXP returns the level reached by total XP using the levels curve.
func LevelForXP(total int64) int {
	level, _, _ := progress(total)
	return level
}
