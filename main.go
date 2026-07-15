package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"codexscope/internal/analyzer"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

type options struct {
	codexHome   string
	listen      string
	port        int
	noBrowser   bool
	showVersion bool
	exportJSON  string
	exportCSV   string
	days        int
	archived    bool
	redact      bool
}

func main() {
	var opts options
	flag.StringVar(&opts.codexHome, "codex-home", analyzer.DefaultCodexHome(), "Codex data directory (default: CODEX_HOME or ~/.codex)")
	flag.StringVar(&opts.listen, "listen", "127.0.0.1", "HTTP listen address; loopback is strongly recommended")
	flag.IntVar(&opts.port, "port", 0, "HTTP port (0 selects an available port)")
	flag.BoolVar(&opts.noBrowser, "no-browser", false, "do not open the browser automatically")
	flag.BoolVar(&opts.showVersion, "version", false, "print version and exit")
	flag.StringVar(&opts.exportJSON, "export-json", "", "write a JSON report and exit")
	flag.StringVar(&opts.exportCSV, "export-csv", "", "write a CSV report and exit")
	flag.IntVar(&opts.days, "days", 30, "report period in days; 0 means all data")
	flag.BoolVar(&opts.archived, "include-archived", false, "include archived sessions")
	flag.BoolVar(&opts.redact, "redact", false, "redact paths and titles in exports")
	flag.Parse()

	if opts.showVersion {
		fmt.Printf("CodexScope %s (%s, %s)\n", version, commit, buildDate)
		return
	}
	if opts.days < 0 {
		fatalf("--days must be 0 or greater")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	snapshot, err := analyzer.Scan(ctx, opts.codexHome)
	if err != nil {
		fatalf("scan failed: %v", err)
	}

	if opts.exportJSON != "" || opts.exportCSV != "" {
		report := analyzer.BuildReport(snapshot, analyzer.ReportOptions{
			Days:            opts.days,
			IncludeArchived: opts.archived,
			Redact:          opts.redact,
			Now:             time.Now(),
			Version:         version,
		})
		if opts.exportJSON != "" {
			if err := writeJSONFile(opts.exportJSON, report); err != nil {
				fatalf("JSON export failed: %v", err)
			}
		}
		if opts.exportCSV != "" {
			if err := writeCSVFile(opts.exportCSV, report); err != nil {
				fatalf("CSV export failed: %v", err)
			}
		}
		return
	}

	token, err := randomToken()
	if err != nil {
		fatalf("security token generation failed: %v", err)
	}
	state := newAppState(snapshot, opts.codexHome, version, token)
	appCtx, appCancel := context.WithCancel(ctx)
	defer appCancel()
	state.shutdown = appCancel

	addr := net.JoinHostPort(opts.listen, strconv.Itoa(opts.port))
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		fatalf("listen failed: %v", err)
	}
	actualAddr := listener.Addr().String()
	host, port, splitErr := net.SplitHostPort(actualAddr)
	if splitErr == nil && (host == "0.0.0.0" || host == "::") {
		host = "127.0.0.1"
		actualAddr = net.JoinHostPort(host, port)
	}
	url := "http://" + actualAddr + "/?token=" + token

	server := &http.Server{
		Handler:           state.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	serverErrors := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrors <- err
		}
		close(serverErrors)
	}()

	fmt.Printf("CodexScope: %s\n", url)
	if !opts.noBrowser {
		if err := openBrowser(url); err != nil {
			_ = writeURLFallback(url)
			showNotice("CodexScope", "ブラウザーを開けませんでした。次のURLを開いてください。\n\n"+url)
			fmt.Fprintf(os.Stderr, "browser launch failed: %v\nURL saved to temporary directory.\n", err)
		}
	}

	select {
	case <-appCtx.Done():
	case err := <-serverErrors:
		if err != nil {
			fatalf("HTTP server failed: %v", err)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}

func randomToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func writeJSONFile(path string, report analyzer.Report) error {
	if err := ensureParent(path); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(report)
}

func ensureParent(path string) error {
	path = filepath.Clean(path)
	parent := filepath.Dir(path)
	if parent == "." || parent == "" {
		return nil
	}
	return os.MkdirAll(parent, 0o755)
}

func writeURLFallback(url string) error {
	path := filepath.Join(os.TempDir(), "CodexScope-url.txt")
	return os.WriteFile(path, []byte(url+"\n"), 0o600)
}

func fatalf(format string, args ...any) {
	msg := strings.TrimSpace(fmt.Sprintf(format, args...))
	showNotice("CodexScope - Error", msg)
	fmt.Fprintln(os.Stderr, "CodexScope:", msg)
	os.Exit(1)
}
