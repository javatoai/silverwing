package desktop

import "silverwing-go/internal/application"

type textClipboard interface {
	WriteClipboard(string)
}

func (s *app) copyTextToClipboard(clipboard textClipboard, text, message string) bool {
	defer s.refreshDesktop()
	if backend, ok := s.backend.(application.RichClipboardBackend); ok {
		if err := backend.WriteRichClipboard(application.RichClipboardContent{Text: text}); err != nil {
			s.lastMessage = ""
			s.lastError = "复制失败：" + err.Error()
			return false
		}
	} else {
		clipboard.WriteClipboard(text)
	}
	s.lastMessage = message
	s.lastError = ""
	return true
}

func (s *app) clipboardTextWriter(clipboard textClipboard) func(string) {
	return func(text string) { s.copyTextToClipboard(clipboard, text, "") }
}
