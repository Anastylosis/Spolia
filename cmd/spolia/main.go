// Command spolia is a CLI downloader for supported file-hosting and gallery sites.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/spf13/cobra"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/layout"
	"github.com/Anastylosis/Spolia/site"
	sitegofile "github.com/Anastylosis/Spolia/site/gofile"
	sitekemono "github.com/Anastylosis/Spolia/site/kemono"

	_ "github.com/Anastylosis/Spolia/site/all"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "spolia <url>... [flags]",
		Short: "Download whole albums from file hosts and archive creator pages",
		Args:  cobra.MinimumNArgs(1),
		RunE:  run,
		CompletionOptions: cobra.CompletionOptions{
			HiddenDefaultCmd: true,
		},
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	rootCmd.Version = version + " (" + commit + ", " + date + ")"

	f := rootCmd.Flags()
	f.StringP("output", "o", "", "download directory")
	f.IntP("concurrency", "c", 0, "max concurrent downloads")
	f.String("request-delay", "", "delay between requests (e.g. 5s)")
	f.String("password", "", "album password")
	f.Bool("no-resume", false, "don't resume partial downloads")
	f.String("layout", "", "where files go under the output directory, e.g. '{site}/{album}/{file}'")
	f.Bool("no-records", false, "don't write a .spolia.json source record beside each file")
	f.Bool("dry-run", false, "list files without downloading")
	f.Bool("kemono-thumbnails", false, "download Kemono thumbnails instead of original attachment files")
	f.CountP("debug", "d", "debug output to stderr (repeat for more)")

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(cmd *cobra.Command, args []string) error {
	verbosity, _ := cmd.Flags().GetCount("debug")
	if verbosity > 0 {
		log.SetOutput(os.Stderr)
		log.SetFlags(log.Ltime)
	} else {
		log.SetOutput(nopWriter{})
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	for _, n := range cfg.Notices {
		fmt.Fprintln(os.Stderr, "Notice:", n)
	}

	if v, _ := cmd.Flags().GetString("output"); v != "" {
		cfg.DownloadDir = config.ExpandPath(v)
	}
	if v, _ := cmd.Flags().GetInt("concurrency"); v > 0 {
		cfg.Concurrency = v
	}
	if v, _ := cmd.Flags().GetString("request-delay"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("invalid --request-delay: %w", err)
		}
		cfg.RequestDelay = d
	}
	if v, _ := cmd.Flags().GetBool("no-resume"); v {
		cfg.NoResume = true
	}
	if v, _ := cmd.Flags().GetString("layout"); v != "" {
		cfg.Layout = config.LayoutConfig{Host: v, Creator: v}
	}
	if v, _ := cmd.Flags().GetBool("no-records"); v {
		cfg.Records = false
	}
	if err := (layout.Layout{Host: cfg.Layout.Host, Creator: cfg.Layout.Creator}).Validate(); err != nil {
		return err
	}

	password, _ := cmd.Flags().GetString("password")
	dryRun, _ := cmd.Flags().GetBool("dry-run")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var errs []error
	for _, url := range args {
		if ctx.Err() != nil {
			break
		}
		kemonoThumbnails, _ := cmd.Flags().GetBool("kemono-thumbnails")
		if err := processURL(ctx, cfg, url, password, dryRun, kemonoThumbnails); err != nil {
			fmt.Fprintf(os.Stderr, "Error [%s]: %v\n", url, err)
			errs = append(errs, err)
		}
	}

	if len(errs) == 1 {
		return errs[0]
	}
	if len(errs) > 1 {
		return fmt.Errorf("%d of %d URLs failed", len(errs), len(args))
	}
	return nil
}

func processURL(ctx context.Context, cfg *config.Config, url, password string, dryRun bool, kemonoThumbnails bool) error {
	s := site.Match(url)
	if s == nil {
		return fmt.Errorf("no site handler matches URL: %s", url)
	}
	applySiteConfig(s, cfg)
	if k, ok := s.(*sitekemono.Kemono); ok && kemonoThumbnails {
		k.UseThumbnails = true
		log.Printf("kemono thumbnail mode enabled")
	}
	log.Printf("matched site: %s", s.Name())

	log.Printf("resolving: %s", url)
	album, err := s.Resolve(ctx, url, site.Options{Password: password})
	if err != nil {
		return mapSiteError(err)
	}
	if album.URL == "" {
		album.URL = url
	}

	label := album.Name
	if label == "" {
		label = album.Files[0].Name
	}
	fmt.Fprintf(os.Stderr, "%s (%d files)\n", label, len(album.Files))

	if dryRun {
		return printFileTable(album)
	}

	progress := newProgressReporter(album)
	defer progress.Close()

	e := &engine.Engine{
		OutputDir:     cfg.DownloadDir,
		Concurrency:   cfg.Concurrency,
		DownloadDelay: cfg.RequestDelay,
		Retry:         cliRetryPolicy(),
		Progress:      progress,
		HTTPClient:    cliHTTPClient(),
		NoResume:      cfg.NoResume,
		Layout:        layout.Layout{Host: cfg.Layout.Host, Creator: cfg.Layout.Creator},
		Records:       cfg.Records,
	}

	return e.Download(ctx, s, album)
}

func applySiteConfig(s site.Site, cfg *config.Config) {
	if cfg == nil {
		return
	}
	if g, ok := s.(*sitegofile.Gofile); ok {
		g.SetAccountToken(cfg.Sites.Gofile.AccountToken)
	}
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

func printFileTable(album *site.Album) error {
	var totalSize int64
	for _, f := range album.Files {
		size := "unknown"
		if f.Size > 0 {
			size = formatSize(f.Size)
			totalSize += f.Size
		}
		fmt.Fprintf(os.Stderr, "  %-60s %s\n", f.Name, size)
	}
	if totalSize > 0 {
		fmt.Fprintf(os.Stderr, "\nTotal: %s\n", formatSize(totalSize))
	}
	return nil
}

func formatSize(b int64) string {
	const (
		kB = 1024
		mB = 1024 * kB
		gB = 1024 * mB
	)
	switch {
	case b >= gB:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(gB))
	case b >= mB:
		return fmt.Sprintf("%.2f MB", float64(b)/float64(mB))
	case b >= kB:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func mapSiteError(err error) error {
	switch {
	case site.IsNotFound(err):
		return fmt.Errorf("album or file not found — check the URL")
	case site.IsAuthRequired(err):
		return fmt.Errorf("authentication required — try --password for protected albums or configure site credentials: %w", err)
	case site.IsRateLimited(err):
		return fmt.Errorf("rate limited by site — try again later")
	default:
		return err
	}
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }
