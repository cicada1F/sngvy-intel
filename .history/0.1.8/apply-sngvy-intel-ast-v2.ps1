$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

$expectedBranch = "integrate/trafficguard-ast-v0.1.8"
$branch = (& git branch --show-current).Trim()
if ($LASTEXITCODE -ne 0) { throw "Не удалось определить текущую Git-ветку." }
if ($branch -ne $expectedBranch) {
    throw "Ожидалась ветка '$expectedBranch', текущая ветка: '$branch'. Ничего не изменено."
}

$dirty = @(& git status --porcelain)
if ($LASTEXITCODE -ne 0) { throw "Не удалось проверить git status." }
if ($dirty.Count -gt 0) {
    throw "Рабочая копия не чистая. Сначала сохрани или убери локальные изменения; скрипт ничего не перезаписывает."
}

$root = (& git rev-parse --show-toplevel).Trim()
if ($LASTEXITCODE -ne 0 -or -not $root) { throw "Не удалось определить корень репозитория." }
Set-Location $root

$analyzerPath = Join-Path $root "internal/trafficguardast/analyzer.go"
$testsPath = Join-Path $root "internal/trafficguardast/analyzer_test.go"
$outboxTestsPath = Join-Path $root "internal/store/outbox_test.go"

foreach ($path in @($analyzerPath, $testsPath, $outboxTestsPath)) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
        throw "Не найден обязательный файл: $path"
    }
}

$analyzer = [System.IO.File]::ReadAllText($analyzerPath, [System.Text.Encoding]::UTF8)
$tests = [System.IO.File]::ReadAllText($testsPath, [System.Text.Encoding]::UTF8)
$outboxTests = [System.IO.File]::ReadAllText($outboxTestsPath, [System.Text.Encoding]::UTF8)

# Normalize Windows CRLF worktrees before exact-anchor checks; gofmt restores canonical Go formatting.
$analyzer = $analyzer.Replace("`r`n", "`n")
$tests = $tests.Replace("`r`n", "`n")
$outboxTests = $outboxTests.Replace("`r`n", "`n")

function Replace-ExactlyOnce {
    param(
        [string]$Text,
        [string]$Old,
        [string]$New,
        [string]$Label
    )
    $count = ([regex]::Matches($Text, [regex]::Escape($Old))).Count
    if ($count -ne 1) {
        throw "Preflight '$Label': ожидалось ровно одно совпадение, найдено $count. Файлы не записаны."
    }
    return $Text.Replace($Old, $New)
}

# Version the analyzer because persisted AST rows are immutable and keyed by analyzer version.
$analyzer = Replace-ExactlyOnce $analyzer `
    'const AnalyzerVersion = "trafficguard-go-ast-v1"' `
    "const AnalyzerVersion = `"trafficguard-go-ast-v2`"`r`n`r`nconst maxSourceBytes = 8 << 20" `
    "AST analyzer version"

$oldInit = "result := Result{Path: path, ContentSHA: fmt.Sprintf(`"%x`", sum), Analyzer: AnalyzerVersion}` + "`n" +
           "`tfset := token.NewFileSet()"
$newInit = "result := Result{Path: path, ContentSHA: fmt.Sprintf(`"%x`", sum), Analyzer: AnalyzerVersion}" + "`n" +
           "`tif len(src) > maxSourceBytes {" + "`n" +
           "`t`tresult.Diagnostics = append(result.Diagnostics, ParseDiagnostic{Message: fmt.Sprintf(`"source exceeds AST size limit: %d bytes (maximum %d)`", len(src), maxSourceBytes)})" + "`n" +
           "`t`treturn result" + "`n" +
           "`t}" + "`n" +
           "`tfset := token.NewFileSet()"
$analyzer = Replace-ExactlyOnce $analyzer $oldInit $newInit "AST source-size guard"

