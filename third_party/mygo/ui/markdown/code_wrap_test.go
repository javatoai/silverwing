package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const codeWrapTestLabel = "Wrap lines"

func codeWrapControls(t *testing.T, view *ui.Tester, first, second bool) []ui.AccessInfo {
	t.Helper()
	var controls []ui.AccessInfo
	for _, item := range view.AccessAll() {
		if item.Role == ui.RoleToggleButton && item.Name == codeWrapTestLabel {
			controls = append(controls, item)
		}
	}
	if len(controls) != 2 || controls[0].Checked != first || controls[1].Checked != second {
		t.Fatalf("wrap states want [%v %v], got %+v", first, second, controls)
	}
	return controls
}

func codeWrapCard(t *testing.T, view *ui.Tester, name string) ui.Rect {
	t.Helper()
	box, ok := view.Find(codeLabel(name))
	if !ok {
		t.Fatalf("missing %q code card: %q", name, view.Texts())
	}
	return box
}

func TestCodeWrapControlReflowsOnlyItsReaderCard(t *testing.T) {
	config := "\tREFUND_CONFIRM=1512" + strings.Repeat(" || 2731", 28)
	token := strings.Repeat("Abcdefghij", 25)
	source := "```properties\n" + config + "\n```\n\n```text\n" + token + "\n```"
	var configBody ui.Element
	options := &Options{CodeWrapToggleLabel: codeWrapTestLabel, OnText: func(el ui.Element, _, _ int, spans []ui.Span) {
		if strings.Contains(spanText(spans), "REFUND_CONFIRM") {
			configBody = el
		}
	}}
	view, _ := rvView(t, source, options)
	view.SetLocale("en")
	view.Resize(315, 780)
	controls := codeWrapControls(t, view, false, false)
	initialConfig := codeWrapCard(t, view, "properties")
	initialToken := codeWrapCard(t, view, "text")
	if !configBody.Valid() {
		t.Fatal("missing code runs in the rendered reader")
	}
	before := configBody.LayoutBounds().X
	view.Scroll(ui.Point{X: initialConfig.X + 70, Y: configBody.LayoutBounds().Center().Y}, 120, 0)
	view.Frame()
	if got := configBody.LayoutBounds().X; got >= before {
		t.Fatalf("unwrapped code does not scroll horizontally: X=%v, initially %v", got, before)
	}
	view.ClickAt(controls[0].Bounds.Center())
	controls = codeWrapControls(t, view, true, false)
	if codeWrapCard(t, view, "properties").H <= initialConfig.H || codeWrapCard(t, view, "text").H != initialToken.H {
		t.Fatal("wrapping a configuration line changed the wrong code card")
	}
	if got := configBody.LayoutBounds().X; got != before {
		t.Fatalf("wrapped code retains the horizontal scroll offset: X=%v, want %v", got, before)
	}
	if err := view.Click("Copy code"); err != nil {
		t.Fatal(err)
	}
	if got := view.Clipboard(); got != config+"\n" {
		t.Fatalf("wrapped copy=%q, want original code line", got)
	}
	view.ClickAt(controls[1].Bounds.Center())
	controls = codeWrapControls(t, view, true, true)
	if codeWrapCard(t, view, "text").H <= initialToken.H {
		t.Fatal("wrapping did not reflow the long unbroken token")
	}
	view.ClickAt(controls[0].Bounds.Center())
	codeWrapControls(t, view, false, true)
	if codeWrapCard(t, view, "properties").H != initialConfig.H {
		t.Fatal("turning wrap off did not restore the single-line display")
	}
	newView, _ := rvView(t, source, options)
	codeWrapControls(t, newView, false, false)
}

func TestCodeWrapControlPreservesEditorProjectionAndSource(t *testing.T) {
	line := "SELECT " + strings.Repeat("abcdefg ", 38)
	source := "\ufeffbefore\r\n\r\n```sql\r\n" + line + "\r\n```\r\n\r\n```text\r\nsecond block\r\n```\r\n"
	s, view := liveTester(source, 0, EditorOptions{InPlaceCode: true, Options: &Options{CodeWrapToggleLabel: codeWrapTestLabel}})
	view.SetLocale("en")
	view.Resize(350, 800)
	controls := codeWrapControls(t, view, false, false)
	initial := codeWrapCard(t, view, "sql")
	selection, caret := s.Selection()
	view.ClickAt(controls[0].Bounds.Center())
	codeWrapControls(t, view, true, false)
	if a, b := s.Selection(); a != selection || b != caret || s.Buffer().CanUndo() || s.Buffer().OriginalText() != source {
		t.Fatal("the display toggle changed selection, source, or undo history")
	}
	if codeWrapCard(t, view, "sql").H <= initial.H {
		t.Fatal("wrapping did not reflow the editable code")
	}
	view.Resize(285, 800)
	codeWrapControls(t, view, true, false)
	start := strings.Index(s.source, line)
	from, okFrom := s.caretBounds(start + 2)
	to, okTo := s.caretBounds(start + 67)
	if !okFrom || !okTo || to.Y <= from.Y {
		t.Fatalf("caret geometry did not follow wrapped rows: %+v -> %+v", from, to)
	}
	view.Drag(from.Center(), to.Center())
	view.Command("copy")
	if a, z := s.Selection(); a != start+2 || z != start+67 || view.Clipboard() != line[2:67] {
		t.Fatalf("mouse selection at wrapped character offsets selected %d:%d and copied %q", a, z, view.Clipboard())
	}
	view.ClickAt(from.Center())
	view.Key(0, ui.KeyDown)
	if a, z := s.Selection(); a != z || z <= start+2 || z >= start+len(line) {
		t.Fatalf("Down did not move into the next visual row of the original line: %d:%d", a, z)
	}
	view.Type("9")
	codeWrapControls(t, view, true, false)
	view.Command("undo")
	codeWrapControls(t, view, true, false)
	if s.Buffer().OriginalText() != source {
		t.Fatal("undo could not restore the original source in one step")
	}
	if err := view.Click("Copy code"); err != nil {
		t.Fatal(err)
	}
	if got, want := view.Clipboard(), parser.Parse(normalizedText(source)).Lines(2); got != want {
		t.Fatalf("code copy after wrapping=%q, want %q", got, want)
	}
	if err := s.ReplaceRange(0, 0, "Intro\n\n", s.Buffer().Version()); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	codeWrapControls(t, view, true, false)
	fence := strings.Index(s.source, "```sql")
	end := strings.Index(s.source, "\n\n```text")
	const newFirst = "~~~sql\nreplacement\n~~~"
	if err := s.ReplaceRange(fence, end, newFirst, s.Buffer().Version()); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	codeWrapControls(t, view, false, false)
	if err := view.Focus(codeWrapTestLabel); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeySpace)
	codeWrapControls(t, view, true, false)
	// A fresh document starts in the default mode even at the old path.
	_, newView := liveTester(newFirst+"\n\n```text\nsecond block\n```", 0,
		EditorOptions{InPlaceCode: true, Options: &Options{CodeWrapToggleLabel: codeWrapTestLabel}})
	codeWrapControls(t, newView, false, false)
}
