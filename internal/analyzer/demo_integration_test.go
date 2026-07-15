package analyzer

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDemoDatasetEndToEnd(t *testing.T) {
	t.Parallel()
	home := filepath.Join("..", "..", "testdata", "demo_codex_home")
	snapshot, err := Scan(context.Background(), home)
	if err != nil {
		t.Fatalf("Scan demo dataset: %v", err)
	}
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.Local)
	report := BuildReport(snapshot, ReportOptions{Days: 0, Redact: true, Now: now, Version: "test"})

	if report.Summary.SessionCount != 6 {
		t.Fatalf("session count=%d want 6", report.Summary.SessionCount)
	}
	if report.Summary.UserTokens.Total != 7_200_000 {
		t.Fatalf("user tokens=%d", report.Summary.UserTokens.Total)
	}
	if report.Summary.AutoReviewTokens.Total != 1_550_000 {
		t.Fatalf("auto-review tokens=%d", report.Summary.AutoReviewTokens.Total)
	}
	if report.Summary.OtherSubagentTokens.Total != 400_000 {
		t.Fatalf("subagent tokens=%d", report.Summary.OtherSubagentTokens.Total)
	}
	if report.Summary.ReportedTokens.Total != 9_150_000 {
		t.Fatalf("reported tokens=%d", report.Summary.ReportedTokens.Total)
	}
	if math.Abs(report.Summary.AutoReviewRatio-(1_550_000.0/8_750_000.0)) > 1e-12 {
		t.Fatalf("auto-review ratio=%f", report.Summary.AutoReviewRatio)
	}
	if report.Summary.GuardianReviews != 11 || report.Summary.Compactions != 2 {
		t.Fatalf("reviews=%d compactions=%d", report.Summary.GuardianReviews, report.Summary.Compactions)
	}
	if len(report.Diagnostics.SQLiteFiles) != 1 || !report.Diagnostics.SQLiteFiles[0].HeaderOK {
		t.Fatalf("SQLite diagnostics=%+v", report.Diagnostics.SQLiteFiles)
	}

	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	serialized := string(data)
	for _, secret := range []string{"Alice", "customer-alpha", "customer Alpha", "private-customer-deploy", "secret.txt", "019f"} {
		if strings.Contains(serialized, secret) {
			t.Fatalf("publication report leaked %q", secret)
		}
	}
	foundSanitizedScript := false
	for _, command := range report.Commands {
		if command.Signature == "npm run <script>" {
			foundSanitizedScript = true
			break
		}
	}
	if !foundSanitizedScript {
		t.Fatalf("sanitized npm script signature missing: %+v", report.Commands)
	}
}
