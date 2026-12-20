package desktop

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
)

// These editor token kinds carry log-specific colors in the build log theme.
const (
	buildLogInfo    = code.TokenMeta
	buildLogSuccess = code.TokenInserted
	buildLogWarning = code.TokenAttribute
	buildLogFailure = code.TokenInvalid
	buildLogMuted   = code.TokenComment
)

var genbuBuildLogLanguage = &code.Language{
	Name:      "Build log",
	Tokenizer: code.TokenizerFunc(genbuBuildLogTokens),
}

var genbuBuildLogLayerPrefix = regexp.MustCompile(`^[[:xdigit:]]{12}:[ \t]*`)

func genbuBuildLogTokens(line string, _ uint64, tokens []code.Token) ([]code.Token, uint64) {
	remaining := strings.TrimLeft(line, " \t")
	last := 0
	add := func(start, end int, kind code.TokenKind) {
		if start > last {
			tokens = append(tokens, code.Token{End: start, Kind: code.TokenText})
		}
		tokens = append(tokens, code.Token{End: end, Kind: kind})
		last = end
	}

	if strings.HasPrefix(remaining, "[") {
		level, body, found := strings.Cut(remaining, "]")
		if kind := genbuBuildLogLevel(level); found && kind != code.TokenText {
			add(len(line)-len(remaining), len(line)-len(body), kind)
			remaining = strings.TrimLeft(body, " \t")
		}
	}
	if layer := genbuBuildLogLayerPrefix.FindString(remaining); layer != "" {
		remaining = remaining[len(layer):]
	}
	summary := strings.TrimRight(remaining, " \t")
	if kind := genbuBuildLogSummary(summary); kind != code.TokenText {
		start := len(line) - len(remaining)
		add(start, start+len(summary), kind)
	}
	if last != 0 && last < len(line) {
		tokens = append(tokens, code.Token{End: len(line), Kind: code.TokenText})
	}
	return tokens, 0
}

func genbuBuildLogLevel(level string) code.TokenKind {
	switch level {
	case "[INFO":
		return buildLogInfo
	case "[WARN", "[WARNING":
		return buildLogWarning
	case "[ERROR":
		return buildLogFailure
	default:
		return code.TokenText
	}
}

func genbuBuildLogSummary(summary string) code.TokenKind {
	switch summary {
	case "BUILD SUCCESS", "Pushed":
		return buildLogSuccess
	case "BUILD FAILURE":
		return buildLogFailure
	case "Waiting":
		return buildLogInfo
	case "Layer already exists":
		return buildLogMuted
	default:
		if len(summary) >= 4 && strings.Trim(summary, "-=") == "" {
			return buildLogMuted
		}
		return code.TokenText
	}
}

func genbuBuildLogTheme(p palette, native *ui.Theme) *code.Theme {
	theme := textEditorTheme(p)
	theme.Text = native.Resolve(theme.Text)
	theme.Background = native.Resolve(theme.Background)
	theme.ActiveLine = native.Resolve(theme.ActiveLine)
	theme.Tokens[buildLogMuted].Color = native.Resolve(theme.Tokens[buildLogMuted].Color)
	theme.Tokens[buildLogInfo].Color = native.Resolve(p.blue).Mix(native.Resolve(p.muted), .35)
	theme.Tokens[buildLogSuccess].Color = native.Resolve(p.green)
	theme.Tokens[buildLogWarning].Color = native.Resolve(p.amber)
	theme.Tokens[buildLogFailure].Color = native.Resolve(p.danger).Mix(theme.Text, .18)
	return theme
}
