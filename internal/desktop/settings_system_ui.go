package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/productprofile"
	"silverwing-go/internal/profilelaunch"
)

const silverwingRepositoryURL = productprofile.RepositoryURL

var silverwingReleasesURL = productprofile.ReleasesURL()

var settingsAboutLogoCache struct {
	once   sync.Once
	bitmap *ui.Bitmap
}

func cachedSettingsAboutLogo() *ui.Bitmap {
	settingsAboutLogoCache.once.Do(func() {
		bitmap, err := ui.DecodeBitmap(applicationIcon)
		if err == nil {
			settingsAboutLogoCache.bitmap = bitmap
		}
	})
	return settingsAboutLogoCache.bitmap
}

func settingsSystemCard(theme palette, children func()) {
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(16), style.Gap(20), style.Background(theme.surface), style.BorderWidth(1), style.BorderColor(theme.line), style.Radius(12)).Label("系统设置卡片").Children(children)
}

func settingsSystemAction[V ui.BoolValue](key, iconName, text string, theme palette, disabled V) ui.Element {
	return ui.ButtonBase().Key(key).Style(style.Direction(style.Horizontal), style.Height(34), style.Padding(0, 12), style.Gap(7),
		style.Radius(8), style.BorderWidth(1), style.BorderColor(theme.line), style.Align(style.Center),
		style.Background(theme.surface), style.Hover(style.Background(theme.soft)), style.Disabled(style.Background(theme.soft))).
		Label(text).Disabled(disabled).Children(func() {
		ui.Icon(icons[iconName]).Style(style.Width(17), style.Height(17), style.NoShrink(true), style.TextColor(theme.text), style.Disabled(style.TextColor(theme.muted)))
		label(text, 13, theme.text).Style(style.NoWrap(true), style.Disabled(style.TextColor(theme.muted)))
	})
}

func (state *app) settingsAbout(theme palette) {
	context := ui.Current()
	settingsSystemCard(theme, func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(12), style.Align(style.Center)).Label("SilverWing 产品信息").Children(func() {
			if logo := cachedSettingsAboutLogo(); logo != nil {
				ui.Image(logo).Fit(ui.Contain).Key("about-silverwing-logo").Style(style.Width(48), style.Height(48), style.NoShrink(true)).Label("SilverWing 应用图标")
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				label(productprofile.CLIName, 20, theme.text).Style(style.FontWeight(600), style.Wrap(true))
				label("MyGO 原生桌面", 12, theme.muted).Style(style.Wrap(true))
			})
			ui.Box().Style(style.NoShrink(true), style.Padding(6, 10), style.Background(theme.soft), style.Radius(8)).Label("当前版本 " + domain.CurrentProductVersion).Children(func() {
				label("版本 "+domain.CurrentProductVersion, 10, theme.muted).Style(style.NoWrap(true))
			})
		})
		ui.Divider()
		ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8)).Children(func() {
			label("GitHub", 13, theme.text).Style(style.FontWeight(500))
			label(silverwingRepositoryURL, 11, theme.muted).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable()
			ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(8)).Label("GitHub 仓库操作").Children(func() {
				settingsSystemAction("about-open-GitHub", "launch", "打开仓库", theme, false).OnClick(func() {
					mygo.Shell.OpenExternal(silverwingRepositoryURL)
				})
				settingsSystemAction("about-copy-GitHub", "copy", "复制地址", theme, false).OnClick(func() {
					state.copyTextToClipboard(context, silverwingRepositoryURL, "GitHub 仓库地址已复制")
				})
				settingsSystemAction("about-releases", "launch", "版本发布", theme, false).OnClick(func() {
					mygo.Shell.OpenExternal(silverwingReleasesURL)
				})
			})
		})
		ui.Divider()
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(12)).Children(func() {
			label("配置任务目录、Git 和本地仓库", 13, theme.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true))
			settingsSystemAction("about-first-run", "tasks", "安装引导", theme, false).Style(style.NoShrink(true)).OnClick(state.showFirstRun)
		})
	})
}