$newClassifier = @'
func classifyCall(callee string, call *ast.CallExpr, fset *token.FileSet) []classification {
	lower := strings.ToLower(callee)
	literals := make([]string, len(call.Args))
	for i, arg := range call.Args {
		if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if value, err := strconv.Unquote(lit.Value); err == nil {
				literals[i] = value
			} else {
				literals[i] = lit.Value
			}
		}
	}

	var out []classification
	add := func(kind, evidence string) {
		out = append(out, classification{kind: kind, evidence: []string{evidence}})
	}

	isExec := strings.HasSuffix(lower, "exec.command") || strings.HasSuffix(lower, "exec.commandcontext")
	var invocations []commandInvocation
	if isExec {
		execArgs := literals
		if strings.HasSuffix(lower, "exec.commandcontext") {
			if len(execArgs) == 0 {
				execArgs = nil
			} else {
				execArgs = execArgs[1:] // CommandContext's first argument is context.Context.
			}
		}
		invocations = extractExecInvocations(execArgs)
	} else {
		// Existing generic wrappers such as run("iptables", "-F") are retained
		// as lexical evidence. This does not prove that the wrapper executes it.
		invocations = extractCommandInvocation(literals)
	}

	for _, invocation := range invocations {
		add("command-execution:"+invocation.name, "call arguments identify executable "+invocation.name)
		if isDestructiveCommand(invocation.name, invocation.args) {
			add("firewall-destructive-operation", "parsed command arguments contain a destructive firewall operation")
		}
		if invocation.name == "systemctl" {
			add("systemd-persistence", "command arguments invoke systemctl")
		}
	}

	if strings.Contains(lower, "iptables") {
		add("firewall-iptables", "call expression references iptables")
	}
	if strings.Contains(lower, "ip6tables") {
		add("firewall-ip6tables", "call expression references ip6tables")
	}
	if strings.Contains(lower, "ipset") {
		add("ipset-management", "call expression references ipset")
	}
	if strings.Contains(lower, "systemctl") {
		add("systemd-persistence", "call expression references systemctl")
	}
	if (strings.HasSuffix(lower, "http.get") || strings.HasSuffix(lower, "http.post") || strings.HasSuffix(lower, "client.do")) && hasStringLiteral(call) {
		add("network-list-download", "HTTP request call has a string-literal argument; URL semantics require review")
	}
	return dedupeClassifications(out)
}

type commandInvocation struct {
	name string
	args []string
}

func extractExecInvocations(args []string) []commandInvocation {
	if len(args) == 0 || args[0] == "" {
		return nil
	}
	if isShell(commandName(args[0])) {
		for i := 1; i+1 < len(args); i++ {
			if args[i] == "-c" || args[i] == "/c" {
				return parseShellInvocations(args[i+1])
			}
		}
		return nil
	}
	return extractCommandInvocation(args)
}

func extractCommandInvocation(tokens []string) []commandInvocation {
	for i := 0; i < len(tokens); {
		if tokens[i] == "" {
			return nil
		}
		name := commandName(tokens[i])
		if isTrackedCommand(name) {
			return []commandInvocation{{name: name, args: append([]string(nil), tokens[i+1:]...)}}
		}
		if isShell(name) {
			for j := i + 1; j+1 < len(tokens); j++ {
				if tokens[j] == "-c" || tokens[j] == "/c" {
					return parseShellInvocations(tokens[j+1])
				}
			}
			return nil
		}

		switch name {
		case "sudo":
			i++
			for i < len(tokens) {
				option := tokens[i]
				if option == "--" {
					i++
					break
				}
				if !strings.HasPrefix(option, "-") {
					break
				}
				if sudoOptionTakesValue(option) && i+1 < len(tokens) {
					i += 2
				} else {
					i++
				}
			}
		case "env":
			i++
			for i < len(tokens) {
				option := tokens[i]
				if option == "--" {
					i++
					break
				}
				if strings.HasPrefix(option, "-") {
					if envOptionTakesValue(option) && i+1 < len(tokens) {
						i += 2
					} else {
						i++
					}
					continue
				}
				if strings.Contains(option, "=") {
					i++
					continue
				}
				break
			}
		case "nohup":
			i++
			if i < len(tokens) && tokens[i] == "--" {
				i++
			}
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				i++
			}
		default:
			return nil
		}
	}
	return nil
}

