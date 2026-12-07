package desktop

import (
	"errors"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/ui"
)

func markdownRichClipboardCommand(event ui.InputEvent) string {
	if event.Kind == ui.InputCommand {
		return event.Text
	}
	if event.Kind == ui.InputKeyDown && event.Mods == ui.Cmd {
		switch event.Key {
		case ui.KeyC:
			return "copy"
		case ui.KeyX:
			return "cut"
		case ui.KeyV:
			return "paste"
		}
	}
	return ""
}

func (s *app) readMarkdownRichClipboard() (application.RichClipboardContent, error) {
	c := ui.Current()
	if backend, ok := s.backend.(application.RichClipboardBackend); ok {
		content, err := backend.ReadRichClipboard()
		if !errors.Is(err, application.ErrRichClipboardUnsupported) {
			return content, err
		}
	}
	if c == nil {
		return application.RichClipboardContent{}, application.ErrRichClipboardUnsupported
	}
	return application.RichClipboardContent{Text: c.Clipboard().Text()}, nil
}

func (s *app) writeMarkdownRichClipboard(content application.RichClipboardContent) error {
	c := ui.Current()
	if backend, ok := s.backend.(application.RichClipboardBackend); ok {
		err := backend.WriteRichClipboard(content)
		if !errors.Is(err, application.ErrRichClipboardUnsupported) {
			return err
		}
	}
	if c == nil {
		return application.ErrRichClipboardUnsupported
	}
	c.WriteClipboard(content.Text)
	return nil
}
