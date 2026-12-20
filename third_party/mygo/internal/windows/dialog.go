//go:build windows && (amd64 || arm64)

package windows

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo/internal/platform"
)

type dialogs struct{ b *Backend }

var (
	clsidFileOpenDialog = guid("dc1c5a9c-e88a-4dde-a5a1-60f82a20aef7")
	iidIFileOpenDialog  = guid("d57c7288-d4ad-4768-be02-9d969532d960")
	clsidFileSaveDialog = guid("c0b4e2f3-ba21-4773-8dba-335ec946eb8b")
	iidIFileSaveDialog  = guid("84bccd23-5fde-4cdb-aea4-af64b83d78ab")
	iidIShellItem       = guid("43826d1e-e718-42ee-bc55-a1e261c37bfe")

	iidIFileDialogEvents = guid("973510db-7d7f-452b-8975-74a85828d354")
	iidIOleWindow        = guid("00000114-0000-0000-c000-000000000046")
	clsidShellLibrary    = guid("d9b3211d-e57f-4426-aaef-30a806add397")
	iidIShellLibrary     = guid("11a66efa-382e-451a-9234-1e0e12ef3085")
)

// IFileDialog (IModalWindow) and IFileOpenDialog vtable indices.
const (
	fdShow             = 3
	fdSetFileTypes     = 4
	fdAdvise           = 7
	fdUnadvise         = 8
	fdSetOptions       = 9
	fdGetOptions       = 10
	fdSetFolder        = 12
	fdSetFileName      = 15
	fdSetTitle         = 17
	fdSetOkButtonLabel = 18
	fdSetFileNameLabel = 19
	fdGetResult        = 20
	fodGetResults      = 27

	siGetDisplayName = 5
	siGetAttributes  = 6
	siaGetCount      = 7
	siaGetItemAt     = 8

	oleWindowGetWindow     = 3 // IOleWindow::GetWindow
	slLoadLibraryFromItem  = 3 // IShellLibrary::LoadLibraryFromItem
	slGetDefaultSaveFolder = 9 // IShellLibrary::GetDefaultSaveFolder
	stgmRead               = 0
	dsftDetect             = 1

	fosOverwritePrompt  = 0x2
	fosPickFolders      = 0x20
	fosForceFileSystem  = 0x40
	fosAllowMultiselect = 0x200
	fosPathMustExist    = 0x800
	fosFileMustExist    = 0x1000
	fosForceShowHidden  = 0x10000000

	sigdnFileSysPath   = 0x80058000
	sfgaoFileSystem    = 0x40000000
	fileDialogCanceled = 0x800704c7
)

func ownerOf(pw platform.Window) uintptr {
	if w, ok := pw.(*window); ok && w != nil && !w.closed {
		return w.hwnd
	}
	return 0
}

func (d dialogs) ShowOpenDialog(parent platform.Window, o *platform.OpenDialogOptions, cb func([]string, error)) {
	dlg, err := createFileDialog(&clsidFileOpenDialog, &iidIFileOpenDialog)
	if err != nil {
		cb(nil, err)
		return
	}
	defer release(dlg)
	current, err := dialogOptions(dlg)
	if err != nil {
		cb(nil, err)
		return
	}
	if err := setupFileDialog(dlg, openDialogOptions(current, o), o.Title, o.ButtonLabel, "", o.DefaultPath, o.Filters); err != nil {
		cb(nil, err)
		return
	}
	unadvise := func() {}
	if o.OpenDirectories {
		unadvise = d.checkFolders(dlg)
	}
	hr := comCall(dlg, fdShow, ownerOf(parent))
	unadvise()
	if accepted, err := fileDialogShowResult(hr); !accepted {
		cb(nil, err)
		return
	}
	paths, err := chosenPaths(dlg)
	cb(fileSystemPaths(paths), err)
}

