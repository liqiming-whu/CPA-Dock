package main

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os/exec"
	"syscall"
	"unsafe"
)

func lockData(name string) (func(), error) {
	n, e := windows.UTF16PtrFromString(name)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(n, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return nil, e
	}
	return func() { windows.CloseHandle(h) }, nil
}
func spawnCore(cmd *exec.Cmd) (func(), func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	j, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, nil, err
	}
	end := func() { windows.CloseHandle(j) }
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(j, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		end()
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		end()
		return nil, nil, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(j, h)
		windows.CloseHandle(h)
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		end()
		return nil, nil, fmt.Errorf("Windows 无法托管子进程: %w", err)
	}
	return func() { _ = cmd.Process.Kill() }, end, nil
}
func openBrowser(link string) error {
	action, _ := windows.UTF16PtrFromString("open")
	url, e := windows.UTF16PtrFromString(link)
	if e != nil {
		return e
	}
	return windows.ShellExecute(0, action, url, nil, nil, windows.SW_SHOWNORMAL)
}
