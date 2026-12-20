package desktop

import (
	s "github.com/egoist/mygo/style"
	"math"
)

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
