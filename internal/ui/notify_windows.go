//go:build windows

package ui

var messageBeep = user32.NewProc("MessageBeep")

const mbIconAsterisk = 0x00000040

func playMatchSound() {
	_, _, _ = messageBeep.Call(uintptr(mbIconAsterisk))
}
