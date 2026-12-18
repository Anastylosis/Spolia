package input

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	in := `# albums
https://bunkr.cr/a/one

https://gofile.io/d/two password=s3cret
  https://pixeldrain.com/l/three
`
	links, err := Parse(strings.NewReader(in), "links.txt")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(links) != 3 {
		t.Fatalf("got %d links, want 3", len(links))
	}
	if links[1].URL != "https://gofile.io/d/two" || links[1].Options.Password != "s3cret" {
		t.Errorf("link 2 = %+v", links[1])
	}
	if links[2].From != "links.txt:5" {
		t.Errorf("From = %q, want links.txt:5", links[2].From)
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{"https://x.test/a nope", "https://x.test/a color=red", "/srv/videos", "bunkr.cr/a/x"} {
		if _, err := Parse(strings.NewReader(in), "f"); err == nil {
			t.Errorf("Parse(%q) = nil error", in)
		}
	}
}

func TestDedupe(t *testing.T) {
	kept, dropped := Dedupe([]Link{{URL: "a"}, {URL: "b"}, {URL: "a"}})
	if len(kept) != 2 || dropped != 1 {
		t.Errorf("kept %d, dropped %d; want 2 and 1", len(kept), dropped)
	}
}