func sudoOptionTakesValue(option string) bool {
	switch option {
	case "-u", "--user", "-g", "--group", "-h", "--host", "-p", "--prompt",
		"-C", "--close-from", "-r", "--role", "-t", "--type",
		"-T", "--command-timeout", "-D", "--chdir", "-R", "--chroot":
		return true
	default:
		return false
	}
}

func envOptionTakesValue(option string) bool {
	switch option {
	case "-u", "--unset", "-C", "--chdir", "-S", "--split-string":
		return true
	default:
		return false
	}
}

func parseShellInvocations(command string) []commandInvocation {
	tokens := shellWords(command)
	var out []commandInvocation
	var segment []string
	flush := func() {
		if len(segment) > 0 {
			out = append(out, extractCommandInvocation(segment)...)
			segment = nil
		}
	}
	for _, token := range tokens {
		switch token {
		case ";", "&&", "||", "|":
			flush()
		default:
			segment = append(segment, token)
		}
	}
	flush()
	return out
}

// shellWords is deliberately a small lexical tokenizer, not a POSIX/PowerShell
// interpreter. It preserves quoted words and command separators but does not
// evaluate substitutions, variables, redirections, functions, or shell scripts.
func shellWords(value string) []string {
	var words []string
	var current strings.Builder
	var quote byte
	escaped := false
	started := false
	flush := func() {
		if started {
			words = append(words, current.String())
			current.Reset()
			started = false
		}
	}

	for i := 0; i < len(value); i++ {
		c := value[i]
		if escaped {
			current.WriteByte(c)
			escaped = false
			started = true
			continue
		}
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			} else {
				current.WriteByte(c)
			}
			started = true
			continue
		}
		if quote == '"' {
			if c == '"' {
				quote = 0
				continue
			}
			if c == '\\' && i+1 < len(value) {
				i++
				current.WriteByte(value[i])
				started = true
				continue
			}
			current.WriteByte(c)
			started = true
			continue
		}
		if c == '\\' {
			escaped = true
			started = true
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			started = true
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' {
			flush()
			continue
		}
		if c == '\n' || c == ';' || c == '|' || c == '&' {
			flush()
			operator := string(c)
			if (c == '|' || c == '&') && i+1 < len(value) && value[i+1] == c {
				operator += operator
				i++
			}
			words = append(words, operator)
			continue
		}
		current.WriteByte(c)
		started = true
	}
	if escaped {
		current.WriteByte('\\')
	}
	flush()
	return words
}

