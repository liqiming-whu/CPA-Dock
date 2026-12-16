package main

import (
	"os/exec"
	"syscall"
)

func setChildDeath(cmd *exec.Cmd) { cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL }
