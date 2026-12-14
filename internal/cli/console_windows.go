package cli

import (
	"os"
	"syscall"
)

// attachConsole connects the output to the console of the shell that started
// the app. The Windows release is built as a GUI program, which starts
// without a console, so nothing it printed would show. Output that the shell
// redirected to a file or a pipe already works and is left alone.
func attachConsole() {
	const attachParentProcess = ^uintptr(0)
	attach := syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole")
	if ok, _, _ := attach.Call(attachParentProcess); ok == 0 {
		return // not started from a console, or built with one
	}
	for _, std := range []**os.File{&os.Stdout, &os.Stderr} {
		if *std != nil {
			if _, err := (*std).Stat(); err == nil {
				continue
			}
		}
		if console, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			*std = console
		}
	}
}
