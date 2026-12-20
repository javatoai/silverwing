package desktop

import (
	"context"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	code "github.com/egoist/mygo/ui/editor"
)

func TestTextEditorUsesClassicWhiteColors(t *testing.T) {
	native := nativeClassicWhiteTheme()
	theme := textEditorTheme(classicWhitePalette)
	if bg := native.Resolve(theme.Background); bg != s.Hex("#fcfcfd") {
		t.Errorf("editor background = %v; want the original near-white background", bg)
	}
	if keyword := native.Resolve(theme.Tokens[code.TokenKeyword].Color); keyword != s.Hex("#7c3bd6") {
		t.Errorf("editor keyword = %v; want the original purple", keyword)
	}
	if added := native.Resolve(theme.Added); added != s.Hex("#24744d") {
		t.Errorf("editor added line = %v; want the original green", added)
	}
}

func TestTextEditorJSONProductionCommandsAndProjection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	commands, err := checkJSONSourceCommands(ctx)
	if err != nil {
		t.Fatalf("source commands: %v; %v", err, commands.Observations)
	}
	t.Logf("source commands: %d checks", len(commands.Checks))
	folds, err := checkJSONInlineFold(ctx)
	if err != nil {
		t.Fatalf("inline folding: %v; %v", err, folds.Observations)
	}
	t.Logf("inline folding: %d checks", len(folds.Checks))
	search, err := checkJSONSearchGutter(ctx)
	if err != nil {
		t.Fatalf("search/gutter: %v; %v", err, search.Failures)
	}
	t.Logf("search/gutter: %d checks", len(search.Checks))
}