// chosenPaths returns the paths of the items chosen in an open dialog, ""
// for those that have none, as This PC; a library, as Documents, has the
// path of the folder it saves to. It works once the dialog closed and
// during OnFileOk.
func chosenPaths(dlg uintptr) ([]string, error) {
	var items uintptr
	if hr := comCall(dlg, fodGetResults, uintptr(unsafe.Pointer(&items))); failed(hr) {
		return nil, hresultError("IFileOpenDialog.GetResults", hr)
	}
	if items == 0 {
		return nil, hresultError("IFileOpenDialog.GetResults returned no items", ePointer)
	}
	defer release(items)
	var n uint32
	if hr := comCall(items, siaGetCount, uintptr(unsafe.Pointer(&n))); failed(hr) {
		return nil, hresultError("IShellItemArray.GetCount", hr)
	}
	var paths []string
	for i := uint32(0); i < n; i++ {
		var item uintptr
		if hr := comCall(items, siaGetItemAt, uintptr(i), uintptr(unsafe.Pointer(&item))); failed(hr) {
			return nil, hresultError("IShellItemArray.GetItemAt", hr)
		}
		if item == 0 {
			return nil, hresultError("IShellItemArray.GetItemAt returned no item", ePointer)
		}
		path, err := chosenItemPath(item)
		release(item)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func chosenItemPath(item uintptr) (string, error) {
	path, err := readItemPath(item)
	if err == nil {
		return path, nil
	}
	if path := libraryFolder(item); path != "" {
		return path, nil
	}
	// A virtual item such as This PC has no path. Let the folder picker
	// refuse it, while surfacing read errors for actual filesystem items.
	var attributes uint32
	if hr := comCall(item, siGetAttributes, sfgaoFileSystem, uintptr(unsafe.Pointer(&attributes))); !failed(hr) && attributes&sfgaoFileSystem == 0 {
		return "", nil
	}
	return "", err
}

// libraryFolder returns the path of the folder a library saves to, "" when
// item is not a library or that folder has no path.
func libraryFolder(item uintptr) string {
	lib, err := coCreate(clsidShellLibrary, iidIShellLibrary)
	if err != nil {
		return ""
	}
	defer release(lib)
	if failed(comCall(lib, slLoadLibraryFromItem, item, stgmRead)) {
		return ""
	}
	var folder uintptr
	if failed(comCall(lib, slGetDefaultSaveFolder, dsftDetect, uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&folder)))) || folder == 0 {
		return ""
	}
	defer release(folder)
	return itemPath(folder)
}

// refused reports whether a folder picker refuses the chosen paths
// (chosenPaths): those of items that are not folders of the file system,
// "", which it would close on without FOS_FORCEFILESYSTEM.
func refused(paths []string) bool { return slices.Contains(paths, "") }

// A folderCheck is the IFileDialogEvents of a folder picker. The picker
// leaves out FOS_FORCEFILESYSTEM (openDialogOptions), with which Windows
// refuses items that are not folders of the file system, as This PC, and
// stays open: the check refuses them instead, in OnFileOk, and says why
// in a message the picker owns. Its callbacks are created once, as for
// drop targets, and it stays in folderChecks until its last release.
// Main thread only.
type folderCheck struct {
	vtbl *[10]uintptr
	refs int32
	b    *Backend
	dlg  uintptr // the IFileOpenDialog, which holds the check while advised
}

var (
	folderCheckOnce sync.Once
	folderCheckVtbl [10]uintptr
	folderChecks    = map[uintptr]*folderCheck{}
)

func initFolderCheck() {
	ok := syscall.NewCallback(func(this, a, b uintptr) uintptr { return sOK })
	notImpl := syscall.NewCallback(func(this, a, b, c uintptr) uintptr { return eNotImpl })
	folderCheckVtbl = [10]uintptr{
		syscall.NewCallback(func(this, riid, out uintptr) uintptr {
			if iid := *(*GUID)(native(riid)); iid != iidIUnknown && iid != iidIFileDialogEvents {
				*(*uintptr)(native(out)) = 0
				return eNoInterface
			}
			*(*uintptr)(native(out)) = this
			folderChecks[this].refs++
			return sOK
		}),
		syscall.NewCallback(func(this uintptr) uintptr {
			c := folderChecks[this]
			c.refs++
			return uintptr(c.refs)
		}),
		syscall.NewCallback(func(this uintptr) uintptr {
			c := folderChecks[this]
			if c.refs--; c.refs == 0 {
				delete(folderChecks, this)
			}
			return uintptr(c.refs)
		}),
		// OnFileOk(dialog)
		syscall.NewCallback(func(this, dlg uintptr) uintptr { return folderChecks[this].fileOk(dlg) }),
		ok,      // OnFolderChanging(dialog, folder)
		ok,      // OnFolderChange(dialog)
		ok,      // OnSelectionChange(dialog)
		notImpl, // OnShareViolation(dialog, item, response): the default response
		ok,      // OnTypeChange(dialog)
		notImpl, // OnOverwrite(dialog, item, response): the default response
	}
}

