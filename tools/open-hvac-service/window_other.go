//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
)

func openWindow(url string) error {
	fmt.Println(url)
	return exec.Command("xdg-open", url).Start()
}

func showError(msg string) { fmt.Fprintln(os.Stderr, msg) }
