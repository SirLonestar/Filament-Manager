//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func openFile(path string) error { return exec.Command("xdg-open", path).Start() }
func showFile(path string) error { return openFile(filepath.Dir(path)) }
func openWindow(url string)      { _ = openFile(url) }
func showError(text string)      { fmt.Fprintln(os.Stderr, text) }
