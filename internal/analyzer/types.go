package analyzer

import "time"

// Usage mirrors the token counters persisted by Codex token_count events.
// CachedInput is a subset of Input and must not be added to Total.
type Usage struct {
	Input       int64 `json:"inputTokens"`
	CachedInput int64 `json:"cachedInputTokens"`
	Output      int64 `json:"outputTokens"`
	Reasoning   int64 `json:"reasoningOutputTokens"`
	Total       int64 `json:"totalTokens"`
}

func (u Usage) Add(v Usage) Usage {
	return Usage{
		Input:       u.Input + v.Input,
		CachedInput: u.CachedInput + v.CachedInput,
		Output:      u.Output + v.Output,
		Reasoning:   u.Reasoning + v.Reasoning,
		Total:       u.Total + v.Total,
	}
}

func (u Usage) IsZero() bool {
	return u.Input == 0 && u.CachedInput == 0 && u.Output == 0 && u.Reasoning == 0 && u.Total == 0
}

// Delta computes a non-negative cumulative-counter delta. If any primary
// counter decreases, the point is treated as a new segment and reset is true.
func (u Usage) Delta(prev Usage) (delta Usage, reset bool) {
	if u.Total < prev.Total || u.Input < prev.Input || u.Output < prev.Output {
		return u, true
	}
	delta = Usage{
		Input:       nonNegative(u.Input - prev.Input),
		CachedInput: nonNegative(u.CachedInput - prev.CachedInput),
		Output:      nonNegative(u.Output - prev.Output),
		Reasoning:   nonNegative(u.Reasoning - prev.Reasoning),
		Total:       nonNegative(u.Total - prev.Total),
	}
	return delta, false
}

func nonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

type TokenPoint struct {
	At    time.Time
	Usage Usage
}

type Assessment struct {
	ID                string    `json:"id"`
	TurnID            string    `json:"turnId,omitempty"`
	Status            string    `json:"status,omitempty"`
	RiskLevel         string    `json:"riskLevel,omitempty"`
	UserAuthorization string    `json:"userAuthorization,omitempty"`
	ActionType        string    `json:"actionType,omitempty"`
	Command           string    `json:"-"`
	CommandSignature  string    `json:"commandSignature,omitempty"`
	ActionSource      string    `json:"actionSource,omitempty"`
	At                time.Time `json:"at"`
	StartedAtMS       int64     `json:"startedAtMs,omitempty"`
	CompletedAtMS     int64     `json:"completedAtMs,omitempty"`
}

type Session struct {
	ID               string
	ParentID         string
	Title            string
	CWD              string
	Originator       string
	CLIVersion       string
	Source           string
	ThreadSource     string
	SubagentKind     string
	ModelProvider    string
	Model            string
	Archived         bool
	Path             string
	StartedAt        time.Time
	UpdatedAt        time.Time
	FileModTime      time.Time
	FileSize         int64
	Category         string
	Usage            Usage
	LatestUsage      Usage
	DailyUsage       map[string]Usage
	TokenPoints      []TokenPoint
	UsageReported    bool
	EstimatedFloor   int64
	CompactionAt     []time.Time
	Assessments      []Assessment
	ParseWarnings    int
	TrailingPartial  int
	OversizeLines    int
	CounterResets    int
	MarkerAutoReview bool
}

type IndexEntry struct {
	ID        string
	Name      string
	UpdatedAt time.Time
}

type SQLiteFile struct {
	Name               string    `json:"name"`
	Kind               string    `json:"kind"`
	Size               int64     `json:"size"`
	ModifiedAt         time.Time `json:"modifiedAt"`
	HeaderOK           bool      `json:"headerOk"`
	PageSize           int       `json:"pageSize,omitempty"`
	WALPresent         bool      `json:"walPresent"`
	WALSize            int64     `json:"walSize,omitempty"`
	WALHeaderOK        bool      `json:"walHeaderOk"`
	EstimatedWALFrames int64     `json:"estimatedWalFrames,omitempty"`
}

