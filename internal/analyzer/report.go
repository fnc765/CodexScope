package analyzer

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

func BuildReport(snapshot Snapshot, opts ReportOptions) Report {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := time.Time{}
	if opts.Days > 0 {
		local := now.Local()
		cutoff = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location()).AddDate(0, 0, -(opts.Days - 1))
	}

	type periodSession struct {
		session Session
		usage   Usage
	}
	selected := make([]periodSession, 0, len(snapshot.Sessions))
	for _, s := range snapshot.Sessions {
		if s.Archived && !opts.IncludeArchived {
			continue
		}
		u := usageForPeriod(s, cutoff)
		active := cutoff.IsZero() || !s.UpdatedAt.Before(cutoff) || !u.IsZero() || hasAssessmentInPeriod(s, cutoff) || countTimes(s.CompactionAt, cutoff) > 0
		if !active {
			continue
		}
		selected = append(selected, periodSession{session: s, usage: u})
	}

	selectedSessions := make([]Session, 0, len(selected))
	for _, ps := range selected {
		selectedSessions = append(selectedSessions, ps.session)
	}
	redactor := newRedactorForSessions(snapshot.CodexHome, selectedSessions)
	reviewByParent := make(map[string]Usage)
	reviewsByParentCount := make(map[string]int)
	for _, ps := range selected {
		if ps.session.Category == "auto_review" && ps.session.ParentID != "" {
			reviewByParent[ps.session.ParentID] = reviewByParent[ps.session.ParentID].Add(ps.usage)
		}
		if ps.session.Category == "user" {
			for _, a := range ps.session.Assessments {
				if inPeriod(a.At, cutoff) {
					reviewsByParentCount[ps.session.ID]++
				}
			}
		}
	}

	report := Report{
		Version:     opts.Version,
		GeneratedAt: snapshot.GeneratedAt,
		CodexHome:   snapshot.CodexHome,
		Redacted:    opts.Redact,
		PeriodDays:  opts.Days,
		Diagnostics: snapshot.Diagnostics,
		Methodology: []string{
			"Codex rollout JSONL の token_count.total_token_usage を累積カウンターとして差分集計します。",
			"Auto-review は thread_source=subagent かつ source.subagent.other=guardian、codex-auto-review モデル、または同等の永続化マーカーで分類します。",
			"cached input は input の内数であり、total に重ねて加算しません。",
			"token_count がないセッションの値は合計に混ぜず、保存済み transcript から計算した保守的な推定下限として別表示します。",
			"SQLite/WAL はヘッダーとサイズのみ読み取り、DBやWALへ書き込みません。利用量の主ソースはJSONLです。",
		},
	}
	if opts.Redact {
		report.CodexHome = redactor.redactHome()
	}

	daily := make(map[string]*DailyView)
	assessmentGlobal := make(map[string]Assessment)
	commandMap := make(map[string]*CommandStat)

	for _, ps := range selected {
		s := ps.session
		report.Summary.SessionCount++
		report.Summary.ParseWarnings += s.ParseWarnings
		if s.UsageReported {
			report.Summary.ReportedSessionCount++
		} else {
			report.Summary.EstimatedTokenFloor += s.EstimatedFloor
		}
		switch s.Category {
		case "auto_review":
			report.Summary.AutoReviewSessionCount++
			report.Summary.AutoReviewTokens = report.Summary.AutoReviewTokens.Add(ps.usage)
		case "subagent":
			report.Summary.OtherSubagentSessionCount++
			report.Summary.OtherSubagentTokens = report.Summary.OtherSubagentTokens.Add(ps.usage)
		default:
			report.Summary.UserSessionCount++
			report.Summary.UserTokens = report.Summary.UserTokens.Add(ps.usage)
		}
		report.Summary.ReportedTokens = report.Summary.ReportedTokens.Add(ps.usage)

		for date, u := range s.DailyUsage {
			if !dateInPeriod(date, cutoff) {
				continue
			}
			d := daily[date]
			if d == nil {
				d = &DailyView{Date: date}
				daily[date] = d
			}
			switch s.Category {
			case "auto_review":
				d.AutoReview = d.AutoReview.Add(u)
			case "subagent":
				d.Subagent = d.Subagent.Add(u)
			default:
				d.User = d.User.Add(u)
			}
		}

		compactions := countTimes(s.CompactionAt, cutoff)
		report.Summary.Compactions += compactions

		for _, a := range s.Assessments {
			if !inPeriod(a.At, cutoff) {
				continue
			}
			key := a.ID
			if key == "" {
				key = s.ID + ":" + a.CommandSignature + ":" + a.At.Format(time.RFC3339Nano)
			}
			if current, ok := assessmentGlobal[key]; ok {
				mergeAssessment(&current, a)
				assessmentGlobal[key] = current
			} else {
				assessmentGlobal[key] = a
			}
		}

		title, cwd, id := s.Title, s.CWD, s.ID
		originator := s.Originator
		if opts.Redact {
			title, cwd, id = redactor.sessionFields(s)
			originator = ""
		}
		reviewUsage := reviewByParent[s.ID]
		denominator := ps.usage.Total + reviewUsage.Total
		reviewRatio := 0.0
		if denominator > 0 {
			reviewRatio = float64(reviewUsage.Total) / float64(denominator)
		}
		report.Sessions = append(report.Sessions, SessionView{
			ID:             id,
			Title:          title,
			CWD:            cwd,
			Category:       s.Category,
			Archived:       s.Archived,
			StartedAt:      s.StartedAt,
			UpdatedAt:      s.UpdatedAt,
			Model:          s.Model,
			Originator:     originator,
			Usage:          ps.usage,
			ReviewUsage:    reviewUsage,
			ReviewRatio:    reviewRatio,
			ReviewCount:    reviewsByParentCount[s.ID],
			Compactions:    compactions,
			ParseWarnings:  s.ParseWarnings,
			UsageReported:  s.UsageReported,
			EstimatedFloor: estimatedFloorForView(s),
		})
	}

	for _, a := range assessmentGlobal {
		report.Summary.GuardianReviews++
		status := normalizeAssessmentStatus(a.Status)
		switch status {
		case "approved":
			report.Summary.GuardianApproved++
		case "denied":
			report.Summary.GuardianDenied++
		case "timed_out":
			report.Summary.GuardianTimedOut++
		case "failed":
			report.Summary.GuardianFailed++
		}
		signature := a.CommandSignature
		if signature == "" {
			if a.ActionType != "" {
				signature = "[" + a.ActionType + "]"
			} else {
				signature = "[unknown action]"
			}
		}
		risk, recommendation, reason := ClassifyCommand(signature, a.ActionType)
		displaySignature := signature
		if opts.Redact {
			displaySignature = PublicCommandSignature(signature)
		}
		commandKey := displaySignature + "\x00" + risk + "\x00" + recommendation
		stat := commandMap[commandKey]
		if stat == nil {
			stat = &CommandStat{
				Signature:      displaySignature,
				RiskClass:      risk,
				Recommendation: recommendation,
				Reason:         reason,
			}
			commandMap[commandKey] = stat
		}
		stat.Count++
		switch status {
		case "approved":
			stat.Approved++
		case "denied":
			stat.Denied++
		case "timed_out":
			stat.TimedOut++
		}
	}

	denominator := report.Summary.UserTokens.Total + report.Summary.AutoReviewTokens.Total
	if denominator > 0 {
		report.Summary.AutoReviewRatio = float64(report.Summary.AutoReviewTokens.Total) / float64(denominator)
	}
	report.Summary.DataFiles = report.Diagnostics.SessionFiles + report.Diagnostics.ArchivedFiles

	if opts.Days > 0 {
		for d := cutoff; !d.After(now.Local()); d = d.AddDate(0, 0, 1) {
			key := d.Format("2006-01-02")
			if daily[key] == nil {
				daily[key] = &DailyView{Date: key}
			}
		}
	}
	for _, d := range daily {
		report.Daily = append(report.Daily, *d)
	}
	sort.Slice(report.Daily, func(i, j int) bool { return report.Daily[i].Date < report.Daily[j].Date })
	for _, stat := range commandMap {
		report.Commands = append(report.Commands, *stat)
	}
	sort.Slice(report.Commands, func(i, j int) bool {
		if report.Commands[i].Count == report.Commands[j].Count {
			return report.Commands[i].Signature < report.Commands[j].Signature
		}
		return report.Commands[i].Count > report.Commands[j].Count
	})
	sort.SliceStable(report.Sessions, func(i, j int) bool {
		return report.Sessions[i].UpdatedAt.After(report.Sessions[j].UpdatedAt)
	})
	return report
}