// checkFolders makes the folder picker dlg refuse items that are not
// folders of the file system (folderCheck), and returns the function that
// stops it, to call once Show returned.
func (d dialogs) checkFolders(dlg uintptr) (unadvise func()) {
	folderCheckOnce.Do(initFolderCheck)
	c := &folderCheck{vtbl: &folderCheckVtbl, refs: 1, b: d.b, dlg: dlg}
	p := uintptr(unsafe.Pointer(c))
	folderChecks[p] = c
	defer release(p) // the dialog holds its own reference while advised
	var cookie uint32
	if failed(comCall(dlg, fdAdvise, p, uintptr(unsafe.Pointer(&cookie)))) {
		return func() {}
	}
	return func() { comCall(dlg, fdUnadvise, uintptr(cookie)) }
}

// fileOk answers OnFileOk: S_FALSE, which keeps the dialog open, when an
// item chosen is not a folder of the file system, after saying so in a
// message the dialog owns.
func (c *folderCheck) fileOk(dlg uintptr) uintptr {
	paths, err := chosenPaths(c.dlg)
	if err != nil || !refused(paths) {
		return sOK
	}
	var owner uintptr
	if w := queryInterface(dlg, &iidIOleWindow); w != 0 {
		comCall(w, oleWindowGetWindow, uintptr(unsafe.Pointer(&owner)))
		release(w)
	}
	tx := platform.CurrentTexts()
	c.b.messageBox(owner, &platform.MessageBoxOptions{Type: "warning", Message: tx.NotAFolder, Buttons: []string{tx.OK}})
	return sFalse
}

// openDialogOptions returns the options of an open dialog for o, from the
// dialog's own (current). A folder picker leaves out FOS_FORCEFILESYSTEM,
// also when it is a default: with it, leaving a folder without
// subfolders on a WSL share (\\wsl.localhost\...) freezes the dialog,
// and the app's window with it, for 25 s or more (#2024). Without it the
// dialog would close on an item that is not a folder of the file system,
// such as This PC: a folderCheck refuses those instead, and
// fileSystemPaths drops any left.
func openDialogOptions(current uint32, o *platform.OpenDialogOptions) uint32 {
	opts := current | fosPathMustExist
	if o.OpenDirectories {
		opts = opts&^fosForceFileSystem | fosPickFolders
	} else {
		opts |= fosForceFileSystem | fosFileMustExist
	}
	if o.Multiple {
		opts |= fosAllowMultiselect
	}
	if o.ShowHiddenFiles {
		opts |= fosForceShowHidden
	}
	return opts
}

