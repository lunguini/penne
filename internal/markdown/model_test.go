package markdown

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseHeadingsAndAnchors(t *testing.T) {
	t.Parallel()
	d := Parse("# Penne IDE\n\n## Get *started*\n\n## Get started\n")
	if len(d.Blocks) != 3 {
		t.Fatalf("blocks = %d, want 3", len(d.Blocks))
	}
	for i, want := range []struct {
		level  int
		text   string
		anchor string
		line   int
	}{{1, "Penne IDE", "penne-ide", 0}, {2, "Get started", "get-started", 2}, {2, "Get started", "get-started-1", 4}} {
		b := d.Blocks[i]
		if b.Kind != Heading || b.Level != want.level || b.Text.Plain() != want.text || b.Anchor != want.anchor || b.Line != want.line {
			t.Errorf("block %d = kind %d level %d %q #%s line %d, want %+v", i, b.Kind, b.Level, b.Text.Plain(), b.Anchor, b.Line, want)
		}
	}
	if got := d.Blocks[1].Text.Spans; len(got) != 2 || got[1] != (Span{Text: "started", Style: Italic}) {
		t.Errorf("emphasis in a heading: %+v", got)
	}
}

func TestHeadingsInDocumentOrder(t *testing.T) {
	t.Parallel()
	d := Parse("# Top\n\n> ## Quote\n\n- item\n\n  ### List\n")
	headings := d.Headings()
	want := []struct {
		line   int
		anchor string
	}{{0, "top"}, {2, "quote"}, {6, "list"}}
	if len(headings) != len(want) {
		t.Fatalf("headings = %+v, want %d", headings, len(want))
	}
	for i, h := range headings {
		if h.Line != want[i].line || h.Anchor != want[i].anchor {
			t.Errorf("heading %d = line %d #%s, want line %d #%s", i, h.Line, h.Anchor, want[i].line, want[i].anchor)
		}
	}
}

func TestParseInlineStyles(t *testing.T) {
	t.Parallel()
	d := Parse("Plain **bold** _it_ ~~gone~~ `code` ***both***\nnext line  \nhard\n")
	want := []Span{
		{Text: "Plain "}, {Text: "bold", Style: Bold}, {Text: " "}, {Text: "it", Style: Italic}, {Text: " "},
		{Text: "gone", Style: Strike}, {Text: " "}, {Text: "code", Style: Mono}, {Text: " "},
		{Text: "both", Style: Bold | Italic}, {Text: " next line\nhard"},
	}
	if got := d.Blocks[0].Text.Spans; !reflect.DeepEqual(got, want) {
		t.Errorf("spans:\n got %+v\nwant %+v", got, want)
	}
	if d.Blocks[0].Text.Links != -1 || len(d.Links) != 0 {
		t.Errorf("no links expected: %d %v", d.Blocks[0].Text.Links, d.Links)
	}
}

func TestParseLinksAreGroupedPerText(t *testing.T) {
	t.Parallel()
	d := Parse("See [docs](https://example.com/docs) and <https://go.dev>, [docs](https://example.com/docs) again.\n\nNone here.\n\n[local](README.md#install)\n")
	p := d.Blocks[0].Text
	if p.Links != 0 || !reflect.DeepEqual(d.Links[0], []string{"https://example.com/docs", "https://go.dev"}) {
		t.Fatalf("first paragraph's links: %d %v", p.Links, d.Links)
	}
	if p.Spans[1] != (Span{Text: "docs", Link: "https://example.com/docs"}) || p.Spans[3] != (Span{Text: "https://go.dev", Link: "https://go.dev", LinkIndex: 1}) {
		t.Errorf("link spans: %+v", p.Spans)
	}
	if d.Blocks[1].Text.Links != -1 || d.Blocks[2].Text.Links != 1 || d.Links[1][0] != "README.md#install" {
		t.Errorf("later groups: %d %d %v", d.Blocks[1].Text.Links, d.Blocks[2].Text.Links, d.Links)
	}
}

func TestParseRepeatedLinkDestinationsKeepRunIndices(t *testing.T) {
	t.Parallel()
	d := Parse("[one](https://same.example) and [two](https://same.example)\n")
	in := d.Blocks[0].Text
	if !reflect.DeepEqual(d.Links[in.Links], []string{"https://same.example"}) {
		t.Fatalf("context-menu links: %v", d.Links[in.Links])
	}
	if !reflect.DeepEqual(d.LinkTargets[in.Links], []string{"https://same.example", "https://same.example"}) {
		t.Fatalf("link run targets: %v", d.LinkTargets[in.Links])
	}
	if in.Spans[0].LinkIndex != 0 || in.Spans[2].LinkIndex != 1 {
		t.Fatalf("repeated links share a run index: %+v", in.Spans)
	}
}