type Diagnostics struct {
	SessionFiles       int          `json:"sessionFiles"`
	ArchivedFiles      int          `json:"archivedFiles"`
	SessionIndexRows   int          `json:"sessionIndexRows"`
	SessionIndexErrors int          `json:"sessionIndexErrors"`
	TotalBytes         int64        `json:"totalBytes"`
	ParseWarnings      int          `json:"parseWarnings"`
	TrailingPartial    int          `json:"trailingPartialLines"`
	OversizeLines      int          `json:"oversizeLines"`
	CounterResets      int          `json:"counterResets"`
	SQLiteFiles        []SQLiteFile `json:"sqliteFiles"`
	ScanDurationMS     int64        `json:"scanDurationMs"`
}

type Snapshot struct {
	CodexHome   string
	GeneratedAt time.Time
	Sessions    []Session
	Diagnostics Diagnostics
}

type ReportOptions struct {
	Days            int
	IncludeArchived bool
	Redact          bool
	Now             time.Time
	Version         string
}

type Summary struct {
	ReportedTokens            Usage   `json:"reportedTokens"`
	UserTokens                Usage   `json:"userTokens"`
	AutoReviewTokens          Usage   `json:"autoReviewTokens"`
	OtherSubagentTokens       Usage   `json:"otherSubagentTokens"`
	EstimatedTokenFloor       int64   `json:"estimatedTokenFloor"`
	AutoReviewRatio           float64 `json:"autoReviewRatio"`
	SessionCount              int     `json:"sessionCount"`
	UserSessionCount          int     `json:"userSessionCount"`
	AutoReviewSessionCount    int     `json:"autoReviewSessionCount"`
	OtherSubagentSessionCount int     `json:"otherSubagentSessionCount"`
	ReportedSessionCount      int     `json:"reportedSessionCount"`
	GuardianReviews           int     `json:"guardianReviews"`
	GuardianApproved          int     `json:"guardianApproved"`
	GuardianDenied            int     `json:"guardianDenied"`
	GuardianTimedOut          int     `json:"guardianTimedOut"`
	GuardianFailed            int     `json:"guardianFailed"`
	Compactions               int     `json:"compactions"`
	ParseWarnings             int     `json:"parseWarnings"`
	DataFiles                 int     `json:"dataFiles"`
}

type SessionView struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	CWD            string    `json:"cwd"`
	Category       string    `json:"category"`
	Archived       bool      `json:"archived"`
	StartedAt      time.Time `json:"startedAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
	Model          string    `json:"model,omitempty"`
	Originator     string    `json:"originator,omitempty"`
	Usage          Usage     `json:"usage"`
	ReviewUsage    Usage     `json:"reviewUsage"`
	ReviewRatio    float64   `json:"reviewRatio"`
	ReviewCount    int       `json:"reviewCount"`
	Compactions    int       `json:"compactions"`
	ParseWarnings  int       `json:"parseWarnings"`
	UsageReported  bool      `json:"usageReported"`
	EstimatedFloor int64     `json:"estimatedFloor"`
}

type DailyView struct {
	Date       string `json:"date"`
	User       Usage  `json:"user"`
	AutoReview Usage  `json:"autoReview"`
	Subagent   Usage  `json:"subagent"`
}

type CommandStat struct {
	Signature      string `json:"signature"`
	Count          int    `json:"count"`
	Approved       int    `json:"approved"`
	Denied         int    `json:"denied"`
	TimedOut       int    `json:"timedOut"`
	RiskClass      string `json:"riskClass"`
	Recommendation string `json:"recommendation"`
	Reason         string `json:"reason"`
}

type Report struct {
	Version     string        `json:"version"`
	GeneratedAt time.Time     `json:"generatedAt"`
	CodexHome   string        `json:"codexHome"`
	Redacted    bool          `json:"redacted"`
	PeriodDays  int           `json:"periodDays"`
	Summary     Summary       `json:"summary"`
	Sessions    []SessionView `json:"sessions"`
	Daily       []DailyView   `json:"daily"`
	Commands    []CommandStat `json:"commands"`
	Diagnostics Diagnostics   `json:"diagnostics"`
	Methodology []string      `json:"methodology"`
}
