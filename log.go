package main

import (
	"fmt"
	"os"
)

// Same colors as ha-linky.
func debugf(format string, args ...any) { fmt.Printf("\x1b[37m"+format+"\x1b[39m\n", args...) }
func infof(format string, args ...any)  { fmt.Printf("\x1b[34m"+format+"\x1b[39m\n", args...) }
func warnf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "\x1b[33m"+format+"\x1b[39m\n", args...)
}
func errorf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "\x1b[31m"+format+"\x1b[39m\n", args...)
}
