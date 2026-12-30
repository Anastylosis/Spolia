package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	cove "github.com/Anastylosis/cove-go"
	stash "github.com/Anastylosis/stash-go"
	"github.com/spf13/cobra"

	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/internal/state"
	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

// newCommands builds the subcommands. code and ran are shared with execute,
// which turns errors into exit codes and JSON.
func newCommands(stdin io.Reader, stdout, stderr io.Writer, code *int, ran *bool) []*cobra.Command {
	return []*cobra.Command{
		newConfigCmd(stdout, stderr),
		newDoctorCmd(stdout, stderr, code, ran),
		newFollowCmd(stdin, stderr),
		newUnfollowCmd(stderr, code),
		newFollowingCmd(stdout, stderr),
		newSyncCmd(stdin, stdout, stderr, code, ran),
		newMCPCmd(stderr),
	}
}

func quiet(c *cobra.Command) *cobra.Command {
	c.SilenceUsage, c.SilenceErrors = true, true
	return c
}

func newConfigCmd(stdout, stderr io.Writer) *cobra.Command {
	configCmd := quiet(&cobra.Command{Use: "config", Short: "Write or locate the config file"})
	configInit := quiet(&cobra.Command{
		Use:   "init",
		Short: "Write a commented starter config file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := config.Path()
			if err != nil {
				return err
			}
			force, _ := cmd.Flags().GetBool("force")
			if _, err := os.Stat(path); err == nil && !force {
				return usageError{fmt.Errorf("%s already exists; pass --force to replace it", path)}
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(path, config.Example, 0o600); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(stdout, path)
			_, _ = fmt.Fprintln(stderr, "Wrote a starter config. Uncomment what you need; logins and library settings are near the end.")
			return nil
		},
	})
	configInit.Flags().Bool("force", false, "replace an existing config file")
	configPath := quiet(&cobra.Command{
		Use:   "path",
		Short: "Print the config file's path and whether it exists",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			path, err := config.Path()
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(stdout, path)
			if _, err := os.Stat(path); err != nil {
				_, _ = fmt.Fprintln(stderr, "(not there yet: spolia config init writes one)")
			}
			return nil
		},
	})
	configCmd.AddCommand(configInit, configPath)

	return configCmd
}

func newDoctorCmd(stdout, stderr io.Writer, code *int, ran *bool) *cobra.Command {
	doctor := quiet(&cobra.Command{
		Use:   "doctor",
		Short: "Check the config, folders, state, cookies, logins and library",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			*ran = true
			ok, err := runDoctor(cmd, stdout, stderr)
			if err != nil {
				return err
			}
			if !ok {
				*code = exitFailure
				return errors.New("some checks failed")
			}
			return nil
		},
	})
	doctor.Flags().String("format", "text", "report format: text or json")
	doctor.Flags().String("state", "", "the state file to check")

	return doctor
}

func newFollowCmd(stdin io.Reader, stderr io.Writer) *cobra.Command {
	follow := quiet(&cobra.Command{
		Use:   "follow <url>... [-i FILE]",
		Short: "Add links to the follow list that spolia sync fetches",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openFollowState(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			if back, _ := cmd.Flags().GetBool("take-back"); back {
				return takeBack(cmd, st, args, stderr)
			}
			links, err := followLinks(cmd, args, stdin)
			if err != nil {
				return usageError{err}
			}
			if len(links) == 0 {
				return usageError{errors.New("no links given")}
			}
			for _, l := range links {
				if site.Match(l.URL) == nil {
					return usageError{fmt.Errorf("%s: no site handler matches this URL", l.URL)}
				}
				if err := st.Follow(l.URL, lineFor(l)); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(stderr, "Following %s\n", l.URL)
			}
			return nil
		},
	})
	follow.Flags().StringArrayP("input", "i", nil, "read links from a file, one per line ('-' for stdin)")
	follow.Flags().String("password", "", "album password to keep with the links")
	follow.Flags().Bool("take-back", false, "follow links again that an AI app took off the list, with their passwords")
	follow.Flags().String("state", "", "the state file that holds the follow list")

	return follow
}

