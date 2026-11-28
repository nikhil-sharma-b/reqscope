package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func containsText(styled, text string) bool { return strings.Contains(ansi.Strip(styled), text) }

func TestRunTimeCountsCalendarDays(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	// 30 March 2025 lost an hour in Berlin: that local day had 23 hours.
	now := time.Date(2025, 3, 31, 0, 30, 0, 0, berlin)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{now.Add(-10 * time.Minute), "10 min ago"},
		{time.Date(2025, 3, 30, 22, 0, 0, 0, berlin), "yesterday 22:00"},
		{time.Date(2025, 3, 30, 0, 45, 0, 0, berlin), "yesterday 00:45"},
		{time.Date(2025, 3, 28, 9, 0, 0, 0, berlin), "3 days ago"},
		{time.Date(2025, 1, 2, 9, 5, 0, 0, berlin), "2 Jan 09:05"},
		{time.Date(2024, 12, 2, 9, 5, 0, 0, berlin), "2 Dec 2024"},
	} {
		if got := runTime(c.at, now); got != c.want {
			t.Errorf("runTime(%v) = %q, want %q", c.at, got, c.want)
		}
	}
}

func TestEndpointPathColumn(t *testing.T) {
	for _, c := range []struct{ width, longest, want int }{
		{53, 23, 20}, // a list beside its preview at 120 columns
		{74, 40, 20}, // a list on its own at 80 columns
		{74, 8, 20},  // short paths keep the column
		{93, 40, 39}, // wider lists give long paths the extra room
		{93, 25, 25},
		{30, 40, 10}, // a cramped row shrinks it
	} {
		if got := endpointPathWidth(c.width, c.longest); got != c.want {
			t.Errorf("endpointPathWidth(%d, %d) = %d, want %d", c.width, c.longest, got, c.want)
		}
	}
}

func TestStickyMarkGivesWayToTheUnfocusedSelection(t *testing.T) {
	src := source{mark: func(int) (string, lipglossStyle, bool) { return "●", warnStyle, true }}
	if got := markerColumn(src, 0, true, true); !containsText(got, "●") {
		t.Fatalf("the focused selection keeps its mark: %q", got)
	}
	if got := markerColumn(src, 0, true, false); !containsText(got, "›") {
		t.Fatalf("an unfocused selection shows ›: %q", got)
	}
	if got := markerColumn(src, 1, false, false); !containsText(got, "●") {
		t.Fatalf("other rows keep their mark: %q", got)
	}
}

func TestGateNoticeTone(t *testing.T) {
	if (&gate{production: true}).noticeTone().Render("x") != badStyle.Render("x") {
		t.Fatal("a production gate is in danger")
	}
	if (&gate{}).noticeTone().Render("x") != warnStyle.Render("x") {
		t.Fatal("a gate waiting for a fix is in warn")
	}
}
