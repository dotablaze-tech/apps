package levels

import (
	"bytes"
	"embed"
	"strings"

	"github.com/bwmarrin/discordgo"
)

//go:embed assets/*.png
var emblems embed.FS

// emblem returns the image for the tier called name and the URL an embed shows
// it by; ok is false when there is none. Each call returns a fresh reader,
// since a send consumes it.
func emblem(name string) (file *discordgo.File, url string, ok bool) {
	filename := "tier-" + strings.ToLower(name) + ".png"
	data, err := emblems.ReadFile("assets/" + filename)
	if err != nil {
		return nil, "", false
	}
	return &discordgo.File{Name: filename, ContentType: "image/png", Reader: bytes.NewReader(data)},
		"attachment://" + filename, true
}

// HasEmblem reports whether announcing the tier called name uploads an image.
func HasEmblem(name string) bool {
	_, _, ok := emblem(name)
	return ok
}
