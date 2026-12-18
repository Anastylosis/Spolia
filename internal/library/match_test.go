package library

import (
	"testing"
)

// Performers and titles are invented; keep them that way.

func scene(id, title, performer, basename string, size int64) Entry {
	return Entry{
		ID: id, Title: title,
		Performers: []string{performer},
		Files:      []File{{Basename: basename, Size: size}},
	}
}

func testIndex() *Index {
	return NewIndex([]Entry{
		scene("1", "Rainy Day at the Lighthouse", "Jane Example", "a.mp4", 1234567),
		scene("2", "Meet Me by the Old Clock Tower", "Ada Placeholder", "b.mp4", 0),
		scene("3", "Your Step-Aunt's Pottery Class Takes an Unexpected Turn", "Ada Placeholder", "c.mp4", 0),
		scene("4", "Let's Paint the Fence", "Ada Placeholder", "d.mp4", 0),
		scene("5", "The Secret Recipe Box", "Jane Example", "e.mp4", 0),
		scene("6", "", "Ada Placeholder", "2021-05-13_Ada.Placeholder-Back.To.The.Garden.Party_1080p.mp4", 0),
		scene("7", "Moonlit Picnic", "Ada Placeholder", "f.mp4", 0),
		scene("8", "Café Crème Brûlée", "Jane Example", "g.mp4", 0),
		scene("9", "Lantern Festival Night", "Other Person", "h.mp4", 0),
		scene("10", "Grandma's Quilting Circle Gets Competitive", "Jane Example", "i.mp4", 0),
		scene("11", "What Your Mother's Gardener Planted", "Jane Example", "j.mp4", 0),
		scene("12", "Sunday Brunch & Board Games", "Jane Example", "k.mp4", 0),
	}, func(s *Entry) bool { return s.Performers[0] != "Other Person" })
}

func TestMatch(t *testing.T) {
	ix := testIndex()
	cases := []struct {
		name string
		size int64
		want Verdict
	}{
		{"whatever.mp4", 1234567, Have},
		{"Jane Example_Rainy-Day-at-the-Lighthouse.mp4", 0, Have},
		{"MeetMebytheOldClockTower.mp4", 0, Have},
		{"[example.com]Let's Paint the Fence.mp4", 0, Have},
		{"Let&#39;s Paint the Fence.mp4", 0, Have},
		{"Lets+Paint+the+Fence+-+SDwm.mp4", 0, Have},
		{"Ada Placeholder - Moonlit Picnic - 1080.mp4", 0, Have},
		{"13-05-2021 Back to the garden party..mp4", 0, Have},
		{"cafe creme brulee 4K.mkv", 0, Have},
		{"1080p HD Your StepAunts Pottery Class Takes an Unexpected.mp4", 0, Maybe},
		{"Jane Example - the secret recipe box part 2.mp4", 0, Maybe},
		{"Jane Example - rainy day at the lighthouse again.mp4", 0, Maybe},
		{"Jane Example - nothing like this.mp4", 0, Missing},
		{"Picnic.mp4", 0, Missing},
		{"Moonlit-Picnic-GLlzR2JA.mp4", 0, Have},
		{"2021:07:13 Moonlit Picnic_1080p.mp4", 0, Have},
		{"15-12-22 Moonlit Picnic.mp4", 0, Have},
		{"404p HQ Moonlit Picnic.mov", 0, Have},
		{"1Rainy-Day-at-the-Lighthouse.mp4", 0, Have},
		{"Sunday-Brunch-amp-Board-Games.mp4", 0, Have},
		{"Quilting Circle Gets Competitive.mp4", 0, Maybe},
		{"What-Your-1-s-Gardener-Planted.mp4", 0, Maybe},
		{"Your-Grandma-s-Quilting-Circle.mp4", 0, Maybe},
		{"Lantern Festival Night.mp4", 0, Have},           // exact matches ignore scope
		{"Lantern Festival Night part 2.mp4", 0, Missing}, // out of scope for maybe
		{"Lantern Festival.mp4", 0, Missing},              // out of scope for maybe
	}
	for _, c := range cases {
		if got := ix.Match(c.name, c.size); got.Verdict != c.want {
			t.Errorf("%q: got %v (%s), want %v", c.name, got.Verdict, got.How, c.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"Back.To.The.Garden_720p.mp4":    "back to the garden",
		"[shop.example.com] Hello There": "hello there",
		"Step-Mom's Day Off":             "moms day off",
		"Stepdads Workshop":              "dads workshop",
		"2020-01-02_Some.Title.wmv":      "some title",
		"Garden-Party-QBRttCT0.mp4":      "garden party",
		"Garden-Party-Tonights.mp4":      "garden party tonights",
	}
	for in, want := range cases {
		if got := normalize(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsVideo(t *testing.T) {
	for name, want := range map[string]bool{"a.MP4": true, "b.wmv": true, "cover.jpg": false, "notes.txt": false} {
		if IsVideo(name) != want {
			t.Errorf("IsVideo(%q) != %v", name, want)
		}
	}
}
