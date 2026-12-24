package main

import "testing"

func TestAppearanceServiceSetMode(t *testing.T) {
	service := &AppearanceService{}
	if err := service.SetMode("invalid"); err == nil {
		t.Fatal("SetMode accepted an invalid mode")
	}
	for _, mode := range []string{"system", "light", "dark"} {
		if err := service.SetMode(mode); err != nil {
			t.Errorf("SetMode(%q) with no window: %v", mode, err)
		}
	}
}
