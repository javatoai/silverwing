package desktop

import (
	"fmt"
	"strings"
	"testing"

	"silverwing-go/internal/production"

	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
)

func TestGenbuBuildLogFollowAndReadingPosition(t *testing.T) {
	s, productionView, batch := productionFixture(t)
	batch.Target.GenbuService = "build-service"
	tag := production.Tag{Name: "2.3.44", Commit: batch.ReleaseSHA, Object: "original-tag-object"}
	batch.Tags = []production.Tag{tag}
	s.releaseUnit.state.production.batches[0] = batch
	s.openProductionBuildLog(batch, tag, func() *production.Batch { return s.productionBatch(productionView) })
	d := s.genbuBuildLog
	if d == nil || !d.followTail {
		t.Fatal("build log should follow its last line by default")
	}
	d.loaded, d.text, d.logError = true, genbuBuildLogViewSample(0, 160), ""
	tester := ui.NewTester(func() {
		ui.Current().SetThemes(nativeDesktopTheme(false), nativeDesktopTheme(true))
		s.renderGenbuReadDialogs(desktopPalette)
	}, float32(980), float32(650))
	tester.Frame()
	view := d.preview.view
	if view == nil {
		t.Fatal("build log preview is missing")
	}
	buffer := view.Buffer
	language := buffer.Language()
	if language == nil || language.Name != genbuBuildLogLanguage.Name {
		t.Fatal("the read-only log editor did not identify the build log language")
	}
	if _, background := language.Tokenizer.(code.HighlighterFunc); !background {
		t.Fatal("the read-only log editor did not enable background highlighting")
	}
	lightInfo := view.Theme.Tokens[buildLogInfo].Color
	assertLastLineVisible := func() {
		t.Helper()
		// The synthetic output ends in CRLF, so the final editor row is empty.
		line := buffer.LineCount() - 2
		top, height, visible := view.LineGeometry(line)
		start, end := view.ScrollY(), view.ScrollY()+view.ViewportHeight()
		if !visible || top < start-1 || top+float64(height) > end+1 {
			t.Fatalf("last log line %d at %.1f–%.1f is outside %.1f–%.1f", line, top, top+float64(height), start, end)
		}
	}
	assertLastLineVisible()
	d.text = genbuBuildLogViewSample(0, 180)
	s.publishGenbuReadDialogs()
	tester.Frame()
	assertLastLineVisible()

	logBounds, ok := tester.Find("构建日志内容")
	if !ok {
		t.Fatal("cannot find the log editor")
	}
	logCenterX, logCenterY := logBounds.X+logBounds.W/2, logBounds.Y+logBounds.H/2
	tester.Scroll(ui.Point{X: logCenterX, Y: logCenterY}, 0, -180)
	if d.followTail {
		t.Fatal("scrolling up did not pause following")
	}
	readingY := view.ScrollY()
	d.text = genbuBuildLogViewSample(0, 185)
	s.publishGenbuReadDialogs()
	tester.Frame()
	if view.ScrollY() != readingY {
		t.Fatal("the log update moved the reading position after scrolling up")
	}
	if err := tester.Click("回到最新"); err != nil {
		t.Fatal(err)
	}
	if !d.followTail {
		t.Fatal("returning to the latest line did not resume following")
	}
	assertLastLineVisible()

	tester.ClickAt(ui.Point{X: logBounds.X + logBounds.W - 4, Y: logCenterY})
	if d.followTail {
		t.Fatal("scrolling up using the scrollbar did not pause following")
	}

	const followLabel = "跟随最后一行"
	if err := tester.Click(followLabel); err != nil {
		t.Fatal(err)
	}
	if !d.followTail {
		t.Fatal("checking did not resume following the log tail")
	}
	assertLastLineVisible()
	if err := tester.Click(followLabel); err != nil {
		t.Fatal(err)
	}
	if d.followTail {
		t.Fatal("unchecking did not stop following the log tail")
	}
	if err := tester.Click(followLabel); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("查找"); err != nil {
		t.Fatal(err)
	}
	if d.followTail {
		t.Fatal("opening the finder did not pause following")
	}
	const query = "build step 0075"
	tester.Type(query)
	if !tester.HasText("Find") || view.SelectedText() != query {
		t.Fatalf("find bar did not select %q", query)
	}
	view.SetScrollY(view.LineTop(65) + 3)
	tester.Frame()
	readingLine := buffer.Line(view.LineAt(view.ScrollY()))

	d.text = genbuBuildLogViewSample(7, 187) + "[INFO] BUILD SUCCESS\r\n"
	tester.SetDark(true)
	s.publishGenbuReadDialogs()
	tester.Frame()
	if d.preview.view != view || d.preview.view.Buffer != buffer {
		t.Fatal("refresh discarded the live editor or its buffer")
	}
	if got := buffer.OriginalText(); got != d.text {
		t.Fatal("rolling refresh changed or omitted build output")
	}
	if view.Theme.Tokens[buildLogInfo].Color == lightInfo || view.Theme.Tokens[buildLogSuccess].Color != colors(true).green {
		t.Fatal("build log colors did not update with the theme")
	}
	if got := buffer.Line(view.LineAt(view.ScrollY())); got != readingLine {
		t.Fatalf("rolling refresh moved the reading position from %q to %q", readingLine, got)
	}
	if !tester.HasText("Find") || view.SelectedText() != query {
		t.Fatal("refresh discarded the open finder or its selected match")
	}

	tester.Key(0, ui.KeyEscape)
	if err := tester.Click(followLabel); err != nil {
		t.Fatal(err)
	}
	if !d.followTail {
		t.Fatal("checking did not resume following the log tail")
	}
	assertLastLineVisible()
	tester.ClickAt(ui.Point{X: logCenterX, Y: logCenterY})
	tester.Key(ui.Cmd, ui.KeyF)
	if d.followTail || !tester.HasText("Find") {
		t.Fatal("the find keyboard shortcut did not open the finder and pause following")
	}
	d.text = ""
	s.publishGenbuReadDialogs()
	tester.Frame()
	if tester.HasText("构建日志内容") || !tester.HasText("该 Tag 暂无构建日志。") {
		t.Fatal("an empty refresh retained the previous log in the visible editor")
	}
}

func genbuBuildLogViewSample(start, end int) string {
	var log strings.Builder
	for line := start; line < end; line++ {
		fmt.Fprintf(&log, "[INFO] build step %04d\r\n", line)
	}
	return log.String()
}
