package main

import (
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type AppearanceService struct {
	window *application.WebviewWindow
}

func (s *AppearanceService) SetMode(mode string) error {
	switch mode {
	case "system", "light", "dark":
	default:
		return fmt.Errorf("invalid appearance mode: %q", mode)
	}
	if s.window == nil {
		return nil
	}
	window := s.window.NativeWindow()
	if window == nil {
		return nil
	}
	application.InvokeSync(func() {
		setWindowMode(window, mode)
	})
	return nil
}
