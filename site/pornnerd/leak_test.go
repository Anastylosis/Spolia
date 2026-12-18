package pornnerd

import (
	"bytes"
	"context"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/internal/run"
	"github.com/Anastylosis/Spolia/internal/state"
	"github.com/Anastylosis/Spolia/site"
)

// A whole run, with debug logs, records and state, must not write the login
// anywhere.
func TestRunDoesNotLeakLogin(t *testing.T) {
	f := newFake(t, standardPages())
	p := f.handler()

	var logs bytes.Buffer
	log.SetOutput(&logs)
	log.SetFlags(0)
	defer log.SetOutput(os.Stderr)

	out := t.TempDir()
	statePath := filepath.Join(t.TempDir(), "state.db")
	st, err := state.Open(statePath)
	if err != nil {
		t.Fatal(err)
	}
	r := &run.Runner{
		Engine: engine.Engine{OutputDir: out, HTTPClient: f.ts.Client(), Records: true, Retry: engine.RetryPolicy{BaseDelay: time.Millisecond}},
		Match:  func(string) site.Site { return p },
		State:  st,
		New:    true,
	}
	links := []input.Link{{URL: f.ts.URL + "/members/new/"}, {URL: f.ts.URL + "/members/new/videos.php?action=view&id=404"}}
	res := r.Run(context.Background(), links)
	_ = st.Close()
	if res[0].Status != run.Done || res[0].Downloaded != 3 {
		t.Fatalf("run: %s, %d downloaded, %v", res[0].Status, res[0].Downloaded, res[0].Err)
	}

	check := func(where string, data []byte) {
		for _, secret := range []string{testPass, testUser + ":", "Basic "} {
			if bytes.Contains(data, []byte(secret)) {
				t.Errorf("%s contains %q", where, secret)
			}
		}
	}
	check("debug log", logs.Bytes())
	for _, l := range res {
		if l.Err != nil {
			check("error", []byte(l.Err.Error()))
		}
	}
	data, _ := os.ReadFile(statePath)
	check("state", data)
	_ = filepath.WalkDir(out, func(path string, d fs.DirEntry, _ error) error {
		if !d.IsDir() && strings.HasSuffix(path, ".json") {
			b, _ := os.ReadFile(path)
			check(path, b)
		}
		return nil
	})
}
