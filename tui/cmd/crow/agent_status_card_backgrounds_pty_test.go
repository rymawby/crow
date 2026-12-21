package main

import "testing"

func requireAgentCardBackground(t *testing.T, h *ptyHarness, fragment string, wantR, wantG, wantB uint8) {
	t.Helper()
	x, y, ok := h.findText(fragment)
	if !ok {
		t.Fatalf("could not find agent card text %q:\n%s", fragment, h.screen())
	}
	cell := h.cell(x, y)
	if cell == nil {
		t.Fatalf("missing cell for agent card text %q at %d,%d", fragment, x, y)
	}
	r, g, b := ptyCellRGB(cell.Style.Bg)
	if r != wantR || g != wantG || b != wantB {
		t.Fatalf("agent card %q background = rgb(%d,%d,%d), want rgb(%d,%d,%d):\n%s", fragment, r, g, b, wantR, wantG, wantB, h.screen())
	}
}