func usageForPeriod(s Session, cutoff time.Time) Usage {
	if cutoff.IsZero() {
		return s.Usage
	}
	var out Usage
	for date, u := range s.DailyUsage {
		if dateInPeriod(date, cutoff) {
			out = out.Add(u)
		}
	}
	return out
}

func dateInPeriod(date string, cutoff time.Time) bool {
	if cutoff.IsZero() {
		return true
	}
	t, err := time.ParseInLocation("2006-01-02", date, cutoff.Location())
	if err != nil {
		return false
	}
	return !t.Before(cutoff)
}

func inPeriod(t time.Time, cutoff time.Time) bool {
	if cutoff.IsZero() {
		return true
	}
	if t.IsZero() {
		return false
	}
	return !t.Before(cutoff)
}

func hasAssessmentInPeriod(s Session, cutoff time.Time) bool {
	for _, a := range s.Assessments {
		if inPeriod(a.At, cutoff) {
			return true
		}
	}
	return false
}

func countTimes(times []time.Time, cutoff time.Time) int {
	n := 0
	for _, t := range times {
		if inPeriod(t, cutoff) {
			n++
		}
	}
	return n
}

func normalizeAssessmentStatus(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case s == "approved" || s == "allow" || s == "allowed":
		return "approved"
	case s == "denied" || s == "rejected" || s == "deny":
		return "denied"
	case strings.Contains(s, "timeout") || strings.Contains(s, "timed_out"):
		return "timed_out"
	case strings.Contains(s, "fail") || strings.Contains(s, "error") || strings.Contains(s, "cancel"):
		return "failed"
	default:
		return s
	}
}

