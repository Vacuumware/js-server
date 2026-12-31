//go:build unix

package main

import "syscall"

// setPrivateUmask makes every file the process creates (including SQLite's
// -wal and -shm files) private to its OS user.
func setPrivateUmask() {
	syscall.Umask(0o077)
}
