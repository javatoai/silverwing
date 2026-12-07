package desktop

import (
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

type markdownEditFieldRef struct {
	key            string
	partID         uint64
	value          string
	element        ui.Element
	selectionStart int
	selectionEnd   int
	row            int
	column         int
	tableCell      bool
	rich           *markdownRichFieldState
	native         *codeeditor.State
}