func takeBack(cmd *cobra.Command, st *state.DB, args []string, stderr io.Writer) error {
	if len(args) == 0 || cmd.Flags().Changed("input") || cmd.Flags().Changed("password") {
		return usageError{errors.New("--take-back takes only links, as `spolia following --unfollowed` lists them")}
	}
	list, err := st.SetAsides()
	if err != nil {
		return err
	}
	for _, u := range args {
		i := slices.IndexFunc(list, func(a state.Aside) bool { return a.URL == u })
		if i < 0 {
			return usageError{fmt.Errorf("%s: not among what `spolia following --unfollowed` lists", u)}
		}
		if err := st.PutBack(list[i]); err != nil {
			return fmt.Errorf("%s: %w", u, err)
		}
		_, _ = fmt.Fprintf(stderr, "Following %s\n", u)
	}
	return nil
}

func newUnfollowCmd(stderr io.Writer, code *int) *cobra.Command {
	unfollow := quiet(&cobra.Command{
		Use:   "unfollow <url>...",
		Short: "Remove links from the follow list",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openFollowState(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			missing := 0
			for _, u := range args {
				ok, err := st.Unfollow(u)
				if err != nil {
					return err
				}
				if !ok {
					missing++
					_, _ = fmt.Fprintf(stderr, "Not followed: %s\n", u)
					continue
				}
				_, _ = fmt.Fprintf(stderr, "Unfollowed %s\n", u)
			}
			if missing > 0 {
				*code = exitFailure
				return fmt.Errorf("%d of %d links were not on the follow list", missing, len(args))
			}
			return nil
		},
	})
	unfollow.Flags().String("state", "", "the state file that holds the follow list")

	return unfollow
}

func newFollowingCmd(stdout, stderr io.Writer) *cobra.Command {
	following := quiet(&cobra.Command{
		Use:   "following",
		Short: "List the follow list, with each link's last clean run",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := openFollowState(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			format, _ := cmd.Flags().GetString("format")
			if gone, _ := cmd.Flags().GetBool("unfollowed"); gone {
				return listUnfollowed(st, format, stdout, stderr)
			}
			list, err := st.Follows()
			if err != nil {
				return err
			}
			if format == "json" {
				return writeFollowing(stdout, list)
			}
			for _, f := range list {
				last := "never finished"
				if !f.LastDone.IsZero() {
					last = "last finished " + f.LastDone.Local().Format("2006-01-02 15:04")
				}
				if f.NotFoundRuns > 0 {
					last += fmt.Sprintf(", not found on the last %d runs", f.NotFoundRuns)
				}
				_, _ = fmt.Fprintf(stdout, "%s\t%s\n", f.URL, last)
			}
			if len(list) == 0 {
				_, _ = fmt.Fprintln(stderr, "Nothing followed yet: spolia follow <url>")
			}
			return nil
		},
	})
	following.Flags().String("format", "text", "text or json")
	following.Flags().Bool("unfollowed", false, "list instead what an AI app took off the list, which spolia follow --take-back brings back")
	following.Flags().String("state", "", "the state file that holds the follow list")

	return following
}

func listUnfollowed(st *state.DB, format string, stdout, stderr io.Writer) error {
	list, err := st.SetAsides()
	if err != nil {
		return err
	}
	if format == "json" {
		items := []followingJSON{}
		for _, a := range list {
			items = append(items, followingJSON{URL: a.URL, Added: a.Added.UTC().Format(time.RFC3339), Unfollowed: a.Removed.UTC().Format(time.RFC3339)})
		}
		return writeFollowingItems(stdout, items)
	}
	for _, a := range list {
		_, _ = fmt.Fprintf(stdout, "%s\tunfollowed %s\n", a.URL, a.Removed.Local().Format("2006-01-02 15:04"))
	}
	if len(list) == 0 {
		_, _ = fmt.Fprintln(stderr, "Nothing to take back.")
	}
	return nil
}

func newSyncCmd(stdin io.Reader, stdout, stderr io.Writer, code *int, ran *bool) *cobra.Command {
	sync := quiet(&cobra.Command{
		Use:   "sync [flags]",
		Short: "Fetch what is new on every followed link (implies --new)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := openFollowState(cmd)
			if err != nil {
				return err
			}
			list, err := st.Follows()
			_ = st.Close()
			if err != nil {
				return err
			}
			if len(list) == 0 {
				return usageError{errors.New("the follow list is empty: spolia follow <url>")}
			}
			links, err := followedLinks(list)
			if err != nil {
				return err
			}
			_ = cmd.Flags().Set("new", "true")
			*code, err = download(cmd, nil, stdin, stdout, stderr, ran, links)
			return err
		},
	})
	addDownloadFlags(sync.Flags())

	return sync
}

