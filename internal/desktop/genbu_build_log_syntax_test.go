package desktop

import (
	"math"
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
)

func TestGenbuBuildLogKeywordColors(t *testing.T) {
	type highlight struct {
		text string
		kind code.TokenKind
	}
	for _, test := range []struct {
		line string
		want []highlight
	}{
		{"\t[INFO] BUILD SUCCESS  ", []highlight{{"[INFO]", buildLogInfo}, {"BUILD SUCCESS", buildLogSuccess}}},
		{"[INFO] BUILD FAILURE", []highlight{{"[INFO]", buildLogInfo}, {"BUILD FAILURE", buildLogFailure}}},
		{"[ERROR] 编译失败", []highlight{{"[ERROR]", buildLogFailure}}},
		{"[WARN] check dependencies", []highlight{{"[WARN]", buildLogWarning}}},
		{"[WARNING] check tests", []highlight{{"[WARNING]", buildLogWarning}}},
		{"[INFO] ----", []highlight{{"[INFO]", buildLogInfo}, {"----", buildLogMuted}}},
		{"5e191ac6516f: Pushed", []highlight{{"Pushed", buildLogSuccess}}},
		{"8e1cc684ddff: Layer already exists", []highlight{{"Layer already exists", buildLogMuted}}},
		{"5e191ac6516f: Waiting", []highlight{{"Waiting", buildLogInfo}}},
		{"[INFO] 0 errors", []highlight{{"[INFO]", buildLogInfo}}},
		{"[INFO] Waiting for test results", []highlight{{"[INFO]", buildLogInfo}}},
		{"message about BUILD SUCCESS and [ERROR]", nil},
		{"latest: digest: sha256:abc size: 2414", nil},
		{"", nil},
	} {
		t.Run(test.line, func(t *testing.T) {
			tokens, _ := genbuBuildLogLanguage.Tokenizer.Tokenize(test.line, 0, nil)
			var got []highlight
			start := 0
			for _, token := range tokens {
				if token.End <= start || token.End > len(test.line) {
					t.Fatalf("invalid token boundaries: %+v", tokens)
				}
				if token.Kind != code.TokenText {
					got = append(got, highlight{test.line[start:token.End], token.Kind})
				}
				start = token.End
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("got %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestGenbuBuildLogThemeContrast(t *testing.T) {
	for _, tc := range []struct {
		name string
		app  palette
		ui   *ui.Theme
	}{
		{"light", colors(false), nativeDesktopTheme(false)},
		{"classic white", classicWhitePalette, nativeClassicWhiteTheme()},
		{"dark", colors(true), nativeDesktopTheme(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			theme := genbuBuildLogTheme(tc.app, tc.ui)
			seen := map[s.Color]bool{theme.Text: true}
			for _, kind := range []code.TokenKind{buildLogInfo, buildLogSuccess, buildLogWarning, buildLogFailure, buildLogMuted} {
				color := theme.Tokens[kind].Color
				if seen[color] {
					t.Fatalf("keyword token %d uses the same color as another log category", kind)
				}
				seen[color] = true
				for _, background := range []s.Color{theme.Background, theme.ActiveLine.Over(theme.Background)} {
					a, b := srgbRelativeLuminance(color), srgbRelativeLuminance(background)
					if contrast := (max(a, b) + .05) / (min(a, b) + .05); contrast < 4.5 {
						t.Fatalf("keyword token %d has contrast %.2f", kind, contrast)
					}
				}
			}
		})
	}
}

func srgbRelativeLuminance(color s.Color) float64 {
	linear := func(channel uint8) float64 {
		srgb := float64(channel) / 255
		if srgb <= .04045 {
			return srgb / 12.92
		}
		return math.Pow((srgb+.055)/1.055, 2.4)
	}
	return .2126*linear(color.R) + .7152*linear(color.G) + .0722*linear(color.B)
}
