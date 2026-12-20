package desktop

import (
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"
)

const (
	dwmCaptionColor = 35
	dwmTextColor    = 36
	dwmColorDefault = 0xffffffff
)

var dwmSetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")

func updateDesktopWindowCaption(window *mygo.Window, theme *ui.Theme) {
	if window == nil || window.IsDestroyed() {
		return
	}
	handle := window.NativeHandle()
	if handle == 0 || dwmSetWindowAttribute.Find() != nil {
		return
	}
	background, text := uint32(dwmColorDefault), uint32(dwmColorDefault)
	if !theme.Dark && theme.Background != classicWhitePalette.bg {
		background, text = windowsColorRef(theme.Resolve(theme.Background)), windowsColorRef(theme.Resolve(theme.Text))
	}
	// Builds before Windows 11 do not support caption and text color attributes.
	dwmSetWindowAttribute.Call(handle, dwmCaptionColor, uintptr(unsafe.Pointer(&background)), unsafe.Sizeof(background))
	dwmSetWindowAttribute.Call(handle, dwmTextColor, uintptr(unsafe.Pointer(&text)), unsafe.Sizeof(text))
}

func windowsColorRef(color style.Color) uint32 {
	return uint32(color.R) | uint32(color.G)<<8 | uint32(color.B)<<16
}
