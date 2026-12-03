package levels

import (
	"cmp"
	"context"
	"slices"

	"github.com/bwmarrin/discordgo"
)

// earned returns the tiers reached at level, lowest first.
func earned(tiers []tier, level int) []tier {
	var out []tier
	for _, t := range tiers {
		if t.RoleID != "" && t.Level <= level {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b tier) int { return cmp.Compare(a.Level, b.Level) })
	return out
}

// topTier returns the highest tier reached at level.
func topTier(tiers []tier, level int) (tier, bool) {
	reached := earned(tiers, level)
	if len(reached) == 0 {
		return tier{}, false
	}
	return reached[len(reached)-1], true
}

// tierChanges returns the roles to grant and to take from a member holding
// held. Only configured tiers below the highest earned one are ever taken, so
// a role granted by hand above someone's level stays.
func tierChanges(tiers []tier, stack bool, level int, held []string) (add, remove []string) {
	reached := earned(tiers, level)
	if len(reached) == 0 {
		return nil, nil
	}
	top := reached[len(reached)-1].Level
	var want []string
	for _, t := range reached {
		if stack || t.Level == top {
			want = append(want, t.RoleID)
		}
	}
	for _, id := range want {
		if !slices.Contains(held, id) {
			add = append(add, id)
		}
	}
	for _, t := range reached {
		if !slices.Contains(want, t.RoleID) && slices.Contains(held, t.RoleID) {
			remove = append(remove, t.RoleID)
		}
	}
	return add, remove
}

func (m *module) applyTiers(ctx context.Context, cfg settings, guildID, userID string, level int, held []string) {
	add, remove := tierChanges(cfg.Tiers, cfg.StackTiers, level, held)
	if len(add) == 0 && len(remove) == 0 {
		return
	}
	log := m.d.Log.With("guild", guildID, "user", userID, "level", level)
	if cfg.Shadow {
		log.Info("shadow: tier roles not changed", "add", add, "remove", remove)
		return
	}
	for _, id := range add {
		if err := m.d.Discord.GuildMemberRoleAdd(guildID, userID, id, discordgo.WithContext(ctx)); err != nil {
			// Taking the old tier now would leave the member with none.
			log.Error("add tier role", "role", id, "error", err)
			return
		}
	}
	for _, id := range remove {
		if err := m.d.Discord.GuildMemberRoleRemove(guildID, userID, id, discordgo.WithContext(ctx)); err != nil {
			log.Error("remove tier role", "role", id, "error", err)
		}
	}
}
