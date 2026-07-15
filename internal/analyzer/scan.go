package analyzer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const maxJSONLineBytes = 16 << 20 // 16 MiB; token_count/session_meta lines are far smaller.

type envelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

// DefaultCodexHome returns the supported Codex data root. CODEX_HOME takes
// precedence; otherwise the documented ~/.codex default is used.
func DefaultCodexHome() string {
	if v := strings.TrimSpace(os.Getenv("CODEX_HOME")); v != "" {
		return filepath.Clean(v)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".codex"
	}
	return filepath.Join(home, ".codex")
}

func Scan(ctx context.Context, codexHome string) (Snapshot, error) {
	started := time.Now()
	if strings.TrimSpace(codexHome) == "" {
		codexHome = DefaultCodexHome()
	}
	abs, err := filepath.Abs(codexHome)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resolve Codex home: %w", err)
	}
	codexHome = filepath.Clean(abs)
	if info, statErr := os.Stat(codexHome); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return Snapshot{
				CodexHome:   codexHome,
				GeneratedAt: time.Now(),
				Diagnostics: Diagnostics{ScanDurationMS: time.Since(started).Milliseconds()},
			}, nil
		}
		return Snapshot{}, fmt.Errorf("stat Codex home: %w", statErr)
	} else if !info.IsDir() {
		return Snapshot{}, fmt.Errorf("Codex home is not a directory: %s", codexHome)
	}

	index, indexRows, indexErrors := loadSessionIndex(filepath.Join(codexHome, "session_index.jsonl"))
	files, archivedCount, err := collectSessionFiles(ctx, codexHome)
	if err != nil {
		return Snapshot{}, err
	}

	type result struct {
		session Session
		err     error
	}
	workerCount := runtime.NumCPU()
	if workerCount > 8 {
		workerCount = 8
	}
	if workerCount < 1 {
		workerCount = 1
	}
	jobs := make(chan sessionFile)
	results := make(chan result)
	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				s, parseErr := parseSessionFile(ctx, f.path, f.archived)
				results <- result{session: s, err: parseErr}
			}
		}()
	}
	go func() {
		defer close(results)
		wg.Wait()
	}()
	go func() {
		defer close(jobs)
		for _, f := range files {
			select {
			case <-ctx.Done():
				return
			case jobs <- f:
			}
		}
	}()

	sessions := make([]Session, 0, len(files))
	diagnostics := Diagnostics{
		SessionFiles:       len(files) - archivedCount,
		ArchivedFiles:      archivedCount,
		SessionIndexRows:   indexRows,
		SessionIndexErrors: indexErrors,
	}
	for r := range results {
		if r.err != nil {
			if errors.Is(r.err, context.Canceled) {
				return Snapshot{}, r.err
			}
			// A single unreadable transcript must not make the whole dashboard unusable.
			r.session.ParseWarnings++
		}
		if entry, ok := index[r.session.ID]; ok {
			if strings.TrimSpace(entry.Name) != "" {
				r.session.Title = strings.TrimSpace(entry.Name)
			}
			if entry.UpdatedAt.After(r.session.UpdatedAt) {
				r.session.UpdatedAt = entry.UpdatedAt
			}
		}
		if r.session.Title == "" {
			r.session.Title = fallbackTitle(r.session)
		}
		diagnostics.TotalBytes += r.session.FileSize
		diagnostics.ParseWarnings += r.session.ParseWarnings
		diagnostics.TrailingPartial += r.session.TrailingPartial
		diagnostics.OversizeLines += r.session.OversizeLines
		diagnostics.CounterResets += r.session.CounterResets
		sessions = append(sessions, r.session)
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}

	diagnostics.SQLiteFiles = inspectSQLiteFiles(codexHome)
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].UpdatedAt.Equal(sessions[j].UpdatedAt) {
			return sessions[i].ID < sessions[j].ID
		}
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	diagnostics.ScanDurationMS = time.Since(started).Milliseconds()
	return Snapshot{
		CodexHome:   codexHome,
		GeneratedAt: time.Now(),
		Sessions:    sessions,
		Diagnostics: diagnostics,
	}, nil
}

