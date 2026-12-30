package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

func shellOpen(target string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

func openFile(path string) error { return shellOpen(path) }

// showFile opens the folder with the file selected.
func showFile(path string) error {
	cmd := exec.Command("explorer.exe")
	// Explorer does not understand the usual quoting of the whole argument.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return cmd.Start()
}

// openWindow prefers Edge in app mode, which shows the page as a window of its own.
func openWindow(url string) {
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		edge := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
		if _, err := os.Stat(edge); err == nil && exec.Command(edge, "--app="+url).Start() == nil {
			return
		}
	}
	_ = shellOpen(url)
}

func showError(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("Filament-Manager")
	_, _ = windows.MessageBox(0, t, c, windows.MB_ICONERROR)
}