func estimatedFloorForView(s Session) int64 {
	if s.UsageReported {
		return 0
	}
	return s.EstimatedFloor
}

type redactor struct {
	home       string
	projectIDs map[string]string
	sessionIDs map[string]string
}

func newRedactorForSessions(home string, sessions []Session) redactor {
	paths := make([]string, 0)
	seen := make(map[string]bool)
	for _, s := range sessions {
		if s.CWD == "" || seen[s.CWD] {
			continue
		}
		seen[s.CWD] = true
		paths = append(paths, s.CWD)
	}
	sort.Strings(paths)
	r := redactor{
		home:       home,
		projectIDs: make(map[string]string),
		sessionIDs: make(map[string]string),
	}
	for i, p := range paths {
		r.projectIDs[p] = fmt.Sprintf("PROJECT_%02d", i+1)
	}

	ordered := append([]Session(nil), sessions...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Category == ordered[j].Category {
			return ordered[i].ID < ordered[j].ID
		}
		return ordered[i].Category < ordered[j].Category
	})
	counters := map[string]int{}
	for _, s := range ordered {
		if s.ID == "" {
			continue
		}
		prefix := "SESSION"
		switch s.Category {
		case "auto_review":
			prefix = "AUTO_REVIEW"
		case "subagent":
			prefix = "SUBAGENT"
		}
		counters[prefix]++
		r.sessionIDs[s.ID] = fmt.Sprintf("%s_%02d", prefix, counters[prefix])
	}
	return r
}

func (r redactor) redactHome() string {
	if strings.Contains(r.home, `\`) || (len(r.home) >= 2 && r.home[1] == ':') {
		return `%USERPROFILE%\.codex`
	}
	return `~/.codex`
}

func (r redactor) sessionFields(s Session) (title, cwd, id string) {
	alias := r.sessionIDs[s.ID]
	if alias == "" {
		alias = "SESSION_UNKNOWN"
	}
	if s.Category == "auto_review" {
		return "Auto-review · " + alias, "[INTERNAL GUARDIAN]", alias
	}
	if s.Category == "subagent" {
		return "Subagent · " + alias, "[INTERNAL SUBAGENT]", alias
	}
	project := r.projectIDs[s.CWD]
	if project == "" {
		project = "PROJECT_UNKNOWN"
	}
	return "[" + project + "] · " + alias, redactPathShape(s.CWD, project), alias
}

func redactPathShape(path, project string) string {
	if path == "" {
		return ""
	}
	if strings.Contains(path, `\`) || (len(path) >= 2 && path[1] == ':') {
		drive := "C:"
		if len(path) >= 2 && path[1] == ':' {
			drive = strings.ToUpper(path[:2])
		}
		return drive + `\Users\[USER]\Projects\[` + project + `]`
	}
	return `/home/[USER]/Projects/[` + project + `]`
}
