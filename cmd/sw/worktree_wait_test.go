package main

import (
	"encoding/json"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/storage"
)

type waitReply struct {
	OK   bool
	Data struct {
		Task    string
		Results []struct {
			ID, Status, Path, Branch, Message string
			Service                           string `json:"service_id"`
			Module                            string `json:"module_id"`
			CanEdit                           bool   `json:"can_edit"`
		}
	}
}

func TestWorktreeWaitRejectsInvalidTimeoutBeforeProfile(t *testing.T) {
	for _, flags := range [][]string{{"--timeout", "10s"}, {"--wait", "--timeout", "0"}, {"--wait", "--timeout", "-1s"}, {"--wait", "--timeout", "bad"}} {
		taskCLI(t, t.TempDir(), exitUsage, append([]string{"worktree", "request", "--service", "api"}, flags...)...)
	}
}

func TestWorktreeWaitTimeoutKeepsOnlyRequestedTargetsInResult(t *testing.T) {
	f := newCLIFixture(t, true)
	store := storage.NewProfileManifestStore(storage.NewPaths(f.confDir))
	m, err := store.Load(f.taskDir)
	if err != nil {
		t.Fatal(err)
	}
	m.Services = m.Services[:1]
	if err = store.Save(f.taskDir, m); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.taskDir)
	p := taskJSON[application.WorktreeReport](t, f.confDir, "worktree", "request", "--service", "svc:extra", "--service", "independent")
	out := taskCLI(t, f.confDir, exitError, "worktree", "request", "--service", "svc:extra", "--service", "svc:extra", "--wait", "--timeout", "50ms", "--json")
	var reply waitReply
	if err := json.Unmarshal([]byte(out), &reply); err != nil || reply.OK || len(reply.Data.Results) != 1 {
		t.Fatalf("unexpected timeout response: %s (%v)", out, err)
	}
	row := reply.Data.Results[0]
	if row.ID != p.Pending[0].ID || row.Status != "timeout" || row.CanEdit || row.Service != "svc" || row.Module != "extra" || row.Message == "" {
		t.Fatal(row)
	}
	if list := taskJSON[application.WorktreeReport](t, f.confDir, "worktree", "list"); len(list.Pending) != 2 || list.Pending[0].ID != row.ID {
		t.Fatalf("timed out request was withdrawn: %+v", list)
	}
}
