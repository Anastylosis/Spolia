package all

import (
	"os"
	"sort"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

// Every handler directory under site/ must be registered here, or programs
// importing this package silently lose a site.
func TestRegistersEverySitePackage(t *testing.T) {
	entries, err := os.ReadDir("..")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != "all" {
			dirs = append(dirs, e.Name())
		}
	}
	var names []string
	for _, s := range site.List() {
		names = append(names, s.Name())
	}
	sort.Strings(names)
	if len(names) != len(dirs) {
		t.Errorf("registered %v, but site/ has handler packages %v", names, dirs)
	}
}
