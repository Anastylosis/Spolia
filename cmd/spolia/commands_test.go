package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Anastylosis/Spolia/internal/config"
)

func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	if runtime.GOOS == "windows" {
		t.Setenv("AppData", filepath.Join(dir, "cfg"))
		t.Setenv("LocalAppData", filepath.Join(dir, "data"))
		t.Setenv("USERPROFILE", dir)
	}
	return dir
}

func cli(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := execute(args, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestConfigInitAndPath(t *testing.T) {
	isolate(t)
	code, path, _ := cli(t, "config", "path")
	path = strings.TrimSpace(path)
	if code != 0 || !strings.HasSuffix(filepath.ToSlash(path), "spolia/config.yaml") {
		t.Fatalf("config path: %d %q", code, path)
	}
	if code, _, stderr := cli(t, "config", "init"); code != 0 {
		t.Fatalf("config init: %d %s", code, stderr)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config init wrote nothing at %s", path)
	}
	if code, _, _ := cli(t, "config", "init"); code == 0 {
		t.Error("config init over an existing file must refuse without --force")
	}
	if code, _, _ := cli(t, "config", "init", "--force"); code != 0 {
		t.Error("config init --force must replace the file")
	}
}

func TestFollowList(t *testing.T) {
	isolate(t)
	if code, _, stderr := cli(t, "follow", "https://bunkr.cr/a/abc", "https://kemono.cr/patreon/user/1"); code != 0 {
		t.Fatalf("follow: %d %s", code, stderr)
	}
	if code, _, _ := cli(t, "follow", "https://example.invalid/x"); code == 0 {
		t.Error("following an unsupported link must fail")
	}
	code, out, _ := cli(t, "following", "--format", "json")
	var env struct {
		Result []struct{ URL string } `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || code != 0 || len(env.Result) != 2 {
		t.Fatalf("following: %d %q %v", code, out, err)
	}
	if code, _, _ := cli(t, "unfollow", "https://bunkr.cr/a/abc"); code != 0 {
		t.Error("unfollow of a followed link failed")
	}
	if code, _, _ := cli(t, "unfollow", "https://bunkr.cr/a/abc"); code == 0 {
		t.Error("unfollow of a link not followed must fail")
	}
	_, out, _ = cli(t, "following")
	if strings.Contains(out, "bunkr") || !strings.Contains(out, "kemono") {
		t.Errorf("following after unfollow: %q", out)
	}
}

func TestSyncWithEmptyList(t *testing.T) {
	isolate(t)
	if code, _, stderr := cli(t, "sync"); code == 0 || !strings.Contains(stderr, "follow list is empty") {
		t.Errorf("sync with nothing followed: %d %q", code, stderr)
	}
}

func TestDoctor(t *testing.T) {
	dir := isolate(t)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Dir(path)
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	cookies := filepath.Join(dir, "cookies.txt")
	_ = os.WriteFile(cookies, []byte(".instagram.com\tTRUE\t/\tTRUE\t1000\tsessionid\told\n"), 0o600)
	body := "download_dir: " + filepath.ToSlash(filepath.Join(dir, "dl")) + "\ncookies:\n  - " + filepath.ToSlash(cookies) + "\n"
	if err := os.WriteFile(filepath.Join(cfg, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := cli(t, "doctor", "--format", "json")
	var env struct {
		OK     bool `json:"ok"`
		Result []struct {
			Name string
			OK   bool
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("doctor JSON: %v %q", err, out)
	}
	failed := map[string]bool{}
	for _, c := range env.Result {
		if !c.OK {
			failed[c.Name] = true
		}
	}
	if code == 0 || env.OK || !failed["cookies"] || len(failed) != 1 {
		t.Errorf("doctor: code %d ok %v failed %v; want only the expired cookies to fail", code, env.OK, failed)
	}

	attic := fakeCove(t)
	libs := "library:\n  source: [attic, stash]\n  servers:\n    attic: {type: cove, url: \"" + attic.URL + "\"}\n"
	_ = os.WriteFile(filepath.Join(cfg, "config.yaml"), []byte(libs), 0o600)
	if _, _, stderr := cli(t, "doctor"); !strings.Contains(stderr, "✓ library attic") || !strings.Contains(stderr, "library.stash.url is not set") {
		t.Errorf("doctor with libraries: %s", stderr)
	}
	_ = os.WriteFile(filepath.Join(cfg, "config.yaml"), []byte(strings.Replace(libs, "type: cove", "type: cov", 1)), 0o600)
	if code, _, stderr := cli(t, "doctor"); code == 0 || !strings.Contains(stderr, "library.servers.attic.type") {
		t.Errorf("doctor with a wrong type: %d %s", code, stderr)
	}

	_ = os.WriteFile(filepath.Join(cfg, "config.yaml"), []byte("a: 1\na: 2\n"), 0o600)
	if code, _, _ := cli(t, "doctor"); code == 0 {
		t.Error("doctor must fail on a config that does not parse")
	}
}
