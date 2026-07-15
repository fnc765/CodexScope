package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"codexscope/internal/analyzer"
)

//go:embed web/index.html web/app.js web/styles.css
var webAssets embed.FS

type appState struct {
	mu        sync.RWMutex
	scanMu    sync.Mutex
	snapshot  analyzer.Snapshot
	codexHome string
	version   string
	token     string
	lastError string
	shutdown  func()
}

func newAppState(snapshot analyzer.Snapshot, codexHome, version, token string) *appState {
	return &appState{
		snapshot:  snapshot,
		codexHome: codexHome,
		version:   version,
		token:     token,
	}
}

func (a *appState) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", a.serveIndex)
	mux.HandleFunc("/app.js", a.serveAsset("web/app.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("/styles.css", a.serveAsset("web/styles.css", "text/css; charset=utf-8"))
	mux.HandleFunc("/api/report", a.requireToken(a.handleReport))
	mux.HandleFunc("/api/rescan", a.requireToken(a.handleRescan))
	mux.HandleFunc("/api/export.json", a.requireToken(a.handleExportJSON))
	mux.HandleFunc("/api/export.csv", a.requireToken(a.handleExportCSV))
	mux.HandleFunc("/api/shutdown", a.requireToken(a.handleShutdown))
	mux.HandleFunc("/api/health", a.requireToken(a.handleHealth))
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func (a *appState) serveIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := webAssets.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "embedded asset unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func (a *appState) serveAsset(path, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		data, err := webAssets.ReadFile(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
	}
}

func (a *appState) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		provided := r.Header.Get("X-CodexScope-Token")
		if provided == "" {
			provided = r.URL.Query().Get("token")
		}
		if len(provided) != len(a.token) || subtle.ConstantTimeCompare([]byte(provided), []byte(a.token)) != 1 {
			writeAPIError(w, http.StatusUnauthorized, "invalid local access token")
			return
		}
		next(w, r)
	}
}

func (a *appState) handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	opts, err := reportOptionsFromRequest(r, a.version)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	report := a.buildReport(opts)
	writeJSON(w, http.StatusOK, report)
}

func (a *appState) handleRescan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !a.scanMu.TryLock() {
		writeAPIError(w, http.StatusConflict, "a scan is already running")
		return
	}
	defer a.scanMu.Unlock()

	ctx, cancel := contextWithTimeout(r, 10*time.Minute)
	defer cancel()
	snapshot, err := analyzer.Scan(ctx, a.codexHome)
	if err != nil {
		a.mu.Lock()
		a.lastError = err.Error()
		a.mu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "rescan failed: "+err.Error())
		return
	}
	a.mu.Lock()
	a.snapshot = snapshot
	a.lastError = ""
	a.mu.Unlock()
	opts, parseErr := reportOptionsFromRequest(r, a.version)
	if parseErr != nil {
		opts = analyzer.ReportOptions{Days: 30, Redact: true, Now: time.Now(), Version: a.version}
	}
	writeJSON(w, http.StatusOK, a.buildReport(opts))
}

func (a *appState) handleExportJSON(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	opts, err := reportOptionsFromRequest(r, a.version)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="codexscope-report.json"`)
	writeJSON(w, http.StatusOK, a.buildReport(opts))
}

func (a *appState) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	opts, err := reportOptionsFromRequest(r, a.version)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="codexscope-sessions.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := writeReportCSV(w, a.buildReport(opts)); err != nil {
		// Headers may already be committed; the connection will close with a partial file.
		return
	}
}

func (a *appState) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	if a.shutdown != nil {
		go func() {
			time.Sleep(150 * time.Millisecond)
			a.shutdown()
		}()
	}
}

func (a *appState) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	a.mu.RLock()
	response := map[string]any{
		"ok":          true,
		"version":     a.version,
		"generatedAt": a.snapshot.GeneratedAt,
		"lastError":   a.lastError,
	}
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, response)
}

func (a *appState) buildReport(opts analyzer.ReportOptions) analyzer.Report {
	a.mu.RLock()
	snapshot := a.snapshot
	a.mu.RUnlock()
	return analyzer.BuildReport(snapshot, opts)
}

func reportOptionsFromRequest(r *http.Request, version string) (analyzer.ReportOptions, error) {
	q := r.URL.Query()
	days := 30
	if raw := strings.TrimSpace(q.Get("days")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 3650 {
			return analyzer.ReportOptions{}, fmt.Errorf("days must be between 0 and 3650")
		}
		days = n
	}
	return analyzer.ReportOptions{
		Days:            days,
		IncludeArchived: parseBool(q.Get("archived")),
		Redact:          parseBoolDefault(q.Get("redact"), true),
		Now:             time.Now(),
		Version:         version,
	}, nil
}

func parseBool(v string) bool {
	b, _ := strconv.ParseBool(strings.TrimSpace(v))
	return b
}

func parseBoolDefault(v string, fallback bool) bool {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return b
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(value)
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message, "status": status})
}

func contextWithTimeout(r *http.Request, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), timeout)
}

func writeReportCSV(w io.Writer, report analyzer.Report) error {
	// UTF-8 BOM keeps Japanese headers readable when opened directly in Excel.
	if _, err := io.WriteString(w, "\xEF\xBB\xBF"); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	head := []string{
		"session_id", "title", "cwd", "category", "archived", "updated_at", "model",
		"total_tokens", "input_tokens", "cached_input_tokens", "output_tokens", "reasoning_output_tokens",
		"auto_review_tokens", "auto_review_ratio", "guardian_reviews", "compactions", "parse_warnings", "measurement",
	}
	if err := cw.Write(head); err != nil {
		return err
	}
	for _, s := range report.Sessions {
		measurement := "reported"
		if !s.UsageReported {
			measurement = "unreported; transcript_floor=" + strconv.FormatInt(s.EstimatedFloor, 10)
		}
		row := []string{
			s.ID,
			s.Title,
			s.CWD,
			s.Category,
			strconv.FormatBool(s.Archived),
			s.UpdatedAt.Format(time.RFC3339),
			s.Model,
			strconv.FormatInt(s.Usage.Total, 10),
			strconv.FormatInt(s.Usage.Input, 10),
			strconv.FormatInt(s.Usage.CachedInput, 10),
			strconv.FormatInt(s.Usage.Output, 10),
			strconv.FormatInt(s.Usage.Reasoning, 10),
			strconv.FormatInt(s.ReviewUsage.Total, 10),
			strconv.FormatFloat(s.ReviewRatio, 'f', 6, 64),
			strconv.Itoa(s.ReviewCount),
			strconv.Itoa(s.Compactions),
			strconv.Itoa(s.ParseWarnings),
			measurement,
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeCSVFile(path string, report analyzer.Report) error {
	if err := ensureParent(path); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeReportCSV(f, report)
}