type sessionFile struct {
	path     string
	archived bool
}

func collectSessionFiles(ctx context.Context, home string) ([]sessionFile, int, error) {
	var files []sessionFile
	archivedCount := 0
	roots := []struct {
		path     string
		archived bool
	}{
		{filepath.Join(home, "sessions"), false},
		{filepath.Join(home, "archived_sessions"), true},
	}
	for _, root := range roots {
		if _, err := os.Stat(root.path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(root.path, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil // Continue around inaccessible entries.
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			name := strings.ToLower(d.Name())
			if strings.HasSuffix(name, ".jsonl") && strings.HasPrefix(name, "rollout-") {
				files = append(files, sessionFile{path: path, archived: root.archived})
				if root.archived {
					archivedCount++
				}
			}
			return nil
		})
		if err != nil {
			return nil, 0, fmt.Errorf("walk %s: %w", root.path, err)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files, archivedCount, nil
}

func parseSessionFile(ctx context.Context, path string, archived bool) (Session, error) {
	s := Session{
		Archived:   archived,
		Path:       path,
		DailyUsage: make(map[string]Usage),
	}
	info, statErr := os.Stat(path)
	if statErr == nil {
		s.FileSize = info.Size()
		s.FileModTime = info.ModTime()
	}
	f, err := os.Open(path)
	if err != nil {
		s.Path = path
		s.UpdatedAt = s.FileModTime
		return s, fmt.Errorf("open rollout: %w", err)
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, 256*1024)
	assessmentIndex := make(map[string]int)
	lineNumber := 0
	for {
		if err := ctx.Err(); err != nil {
			return s, err
		}
		line, final, oversized, readErr := readLineLimited(br, maxJSONLineBytes)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			s.ParseWarnings++
			return s, fmt.Errorf("read rollout: %w", readErr)
		}
		if len(line) == 0 && errors.Is(readErr, io.EOF) {
			break
		}
		lineNumber++
		if oversized {
			s.OversizeLines++
			s.ParseWarnings++
		} else if len(bytes.TrimSpace(line)) != 0 {
			var env envelope
			if err := decodeJSON(line, &env); err != nil {
				if final {
					s.TrailingPartial++
				} else {
					s.ParseWarnings++
				}
			} else {
				at := parseTime(env.Timestamp)
				if !at.IsZero() {
					if s.StartedAt.IsZero() || at.Before(s.StartedAt) {
						s.StartedAt = at
					}
					if at.After(s.UpdatedAt) {
						s.UpdatedAt = at
					}
				}
				processEnvelope(&s, env, at, assessmentIndex, lineNumber)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}

	if s.ID == "" {
		s.ID = idFromFilename(filepath.Base(path))
	}
	if s.StartedAt.IsZero() {
		s.StartedAt = s.FileModTime
	}
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = s.FileModTime
	}
	if s.UpdatedAt.Before(s.StartedAt) {
		s.UpdatedAt = s.StartedAt
	}
	finalizeSession(&s)
	return s, nil
}

func processEnvelope(s *Session, env envelope, at time.Time, assessmentIndex map[string]int, lineNumber int) {
	topType := strings.ToLower(strings.TrimSpace(env.Type))
	if bytes.Contains(env.Payload, []byte("codex-auto-review")) ||
		bytes.Contains(env.Payload, []byte("subagent_guardian")) {
		s.MarkerAutoReview = true
	}

	switch topType {
	case "session_meta":
		var p map[string]any
		if decodeJSON(env.Payload, &p) != nil {
			s.ParseWarnings++
			return
		}
		s.ID = firstString(p, "session_id", "id", "thread_id")
		s.ParentID = firstString(p, "parent_thread_id", "parent_id")
		s.CWD = firstString(p, "cwd", "working_directory")
		s.Originator = firstString(p, "originator")
		s.CLIVersion = firstString(p, "cli_version", "version")
		s.ThreadSource = strings.ToLower(firstString(p, "thread_source"))
		s.ModelProvider = firstString(p, "model_provider")
		s.Model = firstString(p, "model")
		s.Title = firstString(p, "thread_name", "title")
		s.Source, s.SubagentKind = parseSource(p["source"])
		if s.SubagentKind == "" {
			s.SubagentKind = strings.ToLower(firstString(p, "subagent_kind", "agent_role"))
		}
		if t := parseTime(firstString(p, "timestamp")); !t.IsZero() && s.StartedAt.IsZero() {
			s.StartedAt = t
		}
	case "event_msg":
		processEventMessage(s, env.Payload, at, assessmentIndex, lineNumber)
	case "compacted":
		s.CompactionAt = append(s.CompactionAt, nonZeroTime(at, s.UpdatedAt))
	case "turn_context", "turn_context_item", "task_started":
		var p map[string]any
		if decodeJSON(env.Payload, &p) == nil {
			if model := firstString(p, "model", "model_name"); model != "" {
				s.Model = model
				if strings.EqualFold(model, "codex-auto-review") {
					s.MarkerAutoReview = true
				}
			}
		}
	case "response_item":
		var p any
		if decodeJSON(env.Payload, &p) == nil {
			s.EstimatedFloor += estimateTokenFloor(p, "")
		}
	}
}

func processEventMessage(s *Session, raw json.RawMessage, at time.Time, assessmentIndex map[string]int, lineNumber int) {
	var p map[string]any
	if decodeJSON(raw, &p) != nil {
		s.ParseWarnings++
		return
	}
	eventType := strings.ToLower(firstString(p, "type"))
	switch eventType {
	case "token_count", "token_usage":
		info := asMap(p["info"])
		usageMap := asMap(info["total_token_usage"])
		if len(usageMap) == 0 {
			usageMap = asMap(p["total_token_usage"])
		}
		usage := parseUsage(usageMap)
		if !usage.IsZero() {
			s.TokenPoints = append(s.TokenPoints, TokenPoint{At: nonZeroTime(at, s.UpdatedAt), Usage: usage})
			s.UsageReported = true
		}
		if model := firstString(info, "model", "model_name"); model != "" {
			s.Model = model
			if strings.EqualFold(model, "codex-auto-review") {
				s.MarkerAutoReview = true
			}
		}
	case "guardian_assessment":
		assessment := parseAssessment(p, at, lineNumber)
		key := assessment.ID
		if key == "" {
			key = fmt.Sprintf("anonymous:%s:%s:%d", assessment.TurnID, assessment.CommandSignature, lineNumber)
		}
		if idx, ok := assessmentIndex[key]; ok {
			mergeAssessment(&s.Assessments[idx], assessment)
		} else {
			assessmentIndex[key] = len(s.Assessments)
			s.Assessments = append(s.Assessments, assessment)
		}
	case "context_compacted":
		s.CompactionAt = append(s.CompactionAt, nonZeroTime(at, s.UpdatedAt))
	case "thread_name_updated", "thread_name_changed":
		if name := firstString(p, "thread_name", "name", "title"); name != "" {
			s.Title = name
		}
	case "session_configured", "task_started", "turn_started":
		if model := firstString(p, "model", "model_name"); model != "" {
			s.Model = model
			if strings.EqualFold(model, "codex-auto-review") {
				s.MarkerAutoReview = true
			}
		}
	}
}

func finalizeSession(s *Session) {
	s.CompactionAt = dedupeNearbyTimes(s.CompactionAt, 2*time.Second)
	var prev Usage
	for _, point := range s.TokenPoints {
		delta, reset := point.Usage.Delta(prev)
		if reset && !prev.IsZero() {
			s.CounterResets++
		}
		s.Usage = s.Usage.Add(delta)
		day := dateKey(nonZeroTime(point.At, s.UpdatedAt))
		s.DailyUsage[day] = s.DailyUsage[day].Add(delta)
		prev = point.Usage
		s.LatestUsage = point.Usage
	}

	threadSource := strings.ToLower(s.ThreadSource)
	subagent := strings.ToLower(s.SubagentKind)
	model := strings.ToLower(s.Model)
	if s.MarkerAutoReview || model == "codex-auto-review" || subagent == "guardian" || subagent == "subagent_guardian" {
		s.Category = "auto_review"
	} else if threadSource == "subagent" || strings.Contains(threadSource, "subagent") || subagent != "" {
		s.Category = "subagent"
	} else {
		s.Category = "user"
	}
	for i := range s.Assessments {
		if s.Assessments[i].CommandSignature == "" {
			s.Assessments[i].CommandSignature = NormalizeCommand(s.Assessments[i].Command)
		}
	}
}

func dedupeNearbyTimes(values []time.Time, window time.Duration) []time.Time {
	if len(values) < 2 {
		return values
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Before(values[j]) })
	out := values[:0]
	for _, value := range values {
		if value.IsZero() {
			continue
		}
		if len(out) == 0 || value.Sub(out[len(out)-1]) > window {
			out = append(out, value)
		}
	}
	return out
}

func parseAssessment(p map[string]any, at time.Time, lineNumber int) Assessment {
	a := Assessment{
		ID:                firstString(p, "id", "review_id"),
		TurnID:            firstString(p, "turn_id"),
		Status:            strings.ToLower(firstString(p, "status")),
		RiskLevel:         strings.ToLower(firstString(p, "risk_level")),
		UserAuthorization: strings.ToLower(firstString(p, "user_authorization")),
		At:                at,
		StartedAtMS:       firstInt64(p, "started_at_ms"),
		CompletedAtMS:     firstInt64(p, "completed_at_ms"),
	}
	action := asMap(p["action"])
	a.ActionType = strings.ToLower(firstString(action, "type", "kind"))
	a.ActionSource = strings.ToLower(firstString(action, "source"))
	a.Command = commandString(action["command"])
	if a.Command == "" {
		a.Command = firstString(action, "tool_name", "name", "path")
	}
	if a.ActionType == "" && a.Command != "" {
		a.ActionType = "command"
	}
	a.CommandSignature = NormalizeCommand(a.Command)
	if a.ID == "" && a.CommandSignature == "" {
		a.ID = fmt.Sprintf("guardian-line-%d", lineNumber)
	}
	if a.At.IsZero() && a.StartedAtMS > 1_000_000_000_000 {
		a.At = time.UnixMilli(a.StartedAtMS)
	}
	return a
}

func mergeAssessment(dst *Assessment, src Assessment) {
	if dst.ID == "" {
		dst.ID = src.ID
	}
	if dst.TurnID == "" {
		dst.TurnID = src.TurnID
	}
	if src.Status != "" {
		dst.Status = src.Status
	}
	if src.RiskLevel != "" {
		dst.RiskLevel = src.RiskLevel
	}
	if src.UserAuthorization != "" {
		dst.UserAuthorization = src.UserAuthorization
	}
	if src.ActionType != "" {
		dst.ActionType = src.ActionType
	}
	if src.Command != "" {
		dst.Command = src.Command
		dst.CommandSignature = src.CommandSignature
	}
	if src.ActionSource != "" {
		dst.ActionSource = src.ActionSource
	}
	if dst.At.IsZero() || (!src.At.IsZero() && src.At.Before(dst.At)) {
		dst.At = src.At
	}
	if dst.StartedAtMS == 0 || (src.StartedAtMS != 0 && src.StartedAtMS < dst.StartedAtMS) {
		dst.StartedAtMS = src.StartedAtMS
	}
	if src.CompletedAtMS > dst.CompletedAtMS {
		dst.CompletedAtMS = src.CompletedAtMS
	}
}

func parseUsage(m map[string]any) Usage {
	u := Usage{
		Input:       firstInt64(m, "input_tokens"),
		CachedInput: firstInt64(m, "cached_input_tokens", "input_cached_tokens"),
		Output:      firstInt64(m, "output_tokens"),
		Reasoning:   firstInt64(m, "reasoning_output_tokens", "reasoning_tokens"),
		Total:       firstInt64(m, "total_tokens"),
	}
	if u.Total == 0 && (u.Input != 0 || u.Output != 0) {
		u.Total = u.Input + u.Output
	}
	return u
}

func loadSessionIndex(path string) (map[string]IndexEntry, int, int) {
	entries := make(map[string]IndexEntry)
	f, err := os.Open(path)
	if err != nil {
		return entries, 0, 0
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64*1024)
	rows, parseErrors := 0, 0
	for {
		line, _, oversized, readErr := readLineLimited(br, 2<<20)
		if len(bytes.TrimSpace(line)) > 0 {
			rows++
			if oversized {
				parseErrors++
			} else {
				var m map[string]any
				if decodeJSON(line, &m) != nil {
					parseErrors++
				} else {
					id := firstString(m, "id", "thread_id", "session_id")
					if id != "" {
						entries[id] = IndexEntry{
							ID:        id,
							Name:      firstString(m, "thread_name", "name", "title"),
							UpdatedAt: parseTime(firstString(m, "updated_at", "updatedAt")),
						}
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	return entries, rows, parseErrors
}

func inspectSQLiteFiles(home string) []SQLiteFile {
	patterns := []string{"state_*.sqlite", "logs_*.sqlite", "goals_*.sqlite", "*.db"}
	seen := make(map[string]bool)
	var out []SQLiteFile
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(filepath.Join(home, pattern))
		for _, path := range matches {
			if seen[path] {
				continue
			}
			seen[path] = true
			info, err := os.Stat(path)
			if err != nil || info.IsDir() {
				continue
			}
			d := SQLiteFile{
				Name:       filepath.Base(path),
				Kind:       sqliteKind(filepath.Base(path)),
				Size:       info.Size(),
				ModifiedAt: info.ModTime(),
			}
			if f, err := os.Open(path); err == nil {
				header := make([]byte, 100)
				if n, _ := io.ReadFull(f, header); n >= 18 && string(header[:16]) == "SQLite format 3\x00" {
					d.HeaderOK = true
					pageSize := int(binary.BigEndian.Uint16(header[16:18]))
					if pageSize == 1 {
						pageSize = 65536
					}
					d.PageSize = pageSize
				}
				_ = f.Close()
			}
			walPath := path + "-wal"
			if wi, err := os.Stat(walPath); err == nil && !wi.IsDir() {
				d.WALPresent = true
				d.WALSize = wi.Size()
				if wf, err := os.Open(walPath); err == nil {
					h := make([]byte, 32)
					if n, _ := io.ReadFull(wf, h); n == 32 {
						magic := binary.BigEndian.Uint32(h[:4])
						d.WALHeaderOK = magic == 0x377f0682 || magic == 0x377f0683
						pageSize := int64(binary.BigEndian.Uint32(h[8:12]))
						if pageSize > 0 && wi.Size() >= 32 {
							d.EstimatedWALFrames = (wi.Size() - 32) / (24 + pageSize)
						}
					}
					_ = wf.Close()
				}
			}
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func sqliteKind(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasPrefix(lower, "state_"):
		return "state"
	case strings.HasPrefix(lower, "logs_"):
		return "logs"
	case strings.HasPrefix(lower, "goals_"):
		return "goals"
	default:
		return "other"
	}
}

func readLineLimited(br *bufio.Reader, limit int) (line []byte, final bool, oversized bool, err error) {
	var buf bytes.Buffer
	for {
		frag, readErr := br.ReadSlice('\n')
		hadNewline := len(frag) > 0 && frag[len(frag)-1] == '\n'
		if hadNewline {
			frag = frag[:len(frag)-1]
			if len(frag) > 0 && frag[len(frag)-1] == '\r' {
				frag = frag[:len(frag)-1]
			}
		}
		if !oversized {
			remaining := limit - buf.Len()
			if len(frag) <= remaining {
				_, _ = buf.Write(frag)
			} else {
				if remaining > 0 {
					_, _ = buf.Write(frag[:remaining])
				}
				oversized = true
			}
		}
		switch {
		case readErr == nil:
			return buf.Bytes(), false, oversized, nil
		case errors.Is(readErr, bufio.ErrBufferFull):
			continue
		case errors.Is(readErr, io.EOF):
			return buf.Bytes(), true, oversized, io.EOF
		default:
			return buf.Bytes(), true, oversized, readErr
		}
	}
}

func decodeJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case string:
			if strings.TrimSpace(x) != "" {
				return x
			}
		case json.Number:
			return x.String()
		}
	}
	return ""
}

func firstInt64(m map[string]any, keys ...string) int64 {
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case json.Number:
			if n, err := x.Int64(); err == nil {
				return n
			}
			if f, err := x.Float64(); err == nil {
				return int64(f)
			}
		case float64:
			return int64(x)
		case int64:
			return x
		case int:
			return int64(x)
		}
	}
	return 0
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func parseSource(v any) (source, subagent string) {
	switch x := v.(type) {
	case string:
		return strings.ToLower(x), ""
	case map[string]any:
		if s := firstString(x, "type", "kind", "name"); s != "" {
			source = strings.ToLower(s)
		}
		if sub := asMap(x["subagent"]); len(sub) != 0 {
			subagent = strings.ToLower(firstString(sub, "other", "type", "name", "role"))
			if source == "" {
				source = "subagent"
			}
		}
		if subagent == "" {
			subagent = strings.ToLower(firstString(x, "other", "subagent_kind", "role"))
		}
	}
	return source, subagent
}

func commandString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	default:
		return ""
	}
}

func parseTime(v string) time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, v); err == nil {
			return t
		}
	}
	return time.Time{}
}