func commandName(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Trim(value, `"'`)
	if index := strings.LastIndexAny(value, `/\`); index >= 0 {
		value = value[index+1:]
	}
	return value
}

func isShell(name string) bool {
	switch name {
	case "sh", "bash", "dash", "ash", "zsh", "ksh":
		return true
	default:
		return false
	}
}

func isTrackedCommand(name string) bool {
	switch name {
	case "iptables", "ip6tables", "ipset", "systemctl":
		return true
	default:
		return false
	}
}

func isDestructiveCommand(command string, args []string) bool {
	switch command {
	case "iptables", "ip6tables":
		for _, arg := range args {
			switch arg {
			case "-F", "--flush", "-X", "--delete-chain", "-D", "--delete", "-Z", "--zero":
				return true
			}
		}
	case "ipset":
		switch firstIPSetAction(args) {
		case "destroy", "flush", "del", "restore", "swap":
			return true
		}
	}
	return false
}

func firstIPSetAction(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := strings.ToLower(args[i])
		switch arg {
		case "-exist", "-quiet", "-resolve", "-sorted", "-name", "-terse":
			continue
		case "-file", "-output":
			i++
			continue
		default:
			if strings.HasPrefix(arg, "-") {
				continue
			}
			return arg
		}
	}
	return ""
}

func hasStringLiteral(call *ast.CallExpr) bool {
'@

$pattern = '(?s)func classifyCall\(callee string, call \*ast\.CallExpr, fset \*token\.FileSet\) \[\]classification \{.*?\nfunc hasStringLiteral\(call \*ast\.CallExpr\) bool \{'
$matches = [regex]::Matches($analyzer, $pattern)
if ($matches.Count -ne 1) {
    throw "Preflight classifier: ожидался один блок classifyCall, найдено $($matches.Count). Файлы не записаны."
}
$analyzer = [regex]::Replace(
    $analyzer,
    $pattern,
    [System.Text.RegularExpressions.MatchEvaluator]{ param($match) $newClassifier }
)

$hasAnyPattern = '(?s)\nfunc hasAny\(value string, needles \.\.\.string\) bool \{.*?\n\}\n'
$hasAnyMatches = [regex]::Matches($analyzer, $hasAnyPattern)
if ($hasAnyMatches.Count -ne 1) {
    throw "Preflight hasAny: ожидался один устаревший helper, найдено $($hasAnyMatches.Count). Файлы не записаны."
}
$analyzer = [regex]::Replace($analyzer, $hasAnyPattern, "`n")

if ($tests -notmatch 'func TestAnalyzePreservesCaseForFirewallOptions') {
    $newTests = @'

func TestAnalyzePreservesCaseForFirewallOptions(t *testing.T) {
	source := []byte(`package main
func Configure() {
  run("iptables", "-f", "INPUT")
  run("ip6tables", "-F", "INPUT")
}
`)
	got := Analyze("main.go", source)
	destructive := 0
	for _, call := range got.Calls {
		if call.Kind == "firewall-destructive-operation" {
			destructive++
			if call.Expression != `run("ip6tables", "-F", "INPUT")` {
				t.Fatalf("unexpected destructive evidence; lowercase -f may have matched: %#v", call)
			}
		}
	}
	if destructive != 1 {
		t.Fatalf("expected exactly one destructive operation, got %d: %#v", destructive, got.Calls)
	}
}

func TestAnalyzeRecognizesAbsoluteCommandPathsAndWrappers(t *testing.T) {
	source := []byte(`package main
import "os/exec"
func Configure() {
  exec.Command("/usr/sbin/ipset", "destroy", "blocked").Run()
  exec.Command("/bin/systemctl", "enable", "agent.service").Run()
  exec.Command("sudo", "-n", "/usr/sbin/iptables", "-F", "INPUT").Run()
  exec.Command("env", "NFT=1", "/usr/sbin/ip6tables", "-X", "CHAIN").Run()
  exec.Command("nohup", "/usr/sbin/iptables", "-D", "INPUT", "1").Run()
}
`)
	got := Analyze("main.go", source)
	counts := map[string]int{}
	for _, call := range got.Calls {
		counts[call.Kind]++
	}
	for kind, want := range map[string]int{
		"command-execution:ipset":     1,
		"command-execution:systemctl": 1,
		"command-execution:iptables":  2,
		"command-execution:ip6tables": 1,
		"systemd-persistence":         1,
		"firewall-destructive-operation": 4,
	} {
		if counts[kind] != want {
			t.Errorf("%s count = %d, want %d; calls=%#v", kind, counts[kind], want, got.Calls)
		}
	}
}

func TestAnalyzeRecognizesShellSegmentsAndIgnoresEchoText(t *testing.T) {
	source := []byte(`package main
import "os/exec"
func Apply() {
  exec.Command("bash", "-c", "echo iptables -F; /usr/sbin/iptables -F; ip6tables -X CHAIN").Run()
  exec.Command("bash", "-c", "echo iptables -F").Run()
}
`)
	got := Analyze("main.go", source)
	counts := map[string]int{}
	for _, call := range got.Calls {
		counts[call.Kind]++
	}
	if counts["command-execution:iptables"] != 1 || counts["command-execution:ip6tables"] != 1 {
		t.Fatalf("shell command extraction was incorrect: %#v", got.Calls)
	}
	if counts["firewall-destructive-operation"] != 2 {
		t.Fatalf("expected two destructive shell operations: %#v", got.Calls)
	}
}

func TestAnalyzeRecognizesShellNestedUnderSudo(t *testing.T) {
	source := []byte(`package main
import "os/exec"
func Apply() {
  exec.Command("sudo", "-n", "bash", "-c", "/usr/sbin/iptables -F").Run()
}
`)
	got := Analyze("main.go", source)
	for _, call := range got.Calls {
		if call.Kind == "firewall-destructive-operation" && call.Callee == "exec.Command" {
			return
		}
	}
	t.Fatalf("nested sudo shell command was not recognized: %#v", got.Calls)
}

func TestAnalyzeRejectsOversizedSource(t *testing.T) {
	source := make([]byte, maxSourceBytes+1)
	got := Analyze("large.go", source)
	if len(got.Diagnostics) != 1 || len(got.Symbols) != 0 || got.ContentSHA == "" {
		t.Fatalf("oversized source was not rejected safely: %#v", got)
	}
}
'@
    $tests = $tests.TrimEnd() + "`n" + $newTests + "`n"
}

$outboxTests = Replace-ExactlyOnce $outboxTests `
    'time.Now().Add(time.Second), 2)' `
    'time.Now().Add(-time.Second), 2)' `
    "deterministic outbox retry test"

# All anchors have been checked. Create recoverable backups before writing.
$backup = Join-Path $env:TEMP ("sngvy-intel-ast-v2-" + (Get-Date -Format "yyyyMMdd-HHmmss"))
New-Item -ItemType Directory -Path $backup -Force | Out-Null
foreach ($relative in @(
    "internal/trafficguardast/analyzer.go",
    "internal/trafficguardast/analyzer_test.go",
    "internal/store/outbox_test.go"
)) {
    $sourcePath = Join-Path $root $relative
    $backupPath = Join-Path $backup $relative
    New-Item -ItemType Directory -Path (Split-Path $backupPath -Parent) -Force | Out-Null
    Copy-Item -LiteralPath $sourcePath -Destination $backupPath
}
$badPatch = Join-Path $root "sngvy-intel-trafficguard-ast-hardening.patch"
if (Test-Path -LiteralPath $badPatch) {
    Copy-Item -LiteralPath $badPatch -Destination (Join-Path $backup "sngvy-intel-trafficguard-ast-hardening.patch")
}

$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText($analyzerPath, $analyzer, $utf8NoBom)
[System.IO.File]::WriteAllText($testsPath, $tests, $utf8NoBom)
[System.IO.File]::WriteAllText($outboxTestsPath, $outboxTests, $utf8NoBom)

$gofmt = Get-Command gofmt -ErrorAction SilentlyContinue
if (-not $gofmt) {
    throw "Изменения записаны и резервная копия создана в '$backup', но gofmt не найден. Установи/добавь Go в PATH и выполни gofmt вручную."
}
& gofmt -w $analyzerPath $testsPath $outboxTestsPath
if ($LASTEXITCODE -ne 0) {
    throw "gofmt завершился с ошибкой. Резервная копия: $backup"
}

$badPatch = Join-Path $root "sngvy-intel-trafficguard-ast-hardening.patch"
if (Test-Path -LiteralPath $badPatch) {
    Remove-Item -LiteralPath $badPatch -Force
}

Write-Host ""
Write-Host "AST v2 и детерминированный outbox test применены."
Write-Host "Резервная копия: $backup"
Write-Host ""
Write-Host "Теперь выполни проверки:"
Write-Host "  go test ./internal/trafficguardast -count=1"
Write-Host "  go test ./internal/store -run '^TestFailOutboxRetriesThenDeadLettersAtomically$' -count=1"
Write-Host "  go test ./..."
Write-Host "  go vet ./..."
Write-Host "  git diff --check"
Write-Host ""
Write-Host "Ничего не коммитилось и не отправлялось."