// fileSystemPaths keeps the chosen items' paths, leaving out the items
// with none ("" from chosenPaths), and is nil when none remain, as when
// the dialog is canceled.
func fileSystemPaths(paths []string) []string {
	var out []string
	for _, p := range paths {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (d dialogs) ShowSaveDialog(parent platform.Window, o *platform.SaveDialogOptions, cb func(string, error)) {
	dlg, err := createFileDialog(&clsidFileSaveDialog, &iidIFileSaveDialog)
	if err != nil {
		cb("", err)
		return
	}
	defer release(dlg)
	opts := uint32(fosForceFileSystem | fosOverwritePrompt | fosPathMustExist)
	if o.ShowHiddenFiles {
		opts |= fosForceShowHidden
	}
	current, err := dialogOptions(dlg)
	if err != nil {
		cb("", err)
		return
	}
	if err := setupFileDialog(dlg, current|opts, o.Title, o.ButtonLabel, o.NameFieldLabel, o.DefaultPath, o.Filters); err != nil {
		cb("", err)
		return
	}
	if accepted, err := fileDialogShowResult(comCall(dlg, fdShow, ownerOf(parent))); !accepted {
		cb("", err)
		return
	}
	var item uintptr
	if hr := comCall(dlg, fdGetResult, uintptr(unsafe.Pointer(&item))); failed(hr) {
		cb("", hresultError("IFileDialog.GetResult", hr))
		return
	}
	if item == 0 {
		cb("", hresultError("IFileDialog.GetResult returned no item", ePointer))
		return
	}
	defer release(item)
	path, err := readItemPath(item)
	cb(path, err)
}

func fileDialogShowResult(hr uintptr) (bool, error) {
	if uint32(hr) == fileDialogCanceled {
		return false, nil
	}
	if failed(hr) {
		return false, hresultError("IFileDialog.Show", hr)
	}
	return true, nil
}

func createFileDialog(clsid, iid *GUID) (uintptr, error) {
	var dlg uintptr
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&dlg)))
	if failed(hr) {
		return 0, hresultError("CoCreateInstance(IFileDialog)", hr)
	}
	if dlg == 0 {
		return 0, hresultError("CoCreateInstance(IFileDialog) returned no dialog", ePointer)
	}
	return dlg, nil
}

// dialogOptions returns the options a dialog has, its defaults until set.
func dialogOptions(dlg uintptr) (uint32, error) {
	var opts uint32
	if hr := comCall(dlg, fdGetOptions, uintptr(unsafe.Pointer(&opts))); failed(hr) {
		return 0, hresultError("IFileDialog.GetOptions", hr)
	}
	return opts, nil
}

// setupFileDialog sets a dialog's options (all of them: start from
// dialogOptions), its labels, folder and filters.
func setupFileDialog(dlg uintptr, opts uint32, title, button, nameLabel, defaultPath string, filters []platform.FileFilter) error {
	if hr := comCall(dlg, fdSetOptions, uintptr(opts)); failed(hr) {
		return hresultError("IFileDialog.SetOptions", hr)
	}
	if title != "" {
		if hr := comCall(dlg, fdSetTitle, uintptr(unsafe.Pointer(u16(title)))); failed(hr) {
			return hresultError("IFileDialog.SetTitle", hr)
		}
	}
	if button != "" {
		if hr := comCall(dlg, fdSetOkButtonLabel, uintptr(unsafe.Pointer(u16(strings.ReplaceAll(button, "_", ""))))); failed(hr) {
			return hresultError("IFileDialog.SetOkButtonLabel", hr)
		}
	}
	if nameLabel != "" {
		if hr := comCall(dlg, fdSetFileNameLabel, uintptr(unsafe.Pointer(u16(nameLabel)))); failed(hr) {
			return hresultError("IFileDialog.SetFileNameLabel", hr)
		}
	}
	if defaultPath != "" {
		dir, name := defaultPath, ""
		if st, err := os.Stat(defaultPath); err != nil || !st.IsDir() {
			dir, name = filepath.Dir(defaultPath), filepath.Base(defaultPath)
		}
		var folder uintptr
		// An unavailable initial folder is optional; the user can choose another.
		if hr, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(u16(dir))), 0, uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&folder))); !failed(hr) && folder != 0 {
			hr = comCall(dlg, fdSetFolder, folder)
			release(folder)
			if failed(hr) {
				return hresultError("IFileDialog.SetFolder", hr)
			}
		}
		if name != "" {
			if hr := comCall(dlg, fdSetFileName, uintptr(unsafe.Pointer(u16(name)))); failed(hr) {
				return hresultError("IFileDialog.SetFileName", hr)
			}
		}
	}
	// COMDLG_FILTERSPEC {pszName, pszSpec} pairs; the strings stay alive
	// in specs until the call returns.
	type filterSpec struct{ Name, Spec *uint16 }
	var specs []filterSpec
	var types *mimeTypes
	for _, f := range filters {
		var patterns []string
		for _, e := range f.Extensions {
			if e == "*" {
				patterns = append(patterns, "*.*")
			} else {
				patterns = append(patterns, "*."+strings.TrimPrefix(e, "."))
			}
		}
		if len(f.MIMETypes) > 0 && types == nil {
			types = readMIMETypes()
		}
		for _, m := range f.MIMETypes {
			for _, e := range types.extensions(m) {
				if p := "*" + e; !slices.Contains(patterns, p) {
					patterns = append(patterns, p)
				}
			}
		}
		if len(patterns) > 0 {
			specs = append(specs, filterSpec{u16(f.Name), u16(strings.Join(patterns, ";"))})
		}
	}
	if len(specs) > 0 {
		if hr := comCall(dlg, fdSetFileTypes, uintptr(len(specs)), uintptr(unsafe.Pointer(&specs[0]))); failed(hr) {
			return hresultError("IFileDialog.SetFileTypes", hr)
		}
	}
	return nil
}

