package main

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestWindowMenuCloseShortcut(t *testing.T) {
	// main installs the updater before building the application menu.
	previous := updaterUsed
	updaterUsed = true
	t.Cleanup(func() { updaterUsed = previous })

	for _, menu := range appMenu().Items() {
		if menu.Role != mygo.RoleWindow {
			continue
		}
		for _, item := range menu.Submenu {
			if item.Role == mygo.RoleClose {
				if item.Accelerator != "CmdOrCtrl+W" || item.Disabled || item.Hidden {
					t.Errorf("Close Window: shortcut %q, disabled %v, hidden %v", item.Accelerator, item.Disabled, item.Hidden)
				}
				return
			}
		}
	}
	t.Fatal("Window menu is missing Close Window")
}
