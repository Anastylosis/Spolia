package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLibraryServers(t *testing.T) {
	for _, tt := range []struct{ yaml, want, err string }{
		{"source: stash\nstash: {url: u}", "stash", ""},
		{"source: [all]\ncove: {url: u}\nservers:\n  b: {type: stash, url: u, api_key_env: K}\n  a: {type: cove, url: u, username: me, password_env: P}", "cove,a,b", ""},
		{"servers:\n  a: {url: u}", "", "a.type"},
		{"servers:\n  a:", "", "a.type"},
		{"servers:\n  a: {type: cove}", "", "a.url"},
		{"servers:\n  all: {type: cove, url: u}", "", "meaning of its own"},
		{"servers:\n  \"a,b\": {type: cove, url: u}", "", "cannot be a name"},
		{"servers:\n  a: {type: cove, url: u, api_key_env: K}", "", "a Cove takes"},
		{"servers:\n  a: {type: stash, url: u, api_token_env: K}", "", "a Stash takes"},
	} {
		var lc LibraryConfig
		if err := yaml.Unmarshal([]byte(tt.yaml), &lc); err != nil {
			t.Fatalf("%s: %v", tt.yaml, err)
		}
		err := lc.Check()
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%s: err = %v, want %q", tt.yaml, err, tt.err)
			}
			continue
		}
		var names []string
		for _, s := range lc.All() {
			names = append(names, s.Name)
		}
		if got := strings.Join(names, ","); err != nil || got != tt.want {
			t.Errorf("%s: %s, %v; want %s", tt.yaml, got, err, tt.want)
		}
	}
}