func TestParseListsNestedAndTasks(t *testing.T) {
	t.Parallel()
	d := Parse("- one\n  - nested\n- [x] done\n- [ ] todo\n\n3. three\n4. four\n")
	if len(d.Blocks) != 2 {
		t.Fatalf("blocks = %d, want 2", len(d.Blocks))
	}
	ul := d.Blocks[0]
	if ul.Kind != List || ul.Ordered || !ul.Tight || len(ul.Items) != 3 {
		t.Fatalf("bullets: %+v", ul)
	}
	first := ul.Items[0]
	if len(first.Blocks) != 2 || first.Blocks[0].Text.Plain() != "one" || first.Blocks[1].Kind != List || first.Blocks[1].Items[0].Blocks[0].Text.Plain() != "nested" {
		t.Errorf("nested list: %+v", first.Blocks)
	}
	if it := ul.Items[1]; !it.Task || !it.Done || it.Blocks[0].Text.Plain() != "done" {
		t.Errorf("done task: %+v", it)
	}
	if it := ul.Items[2]; !it.Task || it.Done || it.Blocks[0].Text.Plain() != "todo" {
		t.Errorf("open task: %+v", it)
	}
	ol := d.Blocks[1]
	if ol.Kind != List || !ol.Ordered || ol.Start != 3 || len(ol.Items) != 2 || ol.Line != 5 {
		t.Errorf("numbered: %+v", ol)
	}
}

func TestParseCodeQuoteRuleTableImage(t *testing.T) {
	t.Parallel()
	src := "> quoted *text*\n>\n> > deeper\n\n```go\nfunc main() {}\n```\n\n    indented\n\n---\n\n| Name | Count |\n|:-----|------:|\n| a | `1` |\n| b |\n\n![logo](img/logo.png)\n\n<div>\nraw\n</div>\n"
	d := Parse(src)
	kinds := []Kind{}
	for _, b := range d.Blocks {
		kinds = append(kinds, b.Kind)
	}
	if want := []Kind{Quote, Code, Code, Rule, Table, Image, HTML}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	q := d.Blocks[0]
	if len(q.Blocks) != 2 || q.Blocks[0].Text.Plain() != "quoted text" || q.Blocks[1].Kind != Quote {
		t.Errorf("quote: %+v", q.Blocks)
	}
	code := d.Blocks[1]
	if code.Lang != "go" || !reflect.DeepEqual(code.Lines, []string{"func main() {}"}) || len(code.Spans) != 1 || len(code.Spans[0]) == 0 {
		t.Errorf("fenced go: %q %q %v", code.Lang, code.Lines, code.Spans)
	}
	if ind := d.Blocks[2]; ind.Lang != "" || !reflect.DeepEqual(ind.Lines, []string{"indented"}) || ind.Spans != nil {
		t.Errorf("indented code: %+v", ind)
	}
	tb := d.Blocks[4]
	if !reflect.DeepEqual(tb.Align, []Align{AlignLeft, AlignRight}) || len(tb.Head) != 2 || tb.Head[1].Plain() != "Count" || len(tb.Rows) != 2 {
		t.Fatalf("table: %+v", tb)
	}
	if tb.Rows[0][1].Spans[0] != (Span{Text: "1", Style: Mono}) || tb.Rows[1][0].Plain() != "b" {
		t.Errorf("table rows: %+v", tb.Rows)
	}
	if img := d.Blocks[5]; img.Src != "img/logo.png" || img.Alt != "logo" {
		t.Errorf("image: %+v", img)
	}
	if h := d.Blocks[6]; !reflect.DeepEqual(h.Lines, []string{"<div>", "raw", "</div>"}) {
		t.Errorf("html: %q", h.Lines)
	}
}

func TestParseUnknownFenceLanguageIsPlain(t *testing.T) {
	t.Parallel()
	d := Parse("```nosuchlang\nx\n```\n\n```sh\necho hi\n```\n")
	if d.Blocks[0].Spans != nil {
		t.Errorf("unknown language highlighted: %v", d.Blocks[0].Spans)
	}
	if d.Blocks[1].Lang != "sh" {
		t.Errorf("lang = %q", d.Blocks[1].Lang)
	}
}