func itemPath(item uintptr) string {
	path, _ := readItemPath(item)
	return path
}

func readItemPath(item uintptr) (string, error) {
	var p uintptr
	if hr := comCall(item, siGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&p))); failed(hr) {
		return "", hresultError("IShellItem.GetDisplayName", hr)
	}
	if p == 0 {
		return "", hresultError("IShellItem.GetDisplayName returned no path", ePointer)
	}
	path := takeWstr(p)
	if path == "" {
		return "", hresultError("IShellItem.GetDisplayName returned an empty path", eFail)
	}
	return path, nil
}

func (d dialogs) ShowMessageBox(parent platform.Window, o *platform.MessageBoxOptions, cb func(platform.MessageBoxResult, error)) {
	cb(d.b.messageBox(ownerOf(parent), o), nil)
}

var (
	taskDialogOnce sync.Once
	taskDialogProc uintptr
)

// Task dialog constants (commctrl.h).
const (
	tdfAllowDialogCancellation  = 0x0008
	tdfVerificationFlagChecked  = 0x0100
	tdfPositionRelativeToWindow = 0x1000
	tdfSizeToContent            = 0x01000000
	tdWarningIcon               = 0xFFFF
	tdErrorIcon                 = 0xFFFE
	tdInformationIcon           = 0xFFFD
	idCancel                    = 2
	firstButtonID               = 100
)

