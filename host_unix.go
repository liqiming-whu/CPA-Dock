//go:build !windows

package main

import (
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

func lockData(name string) (func(), error) {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
func spawnCore(cmd *exec.Cmd) (func(), func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	setChildDeath(cmd)
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	return func() {
		pid := cmd.Process.Pid
		_ = unix.Kill(-pid, unix.SIGTERM)
		for i := 0; i < 30; i++ {
			if unix.Kill(-pid, 0) == unix.ESRCH {
				return
			}
			time.Sleep(60 * time.Millisecond)
		}
		_ = unix.Kill(-pid, unix.SIGKILL)
	}, func() {}, nil
}
func openBrowser(url string) error {
	program := "xdg-open"
	if runtime.GOOS == "darwin" {
		program = "/usr/bin/open"
	}
	return exec.Command(program, url).Run()
}
