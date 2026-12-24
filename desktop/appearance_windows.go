package main

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
)

func setWindowMode(window unsafe.Pointer, mode string) {
	dark := mode == "dark" || (mode == "system" && w32.IsCurrentlyDarkMode())
	w32.SetTheme(uintptr(window), dark)
}