// messageBox shows a task dialog, or a plain message box where task
// dialogs are unavailable, and blocks until it is answered.
func (b *Backend) messageBox(owner uintptr, o *platform.MessageBoxOptions) platform.MessageBoxResult {
	taskDialogOnce.Do(func() { taskDialogProc = commonControl("TaskDialogIndirect") })
	buttons := o.Buttons
	if len(buttons) == 0 {
		buttons = []string{"OK"}
	}
	if taskDialogProc == 0 {
		return legacyMessageBox(owner, o, buttons)
	}
	title := o.Title
	if title == "" {
		title = b.name
	}
	message, detail := o.Message, o.Detail
	// Keep every string alive until TaskDialogIndirect returns.
	strs := []*uint16{u16(title), u16(message), u16(detail)}
	var icon uintptr
	switch o.Type {
	case "warning":
		icon = tdWarningIcon
	case "error":
		icon = tdErrorIcon
	case "info", "question":
		icon = tdInformationIcon
	}

	// TASKDIALOG_BUTTON and TASKDIALOGCONFIG are packed (pshpack1.h), so
	// they are laid out by hand: pointers are not 8-byte aligned.
	btns := make([]byte, 12*len(buttons))
	for i, label := range buttons {
		s := u16(label)
		strs = append(strs, s)
		binary.LittleEndian.PutUint32(btns[12*i:], uint32(firstButtonID+i))
		binary.LittleEndian.PutUint64(btns[12*i+4:], uint64(uintptr(unsafe.Pointer(s))))
	}
	var verification *uint16
	if o.CheckboxLabel != "" {
		verification = u16(o.CheckboxLabel)
	}
	flags := uint32(tdfAllowDialogCancellation | tdfSizeToContent)
	if owner != 0 {
		flags |= tdfPositionRelativeToWindow
	}
	if o.CheckboxChecked {
		flags |= tdfVerificationFlagChecked
	}
	cfg := make([]byte, 160)
	le := binary.LittleEndian
	le.PutUint32(cfg[0:], 160)                                       // cbSize
	le.PutUint64(cfg[4:], uint64(owner))                             // hwndParent
	le.PutUint64(cfg[12:], uint64(instance()))                       // hInstance
	le.PutUint32(cfg[20:], flags)                                    // dwFlags
	le.PutUint32(cfg[24:], 0)                                        // dwCommonButtons
	le.PutUint64(cfg[28:], uint64(uintptr(unsafe.Pointer(strs[0])))) // pszWindowTitle
	le.PutUint64(cfg[36:], uint64(icon))                             // pszMainIcon
	le.PutUint64(cfg[44:], uint64(uintptr(unsafe.Pointer(strs[1])))) // pszMainInstruction
	if detail != "" {
		le.PutUint64(cfg[52:], uint64(uintptr(unsafe.Pointer(strs[2])))) // pszContent
	}
	le.PutUint32(cfg[60:], uint32(len(buttons)))                      // cButtons
	le.PutUint64(cfg[64:], uint64(uintptr(unsafe.Pointer(&btns[0])))) // pButtons
	le.PutUint32(cfg[72:], uint32(firstButtonID+o.DefaultID))         // nDefaultButton
	if verification != nil {
		le.PutUint64(cfg[92:], uint64(uintptr(unsafe.Pointer(verification)))) // pszVerificationText
	}

	var pressed, radio int32
	var checked int32
	r := taskDialogIndirect(uintptr(unsafe.Pointer(&cfg[0])), uintptr(unsafe.Pointer(&pressed)), uintptr(unsafe.Pointer(&radio)), uintptr(unsafe.Pointer(&checked)))
	runtime.KeepAlive(strs)
	runtime.KeepAlive(btns)
	runtime.KeepAlive(verification)
	res := platform.MessageBoxResult{Response: o.CancelID, CheckboxChecked: checked != 0}
	if !failed(r) && pressed >= firstButtonID && int(pressed-firstButtonID) < len(buttons) {
		res.Response = int(pressed - firstButtonID)
	}
	return res
}

// taskDialogIndirect calls TaskDialogIndirect. The dialog runs a modal loop
// that dispatches messages to Go, which can grow and move the goroutine's
// stack, so the config and the results it writes at the end must live on
// the heap (go:uintptrescapes).
//
//go:uintptrescapes
func taskDialogIndirect(cfg, pressed, radio, checked uintptr) uintptr {
	r, _, _ := syscall.SyscallN(taskDialogProc, cfg, pressed, radio, checked)
	return r
}

func legacyMessageBox(owner uintptr, o *platform.MessageBoxOptions, buttons []string) platform.MessageBoxResult {
	const (
		mbOK, mbOKCancel, mbYesNoCancel = 0x0, 0x1, 0x3
		mbIconError, mbIconWarning      = 0x10, 0x30
		mbIconInformation               = 0x40
		idOK, idYes, idNo               = 1, 6, 7
	)
	style := uintptr(mbOK)
	switch len(buttons) {
	case 2:
		style = mbOKCancel
	case 3:
		style = mbYesNoCancel
	}
	switch o.Type {
	case "error":
		style |= mbIconError
	case "warning":
		style |= mbIconWarning
	case "info", "question":
		style |= mbIconInformation
	}
	text := o.Message
	if o.Detail != "" {
		text += "\n\n" + o.Detail
	}
	r, _, _ := procMessageBoxW.Call(owner, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(o.Title))), style)
	res := platform.MessageBoxResult{Response: o.CancelID}
	switch int(r) {
	case idOK, idYes:
		res.Response = 0
	case idNo:
		res.Response = 1
	case idCancel:
		if len(buttons) >= 2 {
			res.Response = len(buttons) - 1
		}
	}
	return res
}
