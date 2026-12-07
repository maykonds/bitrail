package tui

import (
	"testing"

	"bitrail/internal/tui/modals"
)

// The Command Palette and the global shortcuts share one table: every palette entry must
// resolve to a command, and a palette shortcut that is a global key must run the same command.
func TestCommandTableCoversPalette(t *testing.T) {
	byID := map[string]appCommand{}
	for _, c := range appCommands {
		if c.paletteID != "" {
			byID[c.paletteID] = c
		}
	}
	for _, pc := range modals.DefaultPaletteCommands() {
		c, ok := byID[pc.ID]
		if !ok {
			t.Fatalf("palette command %q has no handler in appCommands", pc.ID)
		}
		if kc, ok := commandForKey(pc.Shortcut); ok && kc.paletteID != "" && kc.paletteID != c.paletteID {
			t.Fatalf("shortcut %q runs %q, palette %q runs %q", pc.Shortcut, kc.paletteID, pc.ID, c.paletteID)
		}
	}
	if len(byID) != len(modals.DefaultPaletteCommands()) {
		t.Fatalf("appCommands has %d palette ids, palette lists %d", len(byID), len(modals.DefaultPaletteCommands()))
	}
}
