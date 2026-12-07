package codexdesktop

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	projectSQLite          = windows.NewLazySystemDLL("winsqlite3.dll")
	projectSQLiteOpen      = projectSQLite.NewProc("sqlite3_open_v2")
	projectSQLiteClose     = projectSQLite.NewProc("sqlite3_close")
	projectSQLitePrepare   = projectSQLite.NewProc("sqlite3_prepare_v2")
	projectSQLiteFinalize  = projectSQLite.NewProc("sqlite3_finalize")
	projectSQLiteStep      = projectSQLite.NewProc("sqlite3_step")
	projectSQLiteText      = projectSQLite.NewProc("sqlite3_column_text")
	projectSQLiteTextBytes = projectSQLite.NewProc("sqlite3_column_bytes")
)

func readLocalProjectsSQLite(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := projectSQLite.Load(); err != nil {
		return nil, fmt.Errorf("无法加载 Windows SQLite：%w", err)
	}
	filename, err := windows.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	const openReadOnly = 1
	var db uintptr
	status, _, _ := projectSQLiteOpen.Call(uintptr(unsafe.Pointer(filename)), uintptr(unsafe.Pointer(&db)), openReadOnly, 0)
	if db != 0 {
		defer projectSQLiteClose.Call(db)
	}
	if status != 0 {
		return nil, fmt.Errorf("打开 Codex 数据库失败（SQLite %d）", status)
	}
	query, _ := windows.BytePtrFromString(localProjectQuery)
	var statement uintptr
	status, _, _ = projectSQLitePrepare.Call(db, uintptr(unsafe.Pointer(query)), uintptr(len(localProjectQuery)+1), uintptr(unsafe.Pointer(&statement)), 0)
	if status != 0 {
		return nil, fmt.Errorf("查询 Codex 项目失败（SQLite %d）", status)
	}
	defer projectSQLiteFinalize.Call(statement)

	const row, done = 100, 101
	status, _, _ = projectSQLiteStep.Call(statement)
	if status == done {
		return nil, nil
	}
	if status != row {
		return nil, fmt.Errorf("读取 Codex 项目失败（SQLite %d）", status)
	}
	value, _, _ := projectSQLiteText.Call(statement, 0)
	size, _, _ := projectSQLiteTextBytes.Call(statement, 0)
	if value == 0 || size == 0 || size > maxProjectRegistrySize {
		return nil, errors.New("Codex 项目登记数据大小无效")
	}
	data := make([]byte, size)
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), value, &data[0], size, nil); err != nil {
		return nil, err
	}
	return data, nil
}
