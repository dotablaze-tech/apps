package live

import (
	"time"

	"libs/go/blazebot/bot"
)

// SetInterval changes how often Run reconciles.
func SetInterval(m bot.Module, d time.Duration) { m.(*module).interval = d }
