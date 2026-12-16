package main

import "golang.org/x/sys/windows"

func showError(s string) {
	text, _ := windows.UTF16PtrFromString(s)
	title, _ := windows.UTF16PtrFromString("CPA Dock")
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
}
