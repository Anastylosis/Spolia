// Command spolia downloads whole albums from file hosts and archives creator
// pages. Usage is documented in docs/usage.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/internal/run"
	"github.com/Anastylosis/Spolia/internal/state"
	"github.com/Anastylosis/Spolia/layout"
	"github.com/Anastylosis/Spolia/site"
	sitegofile "github.com/Anastylosis/Spolia/site/gofile"
	"github.com/Anastylosis/Spolia/site/kit"

	_ "github.com/Anastylosis/Spolia/site/all"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// Exit codes match FSS.
const (
	exitOK          = 0
	exitFailure     = 1
	exitInterrupted = 3
)

const defaultMaxConnections = 8

// usageError marks invalid input, reported as invalid_args.
type usageError struct{ error }

type configError struct{ error }

type libraryError struct{ error }

func main() {
	kit.Agent = "Spolia/" + version + " (+https://github.com/Anastylosis/Spolia)"
	os.Exit(execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func execute(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	code := exitOK
	ran := false
	rootCmd := &cobra.Command{
		Use:   "spolia [flags] <url>...",
		Short: "Download whole albums from file hosts and archive creator pages",
		CompletionOptions: cobra.CompletionOptions{
			HiddenDefaultCmd: true,
		},
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			code, err = download(cmd, args, stdin, stdout, stderr, &ran, nil)
			return err
		},
	}
	rootCmd.Version = version + " (" + commit + ", " + date + ")"
	rootCmd.SetArgs(args)
	rootCmd.SetIn(stdin)
	rootCmd.SetOut(stdout)
	rootCmd.SetErr(stderr)

	f := rootCmd.Flags()
	addDownloadFlags(f)
	rootCmd.Args = cobra.ArbitraryArgs
	rootCmd.AddCommand(newCommands(stdin, stdout, stderr, &code, &ran)...)

	if err := rootCmd.Execute(); err != nil {
		if !ran {
			code = exitFailure
			if v, _ := f.GetString("format"); v == "json" || wantsJSON(args) {
				writeJSONError(stdout, err)
			}
		}
		_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
	}
	return code
}

// wantsJSON finds --format json in raw arguments, for errors cobra raises
// before flags are parsed.
func wantsJSON(args []string) bool {
	for i, a := range args {
		if a == "--format=json" || (a == "--format" && i+1 < len(args) && args[i+1] == "json") {
			return true
		}
	}
	return false
}

// download runs the links in args, or preset when it is not nil.
func download(cmd *cobra.Command, args []string, stdin io.Reader, stdout, stderr io.Writer, ran *bool, preset []input.Link) (int, error) {
	flags := cmd.Flags()
	format, _ := flags.GetString("format")
	if format != "text" && format != "json" {
		return exitFailure, usageError{fmt.Errorf("--format must be text or json, not %q", format)}
	}

	if verbosity, _ := flags.GetCount("debug"); verbosity > 0 {
		log.SetOutput(stderr)
		log.SetFlags(log.Ltime)
	} else {
		log.SetOutput(io.Discard)
	}

	cfg, err := config.Load()
	if err != nil {
		return exitFailure, configError{fmt.Errorf("load config: %w", err)}
	}
	for _, n := range cfg.Notices {
		_, _ = fmt.Fprintln(stderr, "Notice:", n)
	}
	if err := applyFlags(cmd, cfg); err != nil {
		return exitFailure, usageError{err}
	}
	lay := layout.Layout{Host: cfg.Layout.Host, Creator: cfg.Layout.Creator, Studio: cfg.Layout.Studio}
	if err := lay.Validate(); err != nil {
		return exitFailure, usageError{err}
	}

	links, err := readLinks(cmd, args, stdin, cfg.Cookies, preset)
	if err != nil {
		return exitFailure, usageError{err}
	}
	if len(links) == 0 {
		return exitFailure, usageError{errors.New("no links given: pass URLs as arguments or with -i FILE")}
	}
	links, repeated := input.Dedupe(links)
	if repeated > 0 {
		_, _ = fmt.Fprintf(stderr, "Skipping %d repeated link(s).\n", repeated)
	}

	var ask *prompter
	if format == "text" && !readsStdin(cmd, args) {
		ask = newPrompter(stdin, stderr)
	}
	if err := configureSites(cfg, links, ask); err != nil {
		return exitFailure, configError{err}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dryRun, _ := flags.GetBool("dry-run")
	disp := newDisplay(stderr, isTerminal(stderr) && format == "text" && enableVT(stderr), dryRun, cfg.DownloadDir)
	if format == "json" {
		disp.json = newJSONWriter(stdout, cfg.DownloadDir)
	}

	var filter run.Filter
	missing, _ := flags.GetString("missing")
	fetchMaybe, _ := flags.GetBool("maybe")
	performer, _ := flags.GetString("performer")
	if missing == "" && (fetchMaybe || performer != "") {
		return exitFailure, usageError{errors.New("--maybe and --performer need --missing")}
	}
	if missing != "" {
		src, err := librarySource(missing, cfg.Library)
		if err != nil {
			return exitFailure, usageError{err}
		}
		if filter, err = missingFilter(ctx, src, cfg.Library, performer, fetchMaybe, stderr); err != nil {
			return exitFailure, libraryError{err}
		}
	}

	sel, err := selection(cmd)
	if err != nil {
		return exitFailure, usageError{err}
	}
	newOnly, _ := flags.GetBool("new")
	full, _ := flags.GetBool("full")
	st, err := openState(cmd, cfg, dryRun, stderr)
	if err != nil {
		return exitFailure, err
	}
	defer func() { _ = st.Close() }()

	maxConns, _ := flags.GetInt("max-connections")
	if maxConns <= 0 {
		maxConns = cfg.MaxConnections
	}
	if maxConns <= 0 {
		maxConns = defaultMaxConnections
	}

	r := &run.Runner{
		Engine: engine.Engine{
			OutputDir:     cfg.DownloadDir,
			Concurrency:   cfg.Concurrency,
			DownloadDelay: cfg.RequestDelay,
			Retry:         cliRetryPolicy(),
			HTTPClient:    cliHTTPClient(),
			NoResume:      cfg.NoResume,
			Layout:        lay,
			Records:       cfg.Records,
		},
		MaxConnections: maxConns,
		DryRun:         dryRun,
		Filter:         filter,
		Select:         sel,
		Events:         disp,
		State:          st,
		New:            newOnly,
		Full:           full,
		Filters:        filterKey(cmd),
	}
	*ran = true
	disp.start(len(links))
	results := r.Run(ctx, links)
	disp.finish(results)

	return exitCode(results), runError(results)
}

// openState opens the state the flags ask for; nil with --no-state.
func openState(cmd *cobra.Command, cfg *config.Config, dryRun bool, stderr io.Writer) (*state.DB, error) {
	flags := cmd.Flags()
	newOnly, _ := flags.GetBool("new")
	full, _ := flags.GetBool("full")
	noState, _ := flags.GetBool("no-state")
	switch {
	case full && !newOnly:
		return nil, usageError{errors.New("--full only changes --new")}
	case newOnly && noState:
		return nil, usageError{errors.New("--new needs the state; drop --no-state")}
	case noState:
		return nil, nil
	}
	path := cfg.State
	if v, _ := flags.GetString("state"); v != "" {
		path = v
	}
	if path == "" {
		path = config.DefaultStatePath()
	}
	path = config.ExpandPath(path)
	open := state.Open
	if dryRun {
		open = state.OpenReadOnly
	}
	st, err := open(path)
	if err != nil {
		if !newOnly {
			_, _ = fmt.Fprintf(stderr, "Notice: running without the state, so --new will not know this run: %v\n", err)
			return nil, nil
		}
		return nil, configError{err}
	}
	return st, nil
}

func selection(cmd *cobra.Command) (run.Select, error) {
	var sel run.Select
	flags := cmd.Flags()
	parse := func(name string) (time.Time, error) {
		v, _ := flags.GetString(name)
		if v == "" {
			return time.Time{}, nil
		}
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return t, fmt.Errorf("--%s wants a date like 2025-03-05, not %q", name, v)
		}
		return t, nil
	}
	var err error
	if sel.Since, err = parse("since"); err != nil {
		return sel, err
	}
	if sel.Until, err = parse("until"); err != nil {
		return sel, err
	}
	if !sel.Until.IsZero() {
		sel.Until = sel.Until.AddDate(0, 0, 1)
	}
	types, _ := flags.GetStringSlice("type")
	for _, t := range types {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "video" && t != "image" && t != "other" {
			return sel, fmt.Errorf("--type takes video, image or other, not %q", t)
		}
		if sel.Types == nil {
			sel.Types = map[string]bool{}
		}
		sel.Types[t] = true
	}
	return sel, nil
}

// filterKey names every option that changes which files a run fetches.
func filterKey(cmd *cobra.Command) string {
	var parts []string
	for _, name := range []string{"since", "until", "type", "missing", "maybe", "performer", "thumbnails", "kemono-thumbnails", "quality"} {
		if f := cmd.Flags().Lookup(name); f != nil && f.Changed {
			parts = append(parts, name+"="+f.Value.String())
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

func applyFlags(cmd *cobra.Command, cfg *config.Config) error {
	flags := cmd.Flags()
	if v, _ := flags.GetString("output"); v != "" {
		cfg.DownloadDir = config.ExpandPath(v)
	}
	if v, _ := flags.GetInt("concurrency"); v > 0 {
		cfg.Concurrency = v
	}
	if v, _ := flags.GetString("request-delay"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("invalid --request-delay: %w", err)
		}
		cfg.RequestDelay = d
	}
	if v, _ := flags.GetBool("no-resume"); v {
		cfg.NoResume = true
	}
	if v, _ := flags.GetString("layout"); v != "" {
		cfg.Layout = config.LayoutConfig{Host: v, Creator: v, Studio: v}
	}
	if v, _ := flags.GetBool("no-records"); v {
		cfg.Records = false
	}
	return nil
}

// loadCookies reads every cookies file from the config and --cookies.
func loadCookies(cmd *cobra.Command, fromConfig []string) ([]*http.Cookie, error) {
	files, _ := cmd.Flags().GetStringArray("cookies")
	var out []*http.Cookie
	for _, name := range append(fromConfig, files...) {
		fh, err := os.Open(config.ExpandPath(name))
		if err != nil {
			return nil, fmt.Errorf("cookies: %w", err)
		}
		c, err := kit.ParseCookies(fh)
		_ = fh.Close()
		if err != nil {
			return nil, fmt.Errorf("cookies %s: %w", name, err)
		}
		out = append(out, c...)
	}
	return out, nil
}

func mustStrings(cmd *cobra.Command, name string) []string {
	v, _ := cmd.Flags().GetStringSlice(name)
	return v
}

func addDownloadFlags(f *pflag.FlagSet) {
	f.StringArrayP("input", "i", nil, "read links from a file, one per line ('-' for stdin); repeatable")
	f.StringP("output", "o", "", "download directory")
	f.IntP("concurrency", "c", 0, "max concurrent downloads per site")
	f.Int("max-connections", 0, fmt.Sprintf("max downloads at once across all sites (default %d)", defaultMaxConnections))
	f.String("request-delay", "", "delay between requests (e.g. 5s)")
	f.String("password", "", "password for links that do not carry their own")
	f.StringArray("cookies", nil, "a cookies.txt exported from your browser, for sites that need your login; repeatable")
	f.Bool("no-resume", false, "don't resume partial downloads")
	f.String("layout", "", "where files go under the output directory, e.g. '{site}/{album}/{file}'")
	f.Bool("no-records", false, "don't write a .spolia.json source record beside each file")
	f.String("missing", "", "fetch only videos your library lacks: --missing (configured library), --missing=stash, --missing=cove or --missing=DIR")
	f.Lookup("missing").NoOptDefVal = fromConfig
	f.Bool("maybe", false, "with --missing, also fetch videos that only resemble a library entry")
	f.String("performer", "", "with --missing, compare near matches only against this performer's entries")
	f.Bool("new", false, "skip files any earlier run fetched, even if they have moved, and stop creator listings at posts fetched before")
	f.Bool("full", false, "with --new, walk every creator listing to the end instead of stopping at posts fetched before")
	f.String("since", "", "only creator posts from this date on (YYYY-MM-DD)")
	f.String("until", "", "only creator posts up to and including this date (YYYY-MM-DD)")
	f.StringSlice("type", nil, "only these kinds of file: video, image, other (comma-separated)")
	f.String("state", "", "the state file that remembers what was fetched (default in your data folder)")
	f.Bool("no-state", false, "neither read nor write the state")
	f.Bool("dry-run", false, "list files and where they would go, without downloading")
	f.String("format", "text", "report format: text or json (JSON Lines on stdout)")
	f.String("quality", "", "for studio sites: best (default), smallest, or the largest at most this tall, e.g. 720")
	f.Bool("thumbnails", false, "download previews instead of originals from creator sites that have them (Kemono/Coomer/Pawchive, Redgifs)")
	f.Bool("kemono-thumbnails", false, "")
	_ = f.MarkHidden("kemono-thumbnails")
	f.CountP("debug", "d", "debug output to stderr (repeat for more)")
}

func readLinks(cmd *cobra.Command, args []string, stdin io.Reader, cookieFiles []string, preset []input.Link) ([]input.Link, error) {
	password, _ := cmd.Flags().GetString("password")
	files, _ := cmd.Flags().GetStringArray("input")

	var links []input.Link
	stdinUsed := false
	readFrom := func(name string) error {
		var r io.Reader
		if name == "-" {
			if stdinUsed {
				return errors.New("stdin ('-') given more than once")
			}
			stdinUsed = true
			r, name = stdin, "stdin"
		} else {
			fh, err := os.Open(name)
			if err != nil {
				return err
			}
			defer func() { _ = fh.Close() }()
			r = fh
		}
		got, err := input.Parse(r, name)
		if err != nil {
			return err
		}
		links = append(links, got...)
		return nil
	}

	if preset != nil {
		links, files, args = preset, nil, nil
	}
	for _, f := range files {
		if err := readFrom(f); err != nil {
			return nil, err
		}
	}
	for i, a := range args {
		if a == "-" {
			if err := readFrom("-"); err != nil {
				return nil, err
			}
			continue
		}
		if err := input.Check(a); err != nil {
			return nil, fmt.Errorf("%w; to compare against a folder, write --missing=DIR", err)
		}
		links = append(links, input.Link{URL: a, From: fmt.Sprintf("argument %d", i+1)})
	}
	cookies, err := loadCookies(cmd, cookieFiles)
	if err != nil {
		return nil, err
	}
	quality, _ := cmd.Flags().GetString("quality")
	var types []string
	for _, t := range mustStrings(cmd, "type") {
		types = append(types, strings.ToLower(strings.TrimSpace(t)))
	}
	thumbs, _ := cmd.Flags().GetBool("thumbnails")
	oldThumbs, _ := cmd.Flags().GetBool("kemono-thumbnails")
	for i := range links {
		if links[i].Options.Password == "" {
			links[i].Options.Password = password
		}
		links[i].Options.Thumbnails = thumbs || oldThumbs
		links[i].Options.Cookies = cookies
		links[i].Options.Quality = quality
		links[i].Options.Types = types
	}
	return links, nil
}

// configureSites applies config to the shared handler instances. A site the
// links need a login for, with none configured, is asked for one when ask is
// set.
func configureSites(cfg *config.Config, links []input.Link, ask *prompter) error {
	needed := map[string]bool{}
	for _, l := range links {
		if s := site.Match(l.URL); s != nil {
			needed[s.Name()] = true
		}
	}
	for _, s := range site.List() {
		switch h := s.(type) {
		case *sitegofile.Gofile:
			h.SetAccountToken(cfg.Sites.Gofile.AccountToken)
		case interface{ SetLogin(user, password string) }:
			user, password, err := cfg.Logins[s.Name()].Resolve()
			if err != nil {
				return fmt.Errorf("logins.%s: %w", s.Name(), err)
			}
			if needed[s.Name()] && (user == "" || password == "") && ask != nil {
				if user, password, err = ask.login(s.Name(), user); err != nil {
					return err
				}
			}
			h.SetLogin(user, password)
		}
	}
	return nil
}

func exitCode(results []*run.LinkResult) int {
	code := exitOK
	for _, r := range results {
		switch r.Status {
		case run.Interrupted, run.Skipped:
			return exitInterrupted
		case run.Done:
		default:
			code = exitFailure
		}
	}
	return code
}

func runError(results []*run.LinkResult) error {
	failed := 0
	for _, r := range results {
		switch r.Status {
		case run.Interrupted, run.Skipped:
			return errors.New("interrupted")
		case run.Done:
		default:
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d links did not finish", failed, len(results))
	}
	return nil
}

func cliRetryPolicy() engine.RetryPolicy {
	return engine.RetryPolicy{
		MaxRetries: 2,
		BaseDelay:  time.Second,
	}
}

func cliHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   8 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   8 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
	}
}
