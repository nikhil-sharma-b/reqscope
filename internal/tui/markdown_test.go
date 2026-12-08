package tui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// mdLines is a description as the pane shows it, without colour.
func mdLines(text string, width int) []string {
	var out []string
	for _, l := range markdown(text, width, quiet) {
		out = append(out, strings.TrimRight(plainText(l), " "))
	}
	return out
}

func TestMarkdownDrawsWhatDescriptionsUse(t *testing.T) {
	rule := strings.Repeat("─", 12)
	for _, c := range []struct {
		name, in string
		width    int
		want     []string
	}{
		{"headings follow on to their text", "# Create order\nCreates an order.\n\n## Notes\nRead them.", 40,
			[]string{"Create order", "Creates an order.", "", "Notes", "Read them."}},
		{"setext headings", "Create order\n===\nText", 40, []string{"Create order", "Text"}},
		{"emphasis loses its marks", "**bold**, __strong__, *em*, _em_ and ~~gone~~", 60,
			[]string{"bold, strong, em, em and gone"}},
		{"marks inside words and maths stay", "snake_case_name, 2 * 3 * 4 and \\*literal\\*", 60,
			[]string{"snake_case_name, 2 * 3 * 4 and *literal*"}},
		{"nested emphasis", "***both*** and **bold _em_**", 40, []string{"both and bold em"}},
		{"code spans keep their text", "Send `**raw**` as ``a ` tick``", 40, []string{"Send **raw** as a ` tick"}},
		{"links show where they go", "See [the docs](https://docs.example.com \"Docs\").", 60,
			[]string{"See the docs (https://docs.example.com)."}},
		{"links that say it once", "[https://x.dev](https://x.dev), <https://y.dev>, [top](#top), ![logo](https://x.dev/l.png)", 80,
			[]string{"https://x.dev, https://y.dev, top, logo (https://x.dev/l.png)"}},
		{"soft breaks run on and hard breaks break", "one\ntwo  \nthree\\\nfour<br>five<br/>six", 40,
			[]string{"one two", "three", "four", "five", "six"}},
		{"entities", "Tom &amp; Jerry &lt;3 &quot;hi&quot;", 40, []string{"Tom & Jerry <3 \"hi\""}},
		{"angle placeholders stay", "Authorization: Bearer <token>", 40, []string{"Authorization: Bearer <token>"}},
		{"bullet lists nest", "- one\n- two\n  - inner\n    - deeper\n- three", 40,
			[]string{"• one", "• two", "  • inner", "    • deeper", "• three"}},
		{"ordered lists keep their numbers", "1. First\n2) Second\n10. Tenth", 40, []string{"1. First", "2) Second", "10. Tenth"}},
		{"items wrap under their text", "- alpha beta gamma delta epsilon", 20, []string{"• alpha beta gamma", "  delta epsilon"}},
		{"item text runs on over its lines", "- one\n  continued\nlazily\n- two", 40, []string{"• one continued lazily", "• two"}},
		{"later paragraphs stay in the item", "- one\n\n  more about one\n\nAfter", 40,
			[]string{"• one", "", "  more about one", "", "After"}},
		{"a list after a paragraph", "Steps:\n\n- a\n- b\n\nDone.", 40, []string{"Steps:", "", "• a", "• b", "", "Done."}},
		{"fenced code is kept as written", "Body:\n\n```json\n{\"a\": **1**}\n\n  [x]\n```\nAfter", 40,
			[]string{"Body:", "", "  {\"a\": **1**}", "", "    [x]", "", "After"}},
		{"long code wraps instead of hiding", "~~~\nabcdefghij\n~~~", 8, []string{"  abcdef", "  ghij"}},
		{"unclosed fences run to the end", "```\nx = 1", 20, []string{"  x = 1"}},
		{"quotes", "> Heads up: **slow**\n> - a list", 40, []string{"│ Heads up: slow", "│", "│ • a list"}},
		{"rules", "a\n\n---\n\nb", 12, []string{"a", "", rule, "", "b"}},
		{"rules of stars", "* * *", 12, []string{rule}},
		{"tables line up", "| Field | Type |\n|---|:---:|\n| id | `string` |\n| quantity | integer |", 40,
			[]string{"Field     Type", "id        string", "quantity  integer"}},
		{"tables too wide list their cells", "| Field | Type |\n|---|---|\n| quantity | integer \\| null |", 20,
			[]string{"Field · Type", "quantity · integer |", "null"}},
		{"long words break", "abcdefghijkl", 5, []string{"abcde", "fghij", "kl"}},
		{"plain text is left alone", "Returns pets the store holds.", 60, []string{"Returns pets the store holds."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := mdLines(c.in, c.width); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got\n%q\nwant\n%q", got, c.want)
			}
		})
	}
}