func TestParseEmptyAndInlineImage(t *testing.T) {
	t.Parallel()
	if d := Parse(""); len(d.Blocks) != 0 {
		t.Errorf("empty: %+v", d.Blocks)
	}
	d := Parse("before ![pic](a.png) after\n")
	if d.Blocks[0].Kind != Paragraph || d.Blocks[0].Text.Plain() != "before [pic] after" {
		t.Errorf("inline image: %+v", d.Blocks[0])
	}
}

func TestParseFootnotes(t *testing.T) {
	t.Parallel()
	d := Parse("A reference[^source] in prose.\n\n[^source]: Note text.\n")
	if got := d.Blocks[0].Text.Spans; len(got) < 2 || got[1] != (Span{Text: "1", Style: Small, Link: "#fn-1"}) {
		t.Fatalf("reference: %+v", got)
	}
	if refs := d.Blocks[0].Text.Refs; !reflect.DeepEqual(refs, []string{"fnref-1-0"}) {
		t.Fatalf("reference anchors: %v", refs)
	}
	if len(d.Footnotes) != 1 || d.Footnotes[0].Index != 1 || len(d.Footnotes[0].Blocks) != 1 || d.Footnotes[0].Blocks[0].Text.Plain() != "Note text.↩" {
		t.Fatalf("footnotes: %+v", d.Footnotes)
	}
	back := d.Footnotes[0].Blocks[0].Text.Spans
	if back[len(back)-1] != (Span{Text: "↩", Link: "#fnref-1-0"}) {
		t.Errorf("back link: %+v", back)
	}
}

func TestParseGitHubAlerts(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"NOTE", "TIP", "IMPORTANT", "WARNING", "CAUTION"} {
		t.Run(kind, func(t *testing.T) {
			d := Parse("> [!" + kind + "]\n> Keep this text.\n")
			if len(d.Blocks) != 1 || d.Blocks[0].Kind != Alert || d.Blocks[0].Alert != kind || len(d.Blocks[0].Blocks) != 1 || d.Blocks[0].Blocks[0].Text.Plain() != "Keep this text." {
				t.Fatalf("alert = %+v", d.Blocks)
			}
		})
	}
	if got := Parse("> [!BOGUS]\n> Text\n").Blocks[0].Kind; got != Quote {
		t.Errorf("unknown alert should remain a quote, got %v", got)
	}
}

func TestParseHarmlessInlineHTMLAndKeepsUnknownSource(t *testing.T) {
	t.Parallel()
	d := Parse("Keys: <kbd>Cmd</kbd><sub>2</sub><sup>x</sup><br> next <script>run()</script>\n")
	in := d.Blocks[0].Text
	if got, want := in.Plain(), "Keys: Cmd2x\n next <script>run()</script>"; got != want {
		t.Fatalf("inline HTML text = %q, want %q", got, want)
	}
	foundSubtle := false
	for _, sp := range in.Spans {
		foundSubtle = foundSubtle || sp.Style&Subtle != 0
	}
	if !foundSubtle {
		t.Errorf("unknown HTML source was not marked subtle: %+v", in.Spans)
	}
}

func TestParseHTMLImageAndDetails(t *testing.T) {
	t.Parallel()
	d := Parse("<img src=photo.png alt=Portrait>\n\n<details>\n<summary>More</summary>\nBody with <kbd>key</kbd>.\n</details>\n")
	if len(d.Blocks) != 2 || d.Blocks[0].Kind != Image || d.Blocks[0].Src != "photo.png" || d.Blocks[0].Alt != "Portrait" {
		t.Fatalf("HTML image: %+v", d.Blocks)
	}
	if b := d.Blocks[1]; b.Kind != HTML || !b.HTMLDetails || b.Summary.Plain() != "More" || b.Text.Plain() != "Body with key." {
		t.Errorf("expanded details: %+v", b)
	}
	unsafe := Parse("<script>alert(1)</script>\n").Blocks[0]
	if unsafe.Kind != HTML || !strings.Contains(unsafe.Text.Plain(), "<script>") {
		t.Errorf("unknown HTML must remain visible source: %+v", unsafe)
	}
}

// A <details> block is cut where its tags are, whatever letters it has:
// some take other bytes in lower case.
func TestHTMLDetailsKeepsItsText(t *testing.T) {
	t.Parallel()
	summary, body, ok := htmlDetails("<DETAILS><Summary>İİ ȺȺ</summary>ȺȺȺ text İ</Details>")
	if !ok || summary != "İİ ȺȺ" || body != "ȺȺȺ text İ" {
		t.Fatalf("summary %q, body %q, %v", summary, body, ok)
	}
	if _, _, ok := htmlDetails("</details><details><summary>a</summary>"); ok {
		t.Fatal("a block that closes before it opens")
	}
}
