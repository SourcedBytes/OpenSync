//go:build !darwin && !windows

package main

import "unsafe"

func setWindowMode(window unsafe.Pointer, mode string) {}
