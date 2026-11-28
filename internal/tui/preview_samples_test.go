package tui

import (
	"fmt"
	"strings"
	"testing"
)

// A response sample shows in full; the preview pane scrolls instead.
func TestPreviewShowsTheWholeResponseSample(t *testing.T) {
	m := fixture(t, 3)
	props := map[string]any{}
	for i := range 40 {
		props[fmt.Sprintf("field%02d", i)] = map[string]any{"type": "string"}
	}
	m.data.specs[0].Endpoints[0].Operation["responses"] = map[string]any{"200": map[string]any{"description": "OK",
		"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "properties": props}}}}}
	m.data.specGen++
	m.indexModules()
	lines := strings.Join(m.previewLines(60), "\n")
	if !strings.Contains(lines, "field39") || strings.Contains(lines, "…\n") {
		t.Fatalf("the sample is cut:\n%s", lines)
	}
}