func dateKey(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.Local().Format("2006-01-02")
}

func nonZeroTime(a, fallback time.Time) time.Time {
	if !a.IsZero() {
		return a
	}
	return fallback
}

func fallbackTitle(s Session) string {
	if s.CWD != "" {
		clean := filepath.Clean(s.CWD)
		base := filepath.Base(clean)
		if base != "." && base != string(filepath.Separator) && base != "" {
			return base
		}
	}
	if len(s.ID) >= 8 {
		return "Session " + s.ID[:8]
	}
	if s.ID != "" {
		return "Session " + s.ID
	}
	return "Unknown session"
}

func idFromFilename(name string) string {
	name = strings.TrimSuffix(name, filepath.Ext(name))
	parts := strings.Split(name, "-")
	if len(parts) >= 6 {
		// UUIDs occupy the final five dash-separated fields.
		return strings.Join(parts[len(parts)-5:], "-")
	}
	return name
}

func estimateTokenFloor(v any, key string) int64 {
	switch x := v.(type) {
	case string:
		lowerKey := strings.ToLower(key)
		switch lowerKey {
		case "type", "role", "id", "call_id", "status", "phase", "name":
			return 0
		}
		// A deliberately conservative transcript-only floor. This is not mixed
		// with Codex-reported usage in aggregate totals.
		bytesN := len(x)
		runesN := utf8.RuneCountInString(x)
		a := (int64(bytesN) + 7) / 8
		b := (int64(runesN) + 3) / 4
		if b > a {
			return b
		}
		return a
	case []any:
		var n int64
		for _, item := range x {
			n += estimateTokenFloor(item, key)
		}
		return n
	case map[string]any:
		var n int64
		for k, item := range x {
			n += estimateTokenFloor(item, k)
		}
		return n
	default:
		return 0
	}
}