func (state *app) settingsAppData(theme palette) {
	context := ui.Current()
	home := func() string {
		state.observeSettingsView()
		return state.snapshot.Home
	}
	disabled := func() bool { return strings.TrimSpace(home()) == "" }
	pickerDisabled := func() bool { return disabled() || state.settingsUnit.state.settingsPickerBusy }
	settingsSystemCard(theme, func() {
		label("应用数据目录", 19, theme.text).Style(style.FontWeight(600), style.Wrap(true))
		ui.Show(disabled, func() {
			label("应用数据目录尚未加载", 11, theme.muted).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true))
		}, func() {
			ui.Text(home).Style(style.FontSize(11), style.TextColor(theme.muted), style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable()
		})
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(8)).Label("应用数据目录操作").Children(func() {
			settingsSystemAction("settings-app-data-open", "folder", "打开目录", theme, disabled).OnClick(func() {
				state.act("system.open", "", "", "", state.snapshot.Home, "", map[string]any{"desktopSystemOpenDirectory": true})
			})
			settingsSystemAction("settings-app-data-copy", "copy", "复制路径", theme, disabled).OnClick(func() {
				state.copyTextToClipboard(context, state.snapshot.Home, "应用数据目录路径已复制")
			})
			settingsSystemAction("settings-app-data-new-instance", "launch", "选择目录并打开新窗口", theme, pickerDisabled).OnClick(func() {
				state.chooseNewProfile(state.snapshot.Home)
			})
			if extension := profilelaunch.ShortcutExtension(); extension != "" {
				shortcutDisabled := func() bool { return pickerDisabled() || state.snapshot.ProfileID == "" }
				settingsSystemAction("settings-app-data-shortcut", "file", "另存为快捷方式", theme, shortcutDisabled).OnClick(func() {
					state.chooseProfileShortcut(state.snapshot.Home, state.snapshot.ProfileID, extension)
				})
			}
		})
	})
}

func (s *app) chooseNewProfile(home string) {
	if s.settingsUnit.state.settingsPickerBusy || s.win == nil {
		return
	}
	s.settingsUnit.state.settingsPickerBusy = true
	win := s.win
	s.refreshDesktop()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: "选择新实例的应用数据目录", DefaultPath: filepath.Dir(home),
			ButtonLabel: "打开新实例", Directory: true, CreateDirectories: true,
		})
		selected := err == nil && len(paths) > 0
		if selected {
			err = profilelaunch.OpenDesktop(home, paths[0])
		}
		s.postDesktop(win, func() {
			s.settingsUnit.state.settingsPickerBusy = false
			if err != nil {
				s.lastError, s.lastMessage = err.Error(), ""
			} else if selected {
				s.lastError, s.lastMessage = "", "已发送新实例启动请求"
			}
		})
	}()
}

func (s *app) chooseProfileShortcut(home, profileID, extension string) {
	name := strings.TrimSuffix(profilelaunch.SuggestedShortcutName(home), extension)
	directory, err := mygo.App.Path(mygo.PathDesktop)
	if err != nil || directory == "" {
		directory = filepath.Dir(home)
	}
	s.chooseSavePath("另存为快捷方式", filepath.Join(directory, name), []mygo.FileFilter{
		{Name: "Silverwing 启动快捷方式", Extensions: []string{extension}},
	}, func(chosen string) {
		path, err := profilelaunch.ShortcutPath(chosen)
		if err != nil {
			s.lastError, s.lastMessage = err.Error(), ""
			return
		}
		occupied, err := profilelaunch.ShortcutOccupant(path)
		if err != nil {
			s.lastError, s.lastMessage = err.Error(), ""
			return
		}
		if occupied == nil {
			s.saveProfileShortcut(home, profileID, path, nil)
			return
		}
		s.showConfirmationDialog("替换启动快捷方式", "所选位置已有同名快捷方式。", path, []confirmationDialogButton{
			{label: "替换", primary: true}, {label: "取消"},
		}, 1, 1, func(choice int) {
			if choice == 0 {
				s.saveProfileShortcut(home, profileID, path, occupied)
			}
		})
	})
}

func (s *app) saveProfileShortcut(home, profileID, path string, confirmed os.FileInfo) {
	if s.settingsUnit.state.settingsPickerBusy || s.win == nil {
		return
	}
	s.settingsUnit.state.settingsPickerBusy = true
	win := s.win
	s.refreshDesktop()
	go func() {
		executable, err := os.Executable()
		if err == nil {
			err = profilelaunch.CreateShortcut(path, profilelaunch.Shortcut{
				Home: home, Executable: executable, ProfileID: profileID,
			}, confirmed)
		}
		s.postDesktop(win, func() {
			s.settingsUnit.state.settingsPickerBusy = false
			if err != nil {
				s.lastError, s.lastMessage = "创建启动快捷方式失败："+err.Error(), ""
				return
			}
			s.lastError, s.lastMessage = "", "已创建启动快捷方式："+path
		})
	}()
}
