//go:build windows

package supervision

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"silverwing-go/internal/storage"
)

// A clean window close can outlive an active Codex turn. Never checkpoint a
// message for delivery. Resume only on fresh activity from that very turn.
type checkpoint struct {
	Target       Target
	Goal         string
	NoProgress   int
	Seen         map[string]bool
	LastProgress time.Time
}

func (s *Service) resumePath() string {
	return filepath.Join(s.opts.Directory, "supervision-active.bin")
}

func sealCheckpoint(data []byte, encrypt bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 1<<20 {
		return nil, ErrUnavailable
	}
	input := windows.DataBlob{Data: &data[0], Size: uint32(len(data))}
	var output windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	} else {
		err = windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	return append([]byte(nil), unsafe.Slice(output.Data, output.Size)...), nil
}

func (s *Service) saveActive() {
	var rows []checkpoint
	for _, v := range s.sessions {
		if v.active && !v.unverified && !v.stopping && !v.awaiting && !v.reviewing && v.pending == "" && v.goal != "" {
			rows = append(rows, checkpoint{v.target, v.goal, v.NoProgress, v.seen, v.LastProgress})
		}
	}
	if len(rows) == 0 {
		return
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return
	}
	encrypted, err := sealCheckpoint(data, true)
	if err == nil {
		_ = storage.WriteFileAtomic(s.resumePath(), encrypted, 0600)
	}
}

func (s *Service) restoreActive(install bool) {
	file := s.resumePath()
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if install || info.Size() > 1<<20 || s.now().Sub(info.ModTime()) > 24*time.Hour {
		_ = os.Remove(file)
		return
	}
	encrypted, err := os.ReadFile(file)
	if err != nil || os.Remove(file) != nil {
		return
	}
	data, err := sealCheckpoint(encrypted, false)
	var rows []checkpoint
	if err != nil || json.Unmarshal(data, &rows) != nil {
		return
	}
	for _, row := range rows {
		t := row.Target
		if s.prefs.Muted[t.TaskID] || t.ThreadID == "" || t.TurnID == "" || row.NoProgress >= 2 {
			continue
		}
		ctx, cancel := context.WithCancel(s.ctx)
		r := Record{Task: t.TaskID, Thread: t.ThreadID, LastProgress: row.LastProgress, NoProgress: row.NoProgress, Status: "等待原轮次响应"}
		if row.Seen == nil {
			row.Seen = map[string]bool{}
		}
		s.sessions[t.ThreadID] = &session{Record: r, ctx: ctx, cancel: cancel, target: t, goal: row.Goal, seen: row.Seen, dormant: true}
	}
}
