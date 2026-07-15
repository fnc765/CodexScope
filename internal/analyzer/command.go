package analyzer

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var simpleNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:@+-]{1,48}$`)

// NormalizeCommand returns a privacy-preserving command family. Arguments,
// paths, URLs, and prompt text are intentionally discarded.
func NormalizeCommand(command string) string {
	words := splitCommandWords(strings.TrimSpace(command))
	if len(words) == 0 {
		return ""
	}
	words = unwrapShell(words)
	if len(words) == 0 {
		return ""
	}
	cmd := executableName(words[0])
	lower := strings.ToLower(cmd)
	if lower == "" {
		return ""
	}

	canonical := map[string]string{
		"get-childitem": "Get-ChildItem", "gci": "Get-ChildItem", "ls": "ls", "dir": "dir",
		"get-content": "Get-Content", "gc": "Get-Content", "cat": "cat", "type": "type",
		"select-string": "Select-String", "sls": "Select-String",
		"remove-item": "Remove-Item", "ri": "Remove-Item", "rm": "rm", "del": "del", "erase": "erase",
		"set-content": "Set-Content", "out-file": "Out-File", "add-content": "Add-Content",
		"invoke-webrequest": "Invoke-WebRequest", "iwr": "Invoke-WebRequest",
		"invoke-restmethod": "Invoke-RestMethod", "irm": "Invoke-RestMethod",
		"copy-item": "Copy-Item", "move-item": "Move-Item", "new-item": "New-Item",
	}
	if v, ok := canonical[lower]; ok {
		cmd = v
	} else {
		cmd = lower
	}

	sub := ""
	if len(words) > 1 {
		candidate := strings.TrimSpace(words[1])
		if !strings.HasPrefix(candidate, "-") && simpleNamePattern.MatchString(candidate) {
			sub = strings.ToLower(candidate)
		}
	}

	switch lower {
	case "git", "go", "cargo", "dotnet", "docker", "kubectl", "mvn", "gradle", "gradlew", "terraform", "winget", "choco", "scoop", "pip", "pip3", "uv":
		if sub != "" {
			return cmd + " " + sub
		}
	case "npm", "pnpm", "yarn", "bun":
		if sub == "run" && len(words) > 2 && simpleNamePattern.MatchString(words[2]) {
			script := strings.ToLower(words[2])
			switch script {
			case "build", "test", "lint", "check", "typecheck", "dev", "start", "format":
				return cmd + " run " + script
			default:
				return cmd + " run <script>"
			}
		}
		if sub != "" {
			return cmd + " " + sub
		}
	case "python", "python3", "py", "node", "deno":
		if len(words) > 1 && !strings.HasPrefix(words[1], "-") {
			return cmd + " <script>"
		}
	}
	return cmd
}

func ClassifyCommand(signature, actionType string) (riskClass, recommendation, reason string) {
	s := strings.ToLower(strings.TrimSpace(signature))
	a := strings.ToLower(strings.TrimSpace(actionType))
	if s == "" {
		if strings.Contains(a, "patch") || strings.Contains(a, "write") {
			return "write", "要確認", "ファイル変更を伴う操作"
		}
		if strings.Contains(a, "mcp") || strings.Contains(a, "tool") {
			return "external", "要確認", "外部ツールの権限範囲を個別確認"
		}
		return "unknown", "要確認", "コマンド内容を特定できない"
	}

	first := strings.Fields(s)[0]
	if containsAnyPrefix(s,
		"rm", "del", "erase", "rmdir", "rd", "remove-item", "format", "diskpart", "shutdown",
		"git reset", "git clean", "git checkout", "git restore", "git rebase", "git push --force") {
		return "destructive", "許可非推奨", "削除・履歴変更・破壊的変更の可能性"
	}
	if containsAnyPrefix(s,
		"curl", "wget", "invoke-webrequest", "invoke-restmethod", "ssh", "scp", "sftp", "ftp",
		"netsh", "reg", "runas", "sudo", "winget install", "choco install", "scoop install",
		"pip install", "pip3 install", "uv pip", "npm install", "pnpm install", "yarn add") {
		return "network", "許可非推奨", "ネットワーク・管理者権限・依存追加を含み得る"
	}
	if containsAnyPrefix(s,
		"git add", "git commit", "git merge", "git cherry-pick", "git tag", "git branch",
		"set-content", "out-file", "add-content", "copy-item", "move-item", "new-item",
		"cp", "mv", "mkdir", "md", "touch") || strings.Contains(a, "patch") {
		return "write", "要確認", "ワークスペースを変更する操作"
	}
	if containsAnyPrefix(s,
		"pytest", "go test", "cargo test", "dotnet test", "mvn test", "gradle test", "gradlew test",
		"npm test", "npm run test", "pnpm test", "pnpm run test", "yarn test", "bun test") {
		return "test", "条件付き候補", "通常は検証用途だがテストコードの副作用を確認"
	}
	if containsAnyPrefix(s,
		"go build", "cargo build", "dotnet build", "mvn package", "gradle build", "gradlew build",
		"npm run build", "pnpm run build", "yarn build", "docker build") {
		return "build", "条件付き候補", "生成物やビルドスクリプトの副作用を確認"
	}
	if containsAnyPrefix(s,
		"git status", "git diff", "git log", "git show", "git branch", "git rev-parse", "git ls-files",
		"rg", "grep", "find", "findstr", "select-string", "ls", "dir", "get-childitem",
		"cat", "type", "get-content", "head", "tail", "pwd", "where", "which", "tree",
		"go env", "go list", "cargo metadata", "dotnet --info") {
		return "read_only", "許可候補", "読み取り中心で再実行頻度が高い"
	}
	if first == "powershell" || first == "pwsh" || first == "cmd" || first == "bash" || first == "sh" {
		return "shell", "要確認", "シェルラッパーだけでは内部操作を判定できない"
	}
	return "unknown", "要確認", "用途と副作用を個別確認"
}

func containsAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if s == p || strings.HasPrefix(s, p+" ") {
			return true
		}
	}
	return false
}

func executableName(v string) string {
	v = strings.Trim(v, "\"'")
	v = strings.ReplaceAll(v, `\`, `/`)
	v = filepath.Base(v)
	lower := strings.ToLower(v)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com", ".ps1", ".sh"} {
		if strings.HasSuffix(lower, ext) {
			v = v[:len(v)-len(ext)]
			break
		}
	}
	return v
}

func unwrapShell(words []string) []string {
	for len(words) > 0 {
		changed := false
		cmd := strings.ToLower(executableName(words[0]))
		switch cmd {
		case "cmd":
			if len(words) >= 3 && (strings.EqualFold(words[1], "/c") || strings.EqualFold(words[1], "/k")) {
				words = words[2:]
				if len(words) == 1 {
					words = splitCommandWords(words[0])
				}
				changed = true
			}
		case "powershell", "pwsh":
			for i := 1; i < len(words); i++ {
				arg := strings.ToLower(words[i])
				if arg == "-command" || arg == "-c" {
					words = words[i+1:]
					if len(words) == 1 {
						words = splitCommandWords(words[0])
					}
					changed = true
					break
				}
			}
		case "bash", "sh", "zsh":
			if len(words) >= 3 && (words[1] == "-c" || words[1] == "-lc") {
				words = words[2:]
				if len(words) == 1 {
					words = splitCommandWords(words[0])
				}
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return words
}

func splitCommandWords(s string) []string {
	var out []string
	var b strings.Builder
	var quote rune
	runes := []rune(s)
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\\' && quote != '\'' && i+1 < len(runes) {
			next := runes[i+1]
			// Preserve ordinary Windows path separators. Treat backslash as an
			// escape only for quotes, backslashes, or unquoted whitespace.
			if next == quote || next == '\\' || (quote == 0 && unicode.IsSpace(next)) {
				b.WriteRune(next)
				i++
				continue
			}
			b.WriteRune(r)
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				b.WriteRune(r)
			}
			continue
		}
		if r == '\'' || r == '"' || r == '`' {
			quote = r
			continue
		}
		if unicode.IsSpace(r) {
			flush()
			continue
		}
		b.WriteRune(r)
	}
	flush()
	return out
}

