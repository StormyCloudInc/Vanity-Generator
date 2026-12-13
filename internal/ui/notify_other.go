//go:build !windows

package ui

import (
	"fmt"
	"os"
)

func playMatchSound() {
	_, _ = fmt.Fprint(os.Stdout, "\a")
}
