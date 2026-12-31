//go:build !unix

package main

// setPrivateUmask is a no-op where the OS has no umask.
func setPrivateUmask() {}
