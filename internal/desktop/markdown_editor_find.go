package desktop

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"silverwing-go/internal/editor"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type markdownEditorFindHighlight struct {
	Range  ui.TextInputRange
	Active bool
}

// markdownEditorFindBlocks mirrors the text each native Markdown field shows.
// It walks document parts and their rows directly; field maps are only used to
// pick up an existing draft for a known, stable key.
func markdownEditorFindBlocks(state *markdownEditorState) []documentFindBlock {
	if state == nil || state.doc == nil {
		return nil
	}
	source := state.doc.Source()
	if state.sourceMode {
		return []documentFindBlock{{key: "source", text: markdownEditorFindNativeText(state, "source", source), lineSize: 20}}
	}

	blocks := make([]documentFindBlock, 0)
	for _, part := range state.doc.Parts() {
		if markdownFoldablePart(part.Kind) && !markdownRawPartExpanded(state, part) {
			continue
		}
		baseLine := strings.Count(source[:clampInt(part.Range.Start, 0, len(source))], "\n")
		baseY := float32(baseLine) * 24
		switch part.Kind {
		case editor.PartRich:
			text := markdownEditorFindRichText(state.richFields[part.ID], part)
			blocks = append(blocks, documentFindBlock{key: markdownRichFieldKey(part.ID), text: text, scrollY: baseY, lineSize: 24})
		case editor.PartTable:
			cells := editor.TableCells(part.Source)
			if state.readOnly || len(cells) == 0 || !markdownEditorFindCanBuildStructuredRichFields(cells) {
				blocks = append(blocks, documentFindBlock{key: fmt.Sprintf("part-%d", part.ID), text: part.Source, scrollY: baseY, lineSize: 20})
				continue
			}
			for _, row := range cells {
				for _, cell := range row {
					key := markdownStructuredTableFieldKey(part.ID, cell.Row, cell.Column)
					text := markdownEditorFindStructuredText(state.structuredRichFields[key], cell.Text)
					blocks = append(blocks, documentFindBlock{key: key, text: text,
						scrollY: baseY + float32(cell.Row)*36, lineSize: 20})
				}
			}
		case editor.PartTasks:
			tasks := editor.TaskItems(part.Source)
			if !state.readOnly && len(tasks) > 0 && markdownNonblankLineCount(part.Source) == len(tasks) &&
				markdownEditorFindCanBuildTaskRichFields(tasks) {
				for _, task := range tasks {
					key := markdownStructuredTaskFieldKey(part.ID, task.Index)
					text := markdownEditorFindStructuredText(state.structuredRichFields[key], task.Text)
					blocks = append(blocks, documentFindBlock{key: key, text: text,
						scrollY: baseY + float32(task.Index)*32, lineSize: 20})
				}
			} else {
				blocks = append(blocks, documentFindBlock{key: fmt.Sprintf("part-%d", part.ID), text: part.Source, scrollY: baseY, lineSize: 20})
			}
		case editor.PartCode, editor.PartMermaid:
			code := part.Source
			if fence := editor.FindFence(part.Source); fence != nil {
				code = fence.Code(part.Source)
			}
			key := fmt.Sprintf("code-%d", part.ID)
			blocks = append(blocks, documentFindBlock{key: key, text: markdownEditorFindNativeText(state, key, code), scrollY: baseY, lineSize: 20})
		default:
			key := fmt.Sprintf("part-%d", part.ID)
			blocks = append(blocks, documentFindBlock{key: key, text: markdownEditorFindNativeText(state, key, part.Source), scrollY: baseY, lineSize: 20})
		}
	}
	return blocks
}

func markdownEditorFindNativeText(state *markdownEditorState, key, source string) string {
	if field := state.nativeFields[key]; field != nil && field.view.Buffer != nil {
		return field.view.Buffer.OriginalText()
	}
	return source
}

func markdownEditorFindRichText(field *markdownRichFieldState, part editor.Part) string {
	if field != nil {
		if field.input != nil {
			return field.input.draftText
		}
		if field.model != nil {
			return field.model.Text()
		}
	}
	model, err := editor.NewRichBlock(part)
	if err == nil {
		return model.Text()
	}
	return part.Source
}

func markdownEditorFindStructuredText(field *markdownStructuredRichFieldState, source string) string {
	if field != nil && field.rich != nil {
		if field.rich.input != nil {
			return field.rich.input.draftText
		}
		if field.rich.model != nil {
			return field.rich.model.Text()
		}
	}
	model, err := editor.NewRichBlock(editor.Part{Kind: editor.PartRich, Source: source})
	if err == nil {
		return model.Text()
	}
	return source
}

func markdownEditorFindCanBuildStructuredRichFields(cells [][]editor.TableCell) bool {
	for _, row := range cells {
		for _, cell := range row {
			if _, err := editor.NewRichBlock(editor.Part{Kind: editor.PartRich, Source: cell.Text}); err != nil {
				return false
			}
		}
	}
	return true
}

func markdownEditorFindCanBuildTaskRichFields(tasks []editor.TaskItem) bool {
	for _, task := range tasks {
		if _, err := editor.NewRichBlock(editor.Part{Kind: editor.PartRich, Source: task.Text}); err != nil {
			return false
		}
	}
	return true
}

func markdownEditorFindHighlights(find *documentFindState, key, text string) []markdownEditorFindHighlight {
	if find == nil || find.query == "" || key == "" || text == "" {
		return nil
	}
	active, hasActive := find.current()
	highlights := make([]markdownEditorFindHighlight, 0)
	for _, hit := range find.hits {
		if hit.block != key || hit.start < 0 || hit.end <= hit.start || hit.end > len(text) ||
			!utf8.RuneStart(text[hit.start]) || hit.end < len(text) && !utf8.RuneStart(text[hit.end]) {
			continue
		}
		highlights = append(highlights, markdownEditorFindHighlight{
			Range:  ui.TextInputRange{Start: ui.UTF16Len(text[:hit.start]), End: ui.UTF16Len(text[:hit.end])},
			Active: hasActive && hit == active,
		})
	}
	return highlights
}

func paintMarkdownEditorFindHighlights(painter *ui.Painter, field *nativeRichTextField, p palette, originX, originY float32) {
	if painter == nil || field == nil || field.layout == nil || len(field.findHighlights) == 0 {
		return
	}
	for _, highlight := range field.findHighlights {
		color := markdownEditorFindHighlightColor(p, highlight.Active)
		for _, rect := range field.layout.SelectionRects(highlight.Range) {
			rect.X += originX
			rect.Y += originY
			painter.Fill(rect, color, 2)
		}
	}
}

func markdownEditorFindHighlightColor(p palette, active bool) style.Color {
	darkText := p.text.R > 140 && p.text.G > 140 && p.text.B > 140
	if darkText {
		if active {
			return style.Hex("#526F9C")
		}
		return style.Hex("#344A67")
	}
	if active {
		return style.Hex("#92AFFF")
	}
	return style.Hex("#C9D7FF")
}