func followedLinks(list []state.Followed) ([]input.Link, error) {
	var links []input.Link
	for _, f := range list {
		got, err := input.Parse(strings.NewReader(f.Line), "follow list")
		if err != nil {
			return nil, err
		}
		links = append(links, got...)
	}
	return links, nil
}

func openFollowState(cmd *cobra.Command) (*state.DB, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, configError{err}
	}
	own, _ := cmd.Flags().GetString("state")
	st, err := state.Open(statePath(own, cfg))
	if err != nil {
		return nil, configError{err}
	}
	return st, nil
}

func followLinks(cmd *cobra.Command, args []string, stdin io.Reader) ([]input.Link, error) {
	password, _ := cmd.Flags().GetString("password")
	if len(strings.Fields(password)) > 1 || strings.TrimSpace(password) != password {
		// The list keeps links as lines of a links file, which end an option there.
		return nil, errors.New("--password: the follow list cannot keep a password with spaces")
	}
	files, _ := cmd.Flags().GetStringArray("input")
	var links []input.Link
	for _, name := range files {
		r := stdin
		if name != "-" {
			fh, err := os.Open(name)
			if err != nil {
				return nil, err
			}
			defer func() { _ = fh.Close() }()
			r = fh
		}
		got, err := input.Parse(r, name)
		if err != nil {
			return nil, err
		}
		links = append(links, got...)
	}
	for _, a := range args {
		if err := input.Check(a); err != nil {
			return nil, err
		}
		links = append(links, input.Link{URL: a})
	}
	for i := range links {
		if links[i].Options.Password == "" {
			links[i].Options.Password = password
		}
	}
	return links, nil
}

// lineFor writes a link back as a links-file line.
func lineFor(l input.Link) string {
	if l.Options.Password != "" {
		return l.URL + " password=" + l.Options.Password
	}
	return l.URL
}

type followingJSON struct {
	URL          string `json:"url"`
	Added        string `json:"added"`
	LastDone     string `json:"lastDone,omitempty"`
	NotFoundRuns int    `json:"notFoundRuns,omitempty"`
	Unfollowed   string `json:"unfollowed,omitempty"`
}

func writeFollowing(w io.Writer, list []state.Followed) error {
	items := []followingJSON{}
	for _, f := range list {
		it := followingJSON{URL: f.URL, Added: f.Added.UTC().Format(time.RFC3339), NotFoundRuns: f.NotFoundRuns}
		if !f.LastDone.IsZero() {
			it.LastDone = f.LastDone.UTC().Format(time.RFC3339)
		}
		items = append(items, it)
	}
	return writeFollowingItems(w, items)
}

func writeFollowingItems(w io.Writer, items []followingJSON) error {
	return json.NewEncoder(w).Encode(envelope{FormatVersion: formatVersion, Command: "following", Type: "result", OK: true, Result: items})
}

type check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// runDoctor checks what a run needs, without downloading anything.
func runDoctor(cmd *cobra.Command, stdout, stderr io.Writer) (bool, error) {
	cfg, err := config.Load()
	if err != nil {
		return report(cmd, stdout, stderr, []check{{Name: "config", Detail: err.Error()}})
	}
	own, _ := cmd.Flags().GetString("state")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return report(cmd, stdout, stderr, setupChecks(ctx, cfg, setup{
		state: statePath(own, cfg), openState: state.Open, folder: writable,
		logins:  func() error { return configureSites(cfg, nil, nil) },
		noLogin: "not configured; Spolia will ask when a link needs it",
	}))
}

// setup is how setupChecks looks at what a look could change.
type setup struct {
	state     string
	openState func(string) (*state.DB, error)
	folder    func(string) error
	logins    func() error
	noLogin   string // about a site without a configured login
}

