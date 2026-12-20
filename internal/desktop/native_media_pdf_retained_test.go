package desktop

import (
	"math"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/media"
)

func TestRetainedPDFJumpAndZoomKeepPageAnchor(t *testing.T) {
	m := &nativeMediaState{kind: "pdf", zoom: 100, pageInput: "1", pdfInfo: media.DocumentInfo{PageCount: 12}}
	s := &app{materialsUnit: materialsController{state: materialsState{nativeMedia: m}}}
	view := ui.NewTester(func() {
		p := setTheme(false)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s.renderNativeMediaControls(p)
			s.renderNativeMedia(p, ui.Rect{})
		})
	}, 960, 720)
	if err := view.Click("下一页"); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		view.Frame()
	}
	if first, _ := m.visiblePDFPages(); first != 1 || !view.HasText("第 2 / 12 页") {
		t.Fatalf("next button did not land on page two: visible=%d", first)
	}
	s.navigatePDFPage(m, 7)
	for range 12 {
		view.Frame()
	}
	if first, last := m.visiblePDFPages(); first != 7 || last < first || m.pdfRestoreAnchor ||
		!view.HasText("第 8 / 12 页") {
		t.Fatalf("jump did not land on page eight: visible=%d..%d restore=%t", first, last, m.pdfRestoreAnchor)
	}
	s.setPDFPageTarget(m, 7)
	m.pdfRestoreOffset = 120
	m.publish()
	for range 12 {
		view.Frame()
	}
	if inset := m.pdfPageInset(7, pdfPageDisplayWidth(m.viewerWidth, m.zoom)); math.Abs(float64(inset)-120) > 3 {
		t.Fatalf("page offset was not restored: %.1f, want 120", inset)
	}
	s.changePDFZoom(m, 125)
	for range 12 {
		view.Frame()
	}
	if first, last := m.visiblePDFPages(); first != 7 || last < first || m.zoom != 125 || m.pdfRestoreAnchor ||
		!view.HasText("125%") {
		t.Fatalf("zoom lost page eight: visible=%d..%d zoom=%d restore=%t", first, last, m.zoom, m.pdfRestoreAnchor)
	}
	if inset := m.pdfPageInset(7, pdfPageDisplayWidth(m.viewerWidth, m.zoom)); math.Abs(float64(inset)-150) > 3 {
		t.Fatalf("zoom lost the offset within page eight: %.1f, want 150", inset)
	}
}

func TestRetainedPDFSelectionAcrossPagesHandlesEditCopy(t *testing.T) {
	glyphs := []media.Glyph{
		{Start: 0, End: 1, Left: .1, Top: .2, Right: .3, Bottom: .4},
		{Start: 1, End: 2, Left: .4, Top: .2, Right: .6, Bottom: .4},
	}
	m := &nativeMediaState{
		pdfPageElements: make(map[int]ui.Element),
		textIndex: &media.TextIndex{Pages: []media.TextPage{
			{Text: "甲乙", Glyphs: glyphs},
			{Text: "丙丁", Glyphs: glyphs},
		}},
	}
	s := &app{}
	view := ui.NewTester(func() {
		window := ui.Current()
		ui.Column().Style(style.Gap(12)).Children(func() {
			for i, label := range []string{"第一页", "第二页"} {
				page := ui.Box().Label(label).Style(style.Width(180), style.Height(100))
				m.pdfPageElements[i] = page
				s.bindPDFPageSelection(page, m, i, window)
			}
		})
	}, 500, 300)
	start, first := view.Find("第一页")
	finish, second := view.Find("第二页")
	if !first || !second {
		t.Fatal("missing selectable pages")
	}
	view.Drag(ui.Point{X: start.X + start.W*.2, Y: start.Y + start.H*.3},
		ui.Point{X: finish.X + finish.W*.5, Y: finish.Y + finish.H*.3})
	if !view.Command("copy") || view.Clipboard() != "甲乙\n丙丁" {
		t.Fatalf("native copy of the cross-page selection produced %q", view.Clipboard())
	}
}