// PublicCommandSignature removes custom executable and action names while
// preserving known command families that are useful in a publication-safe
// report. NormalizeCommand has already removed arguments and paths.
func PublicCommandSignature(signature string) string {
	signature = strings.TrimSpace(signature)
	if signature == "" {
		return "[unknown action]"
	}
	if strings.HasPrefix(signature, "[") {
		return "[non-command action]"
	}
	first := strings.ToLower(strings.Fields(signature)[0])
	known := map[string]bool{
		"git": true, "go": true, "cargo": true, "dotnet": true, "docker": true, "kubectl": true,
		"mvn": true, "gradle": true, "gradlew": true, "terraform": true, "winget": true,
		"choco": true, "scoop": true, "pip": true, "pip3": true, "uv": true,
		"npm": true, "pnpm": true, "yarn": true, "bun": true,
		"python": true, "python3": true, "py": true, "node": true, "deno": true,
		"pytest": true, "rg": true, "grep": true, "find": true, "findstr": true,
		"ls": true, "dir": true, "cat": true, "type": true, "head": true, "tail": true,
		"pwd": true, "where": true, "which": true, "tree": true,
		"get-childitem": true, "get-content": true, "select-string": true,
		"remove-item": true, "set-content": true, "out-file": true, "add-content": true,
		"copy-item": true, "move-item": true, "new-item": true,
		"invoke-webrequest": true, "invoke-restmethod": true,
		"rm": true, "del": true, "erase": true, "rmdir": true, "rd": true,
		"cp": true, "mv": true, "mkdir": true, "md": true, "touch": true,
		"curl": true, "wget": true, "ssh": true, "scp": true, "sftp": true, "ftp": true,
		"netsh": true, "reg": true, "runas": true, "sudo": true,
		"powershell": true, "pwsh": true, "cmd": true, "bash": true, "sh": true, "zsh": true,
		"format": true, "diskpart": true, "shutdown": true,
	}
	if !known[first] {
		return "[custom command]"
	}
	return signature
}