func setupChecks(ctx context.Context, cfg *config.Config, how setup) []check {
	var checks []check
	add := func(name string, err error, detail string) {
		c := check{Name: name, OK: err == nil, Detail: detail}
		if err != nil {
			c.Detail = err.Error()
		}
		checks = append(checks, c)
	}

	path, _ := config.Path()
	if _, statErr := os.Stat(path); statErr != nil {
		add("config", nil, path+" (not there; defaults in use)")
	} else {
		add("config", nil, path)
	}
	for _, n := range cfg.Notices {
		add("config notice", nil, n)
	}

	if _, err := configLayout(cfg); err != nil {
		add("layout", err, "")
	}
	if err := cfg.MCP.Check(); err != nil {
		add("mcp", err, "")
	} else if len(cfg.MCP.Allow) > 0 {
		add("mcp", nil, "AI apps may also change: "+strings.Join(cfg.MCP.Allow, ", "))
	}

	add("output folder", how.folder(cfg.DownloadDir), cfg.DownloadDir)

	if st, err := how.openState(how.state); err != nil {
		add("state", err, "")
	} else {
		_ = st.Close()
		add("state", nil, how.state)
	}

	for _, name := range cfg.Cookies {
		fh, err := os.Open(config.ExpandPath(name))
		if err != nil {
			add("cookies", err, "")
			continue
		}
		c, err := kit.ParseCookies(fh)
		_ = fh.Close()
		if err == nil && len(c) == 0 {
			err = errors.New("no cookies that are still valid")
		}
		add("cookies", err, fmt.Sprintf("%s: %d cookies", name, len(c)))
	}

	if err := how.logins(); err != nil {
		add("logins", err, "")
	}
	for _, s := range site.List() {
		h, ok := s.(interface{ CheckLogin(context.Context) error })
		if !ok {
			continue
		}
		if _, configured := cfg.Logins[s.Name()]; !configured {
			add("login "+s.Name(), nil, how.noLogin)
			continue
		}
		add("login "+s.Name(), h.CheckLogin(ctx), "the members area accepted the login")
	}

	lc := cfg.Library
	switch lc.Source {
	case "":
	case "stash", "cove":
		if lc.Source == "stash" && lc.Stash.URL == "" || lc.Source == "cove" && lc.Cove.URL == "" {
			add("library", fmt.Errorf("library.source is %s, but library.%s.url is not set", lc.Source, lc.Source), "")
		}
	default:
		dir := config.ExpandPath(lc.Source)
		fi, err := os.Stat(dir)
		if err == nil && !fi.IsDir() {
			err = fmt.Errorf("%s is not a folder", dir)
		}
		add("library folder", err, dir)
	}
	if lc.Stash.URL != "" {
		var opts []stash.Option
		if k := envValue(lc.Stash.APIKeyEnv); k != "" {
			opts = append(opts, stash.WithAPIKey(k))
		}
		add("library stash", stash.NewClient(lc.Stash.URL, opts...).Ping(ctx), lc.Stash.URL)
	}
	if lc.Cove.URL != "" {
		var opts []cove.Option
		switch {
		case lc.Cove.Username != "":
			opts = append(opts, cove.WithLogin(lc.Cove.Username, envValue(lc.Cove.PasswordEnv)))
		case lc.Cove.APITokenEnv != "":
			opts = append(opts, cove.WithAPIToken(envValue(lc.Cove.APITokenEnv)))
		}
		_, err := cove.NewClient(lc.Cove.URL, opts...).Status(ctx)
		add("library cove", err, lc.Cove.URL)
	}
	return checks
}

func writable(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".spolia-doctor-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

func report(cmd *cobra.Command, stdout, stderr io.Writer, checks []check) (bool, error) {
	ok := true
	for _, c := range checks {
		ok = ok && c.OK
	}
	if f, _ := cmd.Flags().GetString("format"); f == "json" {
		var e *jsonError
		if !ok {
			e = &jsonError{Code: "error", Message: "some checks failed"}
		}
		return ok, json.NewEncoder(stdout).Encode(envelope{FormatVersion: formatVersion, Command: "doctor", Type: "result", OK: ok, Result: checks, Error: e})
	}
	for _, c := range checks {
		mark := "✓"
		if !c.OK {
			mark = "✗"
		}
		_, _ = fmt.Fprintf(stderr, "%s %-14s %s\n", mark, c.Name, c.Detail)
	}
	return ok, nil
}
