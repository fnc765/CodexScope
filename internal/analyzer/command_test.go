package analyzer

import "testing"

func TestNormalizeCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{`git diff -- C:\Users\Alice\secret.txt`, "git diff"},
		{`"C:\Program Files\Git\bin\git.exe" status --short`, "git status"},
		{`powershell -NoProfile -Command "Get-ChildItem -Recurse C:\Private"`, "Get-ChildItem"},
		{`cmd /c "pytest tests/test_api.py -q"`, "pytest"},
		{`bash -lc 'go test ./...'`, "go test"},
		{`python C:\Users\Alice\private_script.py --token secret`, "python <script>"},
		{`npm run build -- --mode production`, "npm run build"},
		{`npm run private-customer-deploy`, "npm run <script>"},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			if got := NormalizeCommand(tc.input); got != tc.want {
				t.Fatalf("NormalizeCommand(%q)=%q want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestClassifyCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		signature string
		risk      string
		rec       string
	}{
		{"git diff", "read_only", "許可候補"},
		{"pytest", "test", "条件付き候補"},
		{"go build", "build", "条件付き候補"},
		{"rm", "destructive", "許可非推奨"},
		{"Invoke-WebRequest", "network", "許可非推奨"},
		{"git commit", "write", "要確認"},
	}
	for _, tc := range tests {
		t.Run(tc.signature, func(t *testing.T) {
			risk, rec, _ := ClassifyCommand(tc.signature, "command")
			if risk != tc.risk || rec != tc.rec {
				t.Fatalf("got (%s,%s) want (%s,%s)", risk, rec, tc.risk, tc.rec)
			}
		})
	}
}

func TestPublicCommandSignature(t *testing.T) {
	t.Parallel()
	if got := PublicCommandSignature("secret-company-tool"); got != "[custom command]" {
		t.Fatalf("custom command=%q", got)
	}
	if got := PublicCommandSignature("git diff"); got != "git diff" {
		t.Fatalf("known command=%q", got)
	}
	if got := PublicCommandSignature("[private_tool]"); got != "[non-command action]" {
		t.Fatalf("action=%q", got)
	}
}
