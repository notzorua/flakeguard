package main

import "os"

// isTerminal roughly detects whether we are writing to a live terminal.
// A character device is a terminal; a regular file or a pipe is not.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}
