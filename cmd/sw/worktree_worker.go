package main

import (
	"os"
	"os/exec"

	"silverwing-go/internal/application"
)

const worktreeWorkerFlag = "--internal-worktree-batch"

// Only the executable launches a child. In-process command consumers can
// run the same operation inline without re-executing their own entrypoint.
var launchWorktreeBatch func(application.WorktreeBatch) error

func startWorktreeWorker(batch application.WorktreeBatch) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	// Never inherit CLI pipes or use the task checkout as the child's cwd.
	// All creation parameters are read back from the local profile.
	cmd := exec.Command(executable, worktreeWorkerFlag, batch.Home, batch.Task, batch.ID)
	cmd.Dir = batch.Home
	detachWorktreeWorker(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
