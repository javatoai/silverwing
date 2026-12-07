package markdown

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCodeChunkOnTextOffsetsPreserveUnicodeCRLFAndStreaming(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrap_%v", wrap), func(t *testing.T) {
			source := ui.NewSignal("")
			type observation struct {
				el     ui.Element
				offset int
				text   string
			}
			seen := make(map[uint64]observation)
			options := &Options{WrapCode: wrap, OnText: func(el ui.Element, block, offset int, spans []ui.Span) {
				seen[el.ID()] = observation{el, offset, spansText(spans)}
			}}
			tester := ui.NewTester(func() { View(source, options) }, 650, 3000)
			for _, phase := range []struct {
				count   int
				changed bool
			}{{65, false}, {97, false}, {97, true}, {33, true}, {32, false}, {1, false}} {
				lines := make([]string, phase.count)
				for i := range lines {
					lines[i] = fmt.Sprintf("line%03d😀中", i)
				}
				if phase.changed {
					lines[0] += " earlier🪴"
				}
				source.Set("```text\r\n" + strings.Join(lines, "\r\n") + "\r\n```\r\n")
				tester.Frame()

				code := strings.Join(lines, "\n")
				current := make(map[int]string)
				for id, sample := range seen {
					if sample.el.Valid() {
						current[sample.offset] = sample.text
					} else {
						delete(seen, id)
					}
				}
				if len(current) != (len(lines)+chunkLines-1)/chunkLines {
					t.Fatalf("OnText delivered %d chunks for %d lines", len(current), len(lines))
				}
				next := 0
				for first := 0; first < len(lines); first += chunkLines {
					want := strings.Join(lines[first:min(first+chunkLines, len(lines))], "\n")
					if got := current[next]; got != want {
						t.Fatalf("OnText chunk at byte %d = %q, want %q in %q", next, got, want, code)
					}
					next += len(want) + 1
				}
			}
		})
	}
}
