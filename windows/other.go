//go:build !windows

package main

import "log"

func platformFlags() func() {
	return func() { log.Fatal("this program is for Windows; use -fake to try it here") }
}

func runService(string) bool { return false }
