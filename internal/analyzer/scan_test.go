package analyzer

import (
	"bufio"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScanAndBuildReportAssociatesGuardianUsage(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	userID := "019f0000-0000-7000-8000-000000000001"
	reviewID := "019f0000-0000-7000-8000-000000000002"
	otherID := "019f0000-0000-7000-8000-000000000003"
	project := `C:\Users\Alice\Documents\secret-project`

	writeRollout(t, home, false, "2026/07/15", userID, []string{
		`{"timestamp":"2026-07-15T01:00:00Z","type":"session_meta","payload":{"id":"` + userID + `","session_id":"` + userID + `","cwd":"` + escapeJSON(project) + `","originator":"codex-app","cli_version":"0.144.0","source":"cli","thread_source":"user","model":"gpt-5.6"}}`,
		`{"timestamp":"2026-07-15T01:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":800,"cached_input_tokens":300,"output_tokens":200,"reasoning_output_tokens":50,"total_tokens":1000}}}}`,
		`{"timestamp":"2026-07-15T01:01:10Z","type":"event_msg","payload":{"type":"guardian_assessment","id":"guardian-1","turn_id":"turn-1","status":"in_progress","started_at_ms":1000,"action":{"type":"command","source":"shell","command":["git","diff","--","private.txt"]}}}`,
		`{"timestamp":"2026-07-15T01:01:11Z","type":"event_msg","payload":{"type":"guardian_assessment","id":"guardian-1","turn_id":"turn-1","status":"approved","risk_level":"low","completed_at_ms":1500,"action":{"type":"command","source":"shell","command":["git","diff","--","private.txt"]}}}`,
		`{"timestamp":"2026-07-15T01:02:00Z","type":"compacted","payload":{"message":"summary"}}`,
		`{"timestamp":"2026-07-15T01:02:00.250Z","type":"event_msg","payload":{"type":"context_compacted"}}`,
		`{"timestamp":"2026-07-15T01:03:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1200,"cached_input_tokens":400,"output_tokens":300,"reasoning_output_tokens":80,"total_tokens":1500}}}}`,
	}, `{"timestamp":`)

	writeRollout(t, home, false, "2026/07/15", reviewID, []string{
		`{"timestamp":"2026-07-15T01:01:09Z","type":"session_meta","payload":{"id":"` + reviewID + `","parent_thread_id":"` + userID + `","cwd":"` + escapeJSON(project) + `","originator":"codex-app","source":{"subagent":{"other":"guardian"}},"thread_source":"subagent","model":"codex-auto-review"}}`,
		`{"timestamp":"2026-07-15T01:01:10Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":150,"cached_input_tokens":50,"output_tokens":50,"total_tokens":200}}}}`,
		`{"timestamp":"2026-07-15T01:01:11Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":260,"cached_input_tokens":80,"output_tokens":90,"total_tokens":350}}}}`,
	}, "")

	writeRollout(t, home, false, "2026/07/15", otherID, []string{
		`{"timestamp":"2026-07-15T02:00:00Z","type":"session_meta","payload":{"id":"` + otherID + `","parent_thread_id":"` + userID + `","cwd":"` + escapeJSON(project) + `","source":{"subagent":{"other":"worker"}},"thread_source":"subagent","model":"gpt-5.6-mini"}}`,
		`{"timestamp":"2026-07-15T02:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":40,"output_tokens":10,"total_tokens":50}}}}`,
	}, "")

	index := `{"id":"` + userID + `","thread_name":"Private project audit","updated_at":"2026-07-15T01:03:00Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(home, "session_index.jsonl"), []byte(index), 0o600); err != nil {
		t.Fatal(err)
	}

	snapshot, err := Scan(context.Background(), home)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if got, want := len(snapshot.Sessions), 3; got != want {
		t.Fatalf("sessions=%d want %d", got, want)
	}
	var user Session
	for _, session := range snapshot.Sessions {
		if session.ID == userID {
			user = session
		}
	}
	if user.Usage.Total != 1500 {
		t.Fatalf("user usage total=%d want 1500", user.Usage.Total)
	}
	if len(user.Assessments) != 1 || user.Assessments[0].Status != "approved" {
		t.Fatalf("assessment dedupe/final status failed: %#v", user.Assessments)
	}
	if len(user.CompactionAt) != 1 {
		t.Fatalf("compactions=%d want 1", len(user.CompactionAt))
	}
	if user.TrailingPartial != 1 {
		t.Fatalf("trailing partial=%d want 1", user.TrailingPartial)
	}

	report := BuildReport(snapshot, ReportOptions{Days: 0, Now: mustTime(t, "2026-07-15T12:00:00Z"), Version: "test"})
	if report.Summary.UserTokens.Total != 1500 {
		t.Errorf("user tokens=%d", report.Summary.UserTokens.Total)
	}
	if report.Summary.AutoReviewTokens.Total != 350 {
		t.Errorf("review tokens=%d", report.Summary.AutoReviewTokens.Total)
	}
	if report.Summary.OtherSubagentTokens.Total != 50 {
		t.Errorf("subagent tokens=%d", report.Summary.OtherSubagentTokens.Total)
	}
	wantRatio := 350.0 / 1850.0
	if math.Abs(report.Summary.AutoReviewRatio-wantRatio) > 1e-9 {
		t.Errorf("ratio=%f want %f", report.Summary.AutoReviewRatio, wantRatio)
	}
	if report.Summary.GuardianReviews != 1 || report.Summary.GuardianApproved != 1 {
		t.Errorf("guardian summary=%+v", report.Summary)
	}
	if report.Summary.Compactions != 1 {
		t.Errorf("compactions=%d want 1", report.Summary.Compactions)
	}
	if len(report.Commands) != 1 || report.Commands[0].Signature != "git diff" || report.Commands[0].RiskClass != "read_only" {
		t.Errorf("commands=%+v", report.Commands)
	}
	var userView SessionView
	for _, view := range report.Sessions {
		if view.ID == userID {
			userView = view
		}
	}
	if userView.Title != "Private project audit" || userView.ReviewUsage.Total != 350 || userView.ReviewCount != 1 {
		t.Errorf("user view=%+v", userView)
	}

	redacted := BuildReport(snapshot, ReportOptions{Days: 0, Redact: true, Now: mustTime(t, "2026-07-15T12:00:00Z")})
	serialized := toJSON(t, redacted)
	for _, secret := range []string{"Alice", "secret-project", "Private project audit", "private.txt", "019f0000"} {
		if strings.Contains(serialized, secret) {
			t.Errorf("redacted report leaked %q", secret)
		}
	}
	if !strings.Contains(serialized, "PROJECT_01") {
		t.Errorf("redacted project alias missing: %s", serialized)
	}
}

func TestCumulativeCounterResetIsSummedBySegment(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	id := "019f0000-0000-7000-8000-000000000010"
	writeRollout(t, home, false, "2026/07/14", id, []string{
		`{"timestamp":"2026-07-14T00:00:00Z","type":"session_meta","payload":{"id":"` + id + `","thread_source":"user"}}`,
		usageLine("2026-07-14T00:01:00Z", 100),
		usageLine("2026-07-14T00:02:00Z", 150),
		usageLine("2026-07-14T00:03:00Z", 20),
		usageLine("2026-07-14T00:04:00Z", 40),
	}, "")
	snapshot, err := Scan(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	s := snapshot.Sessions[0]
	if s.Usage.Total != 190 {
		t.Fatalf("usage=%d want 190", s.Usage.Total)
	}
	if s.CounterResets != 1 || snapshot.Diagnostics.CounterResets != 1 {
		t.Fatalf("counter resets session=%d diagnostics=%d", s.CounterResets, snapshot.Diagnostics.CounterResets)
	}
}

func TestReportPeriodAndArchiveFilter(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	activeID := "019f0000-0000-7000-8000-000000000020"
	archivedID := "019f0000-0000-7000-8000-000000000021"
	writeRollout(t, home, false, "2026/07/15", activeID, []string{
		`{"timestamp":"2026-07-15T00:00:00Z","type":"session_meta","payload":{"id":"` + activeID + `","thread_source":"user"}}`,
		usageLine("2026-07-15T00:01:00Z", 100),
	}, "")
	writeRollout(t, home, true, "", archivedID, []string{
		`{"timestamp":"2026-06-01T00:00:00Z","type":"session_meta","payload":{"id":"` + archivedID + `","thread_source":"user"}}`,
		usageLine("2026-06-01T00:01:00Z", 500),
	}, "")
	snapshot, err := Scan(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	now := mustTime(t, "2026-07-15T12:00:00Z")
	recent := BuildReport(snapshot, ReportOptions{Days: 7, IncludeArchived: true, Now: now})
	if recent.Summary.SessionCount != 1 || recent.Summary.ReportedTokens.Total != 100 {
		t.Fatalf("recent summary=%+v", recent.Summary)
	}
	allNoArchive := BuildReport(snapshot, ReportOptions{Days: 0, IncludeArchived: false, Now: now})
	if allNoArchive.Summary.ReportedTokens.Total != 100 {
		t.Fatalf("all no archive=%+v", allNoArchive.Summary)
	}
	allArchive := BuildReport(snapshot, ReportOptions{Days: 0, IncludeArchived: true, Now: now})
	if allArchive.Summary.ReportedTokens.Total != 600 || allArchive.Summary.SessionCount != 2 {
		t.Fatalf("all archive=%+v", allArchive.Summary)
	}
}

func TestReadLineLimitedMarksFinalAndOversize(t *testing.T) {
	t.Parallel()
	reader := bufio.NewReaderSize(strings.NewReader("1234567890\npartial"), 4)
	line, final, oversized, err := readLineLimited(reader, 5)
	if err != nil || final || !oversized || string(line) != "12345" {
		t.Fatalf("first line=%q final=%v oversized=%v err=%v", line, final, oversized, err)
	}
	line, final, oversized, err = readLineLimited(reader, 20)
	if err == nil || !final || oversized || string(line) != "partial" {
		t.Fatalf("final line=%q final=%v oversized=%v err=%v", line, final, oversized, err)
	}
}

func writeRollout(t *testing.T, home string, archived bool, datePath, id string, lines []string, trailing string) string {
	t.Helper()
	root := filepath.Join(home, "sessions", filepath.FromSlash(datePath))
	if archived {
		root = filepath.Join(home, "archived_sessions")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "rollout-2026-07-15T00-00-00-"+id+".jsonl")
	body := strings.Join(lines, "\n") + "\n" + trailing
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func usageLine(timestamp string, total int) string {
	return `{"timestamp":"` + timestamp + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + itoa(total*4/5) + `,"output_tokens":` + itoa(total-total*4/5) + `,"total_tokens":` + itoa(total) + `}}}}`
}

func itoa(n int) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var b [32]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = digits[n%10]
		n /= 10
	}
	return string(b[i:])
}

func escapeJSON(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }

func mustTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func toJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
