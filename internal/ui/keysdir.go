package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"gioui.org/app"
)

// defaultKeysDir is where keys are saved until a folder is chosen: next to
// the program. Inside a macOS app bundle nobody would find them there, and
// replacing the app with a newer one would delete them, so there it is
// "Vanity Keys" in the home folder.
func defaultKeysDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	if runtime.GOOS == "darwin" && inAppBundle(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Vanity Keys"), nil
	}
	return dir, nil
}

// inAppBundle reports whether a program in dir is part of a macOS app bundle.
func inAppBundle(dir string) bool {
	return strings.HasSuffix(filepath.ToSlash(dir), ".app/Contents/MacOS")
}

// keysFolder returns the folder keys are saved in.
func (s *state) keysFolder() (string, error) {
	s.mu.Lock()
	dir := s.keysDir
	s.mu.Unlock()
	if dir != "" {
		return dir, nil
	}
	return defaultKeysDir()
}

// keysFolderName returns the name of the keys folder, for the menu.
func (s *state) keysFolderName() string {
	dir, err := s.keysFolder()
	if err != nil {
		return ""
	}
	return shorten(filepath.Base(dir), 14)
}

// chooseKeysFolder asks for the folder to save keys in. It returns when the
// dialog is closed, so it is run on its own goroutine.
func (s *state) chooseKeysFolder(w *app.Window) {
	if !s.choosingFolder.CompareAndSwap(false, true) {
		return // the dialog is already open
	}
	defer s.choosingFolder.Store(false)

	current, _ := s.keysFolder()
	dir, err := chooseFolder("Choose the folder to save keys in", current)

	s.mu.Lock()
	switch {
	case err != nil:
		s.status = "Keys folder not changed: " + err.Error()
	case dir != "":
		s.keysDir = dir
		s.status = "Keys will be saved to " + displayPath(dir)
	}
	s.mu.Unlock()
	w.Invalidate()
}

// makeKeysFolder returns the folder keys are saved in, creating it if it is
// not there yet.
func (s *state) makeKeysFolder() (string, error) {
	dir, err := s.keysFolder()
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0700)
}

// openKeysFolder shows the keys folder in the system's file manager.
func (s *state) openKeysFolder() {
	dir, err := s.makeKeysFolder()
	if err != nil {
		s.mu.Lock()
		s.status = "Keys folder: " + err.Error()
		s.mu.Unlock()
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	cmd.Start()
}

// displayPath writes a folder the short way, with ~ for the home folder.
func displayPath(dir string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return dir
	}
	if dir == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(dir, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return dir
}

// shorten cuts text to at most limit characters, marking the cut with "…".
func shorten(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit-1]) + "…"
}