func TestMarkdownStylesWhatItDraws(t *testing.T) {
	style := func(text, find string) lipglossStyle {
		for _, l := range markdown(text, 60, quiet) {
			for _, s := range l {
				if s.text == find {
					return s.style
				}
			}
		}
		t.Fatalf("%q not drawn from %q", find, text)
		return quiet
	}
	if s := style("# Title", "Title"); !s.GetBold() || s.GetFaint() {
		t.Fatal("a heading is not bold")
	}
	if s := style("a **strong** word", "strong"); !s.GetBold() || s.GetFaint() {
		t.Fatal("strong text is not bold")
	}
	if !style("an _em_ word", "em").GetItalic() {
		t.Fatal("emphasis is not italic")
	}
	if !style("~~old~~", "old").GetStrikethrough() {
		t.Fatal("struck text is not struck through")
	}
	if style("use `code`", "code").GetForeground() != accent.GetForeground() {
		t.Fatal("code is not in the accent colour")
	}
	if !style("plain words", "plain").GetFaint() {
		t.Fatal("plain text lost the base style")
	}
}

func TestMarkdownFallsBackToASCII(t *testing.T) {
	applyTheme(terminalTheme(), display{ascii: true})
	defer applyTheme(terminalTheme(), display{})
	got := mdLines("- item\n\n> quote\n\n---", 7)
	if want := []string{"- item", "", "| quote", "", "-------"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMarkdownKeepsCodeMarksWithoutColour(t *testing.T) {
	applyTheme(terminalTheme(), display{noColor: true})
	defer applyTheme(terminalTheme(), display{})
	if got := mdLines("use `code`", 40); !reflect.DeepEqual(got, []string{"use `code`"}) {
		t.Fatalf("got %q", got)
	}
}

const postmanNote = "## Notes\n\nNeeds **admin** access. See [docs](https://x.dev).\n\n- Returns `201`"

// Postman notes and OpenAPI descriptions are Markdown: the preview draws it.
func TestPreviewDrawsMarkdownDescriptions(t *testing.T) {
	m := fixture(t, 3)
	m.data.specs[0].Endpoints[0].Operation["description"] = postmanNote
	m.data.specGen++
	m.indexModules()
	lines := strings.Join(m.previewLines(60), "\n")
	for _, want := range []string{"Notes", "Needs admin access. See docs (https://x.dev).", "• Returns 201"} {
		if !strings.Contains(ansi.Strip(lines), want) {
			t.Fatalf("preview misses %q:\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "**") || strings.Contains(lines, "##") {
		t.Fatalf("preview shows Markdown marks:\n%s", lines)
	}
}

func TestContractDrawsMarkdownDescriptions(t *testing.T) {
	m := fixture(t, 3)
	m.data.specs[0].Endpoints[0].Operation["description"] = postmanNote
	m.data.specGen++
	m.indexModules()
	var b strings.Builder
	for _, r := range m.pageRows(&contractPage{sourceID: "source", endpointID: "ep-0", open: map[string]bool{}}, 60) {
		b.WriteString(plainText(r.spans) + "\n")
	}
	page := b.String()
	for _, want := range []string{"Notes\n", "Needs admin access. See docs (https://x.dev).\n", "• Returns 201\n"} {
		if !strings.Contains(page, want) {
			t.Fatalf("contract misses %q:\n%s", want, page)
		}
	}
}
