//go:build !darwin && !windows

package ui

import (
	"errors"
	"os/exec"
	"strings"
)

// chooseFolder asks for a folder with the desktop's dialog, starting in start.
// It returns "" when the dialog was cancelled.
func chooseFolder(title, start string) (string, error) {
	if start == "" {
		start = "."
	}
	dialogs := [][]string{
		{"zenity", "--file-selection", "--directory", "--title=" + title, "--filename=" + start + "/"},
		{"kdialog", "--title", title, "--getexistingdirectory", start},
	}
	for _, dialog := range dialogs {
		program, err := exec.LookPath(dialog[0])
		if err != nil {
			continue
		}
		out, err := exec.Command(program, dialog[1:]...).Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "", nil // cancelled
		}
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(out), "\r\n"), nil
	}
	return "", errors.New("choosing a folder needs zenity or kdialog installed")
}
