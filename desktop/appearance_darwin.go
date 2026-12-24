package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

enum { appearanceSystem, appearanceLight, appearanceDark };

static void setWindowAppearance(void *handle, int mode) {
	NSWindow *window = (NSWindow *)handle;
	NSAppearance *appearance = nil;
	if (mode == appearanceLight) {
		appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
	} else if (mode == appearanceDark) {
		appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
	}
	[window setAppearance:appearance];
}
*/
import "C"

import "unsafe"

func setWindowMode(window unsafe.Pointer, mode string) {
	nativeMode := C.int(C.appearanceSystem)
	switch mode {
	case "light":
		nativeMode = C.appearanceLight
	case "dark":
		nativeMode = C.appearanceDark
	}
	C.setWindowAppearance(window, nativeMode)
}
