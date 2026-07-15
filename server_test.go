package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"codexscope/internal/analyzer"
)

func TestLocalAPITokenAndSecurityHeaders(t *testing.T) {
	t.Parallel()
	state := newAppState(testSnapshot(), t.TempDir(), "test-version", "secret-token")
	server := httptest.NewServer(state.routes())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/report")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without token status=%d want 401", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Fatalf("missing CSP: %q", got)
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options=%q", got)
	}

	req, err := http.NewRequest(http.MethodGet, server.URL+"/api/report?days=0&redact=true", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-CodexScope-Token", "secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("report status=%d body=%s", resp.StatusCode, body)
	}
	var report analyzer.Report
	if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	if report.Version != "test-version" || !report.Redacted {
		t.Fatalf("unexpected report: version=%q redacted=%v", report.Version, report.Redacted)
	}
	if report.Summary.ReportedTokens.Total != 1250 {
		t.Fatalf("total=%d want 1250", report.Summary.ReportedTokens.Total)
	}
}

func TestCSVExportAndMethodRestrictions(t *testing.T) {
	t.Parallel()
	state := newAppState(testSnapshot(), t.TempDir(), "test-version", "secret-token")
	server := httptest.NewServer(state.routes())
	defer server.Close()

	req, err := http.NewRequest(http.MethodGet, server.URL+"/api/export.csv?days=0&redact=false", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-CodexScope-Token", "secret-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("csv status=%d body=%s", resp.StatusCode, body)
	}
	if !bytes.HasPrefix(body, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("CSV does not start with UTF-8 BOM: %x", body[:minInt(3, len(body))])
	}
	text := string(body)
	for _, required := range []string{"session_id,title,cwd", "Private project", "1250"} {
		if !strings.Contains(text, required) {
			t.Fatalf("CSV missing %q: %s", required, text)
		}
	}

	req, err = http.NewRequest(http.MethodPost, server.URL+"/api/report?token=secret-token", strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST report status=%d want 405", resp.StatusCode)
	}
	if got := resp.Header.Get("Allow"); got != "GET" {
		t.Fatalf("Allow=%q want GET", got)
	}
}

func TestReportRequestValidation(t *testing.T) {
	t.Parallel()
	state := newAppState(testSnapshot(), t.TempDir(), "test-version", "secret-token")
	server := httptest.NewServer(state.routes())
	defer server.Close()

	for _, raw := range []string{"-1", "3651", "invalid"} {
		req, err := http.NewRequest(http.MethodGet, server.URL+"/api/report?days="+raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-CodexScope-Token", "secret-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("days=%q status=%d want 400", raw, resp.StatusCode)
		}
	}
}

func testSnapshot() analyzer.Snapshot {
	at := time.Date(2026, 7, 15, 9, 0, 0, 0, time.Local)
	usage := analyzer.Usage{Input: 1000, CachedInput: 400, Output: 250, Reasoning: 50, Total: 1250}
	return analyzer.Snapshot{
		CodexHome:   `C:\Users\Alice\.codex`,
		GeneratedAt: at,
		Sessions: []analyzer.Session{{
			ID:            "019f0000-0000-7000-8000-000000000099",
			Title:         "Private project",
			CWD:           `C:\Users\Alice\Projects\private`,
			Category:      "user",
			StartedAt:     at.Add(-time.Hour),
			UpdatedAt:     at,
			Model:         "gpt-5.6",
			Usage:         usage,
			DailyUsage:    map[string]analyzer.Usage{"2026-07-15": usage},
			UsageReported: true,
		}},
		Diagnostics: analyzer.Diagnostics{SessionFiles: 1},
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
