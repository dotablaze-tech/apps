package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
)

// Guilds is the declarative per-guild config file:
//
//	{"guilds": {"<guild id>": {"<section>": {...}}}}
//
// Sections stay raw so that only the owning module knows their shape. Guild,
// channel and role IDs are JSON strings throughout: as numbers they lose
// precision in the tooling that renders this file. A nil *Guilds is empty.
type Guilds struct {
	byID map[string]map[string]json.RawMessage
}

// ParseGuilds decodes the guild config file format.
func ParseGuilds(data []byte) (*Guilds, error) {
	var file struct {
		Guilds map[string]map[string]json.RawMessage `json:"guilds"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("guild config: %w", err)
	}
	return &Guilds{byID: file.Guilds}, nil
}

// LoadGuilds reads and parses the guild config file. A missing file returns an
// error matching fs.ErrNotExist.
func LoadGuilds(path string) (*Guilds, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("guild config: %w", err)
	}
	return ParseGuilds(data)
}

// Section decodes the named section of a guild into v. Fields the section
// omits keep the values v already holds, so callers can preset defaults. A
// key v has no field for is an error, so a misspelt setting is reported rather
// than silently left at its default.
//
// ok is false when the guild or section is absent or null, which means the
// module is off for that guild, and also when decoding fails.
func (g *Guilds) Section(guildID, name string, v any) (ok bool, err error) {
	if g == nil {
		return false, nil
	}
	raw := bytes.TrimSpace(g.byID[guildID][name])
	if len(raw) == 0 || string(raw) == "null" {
		return false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return false, fmt.Errorf("guild %s section %q: %w", guildID, name, err)
	}
	return true, nil
}

// IDs returns the configured guild IDs in sorted order.
func (g *Guilds) IDs() []string {
	if g == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(g.byID))
}
