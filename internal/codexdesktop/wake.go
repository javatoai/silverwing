package codexdesktop

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"silverwing-go/internal/storage"
)

const wakeMarker = "silverwing-desktop.link"

func wakeSocket(home, id string) string {
	return filepath.Join(home, "sw-control", id+".sock")
}

// Only a random name may be advertised, never a path or a network address.
// A marker is not permission to send. The caller checks the live owner,
// account, task directory and turn with the app-server on each connection.
func WakeSocket(home string) string {
	if !filepath.IsAbs(home) {
		return ""
	}
	path := filepath.Join(home, wakeMarker)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != 24 {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) != 24 {
		return ""
	}
	if _, err = hex.DecodeString(string(raw)); err != nil {
		return ""
	}
	socket := wakeSocket(home, string(raw))
	if file, err := os.Lstat(socket); err != nil || file.Mode()&os.ModeSocket == 0 {
		return ""
	}
	// Windows can retain a socket file after a crash. The helper holds the
	// profile lock continuously, even when reconnecting the desktop.
	if release, err := storage.AcquireLock(path + ".lock"); err == nil {
		release()
		return ""
	} else if !errors.Is(err, storage.ErrLockBusy) {
		return ""
	}
	return socket
}
