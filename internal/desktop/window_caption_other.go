//go:build !windows

package desktop

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func updateDesktopWindowCaption(*mygo.Window, *ui.Theme) {}
