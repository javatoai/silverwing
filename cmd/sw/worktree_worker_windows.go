package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func detachWorktreeWorker(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
}
