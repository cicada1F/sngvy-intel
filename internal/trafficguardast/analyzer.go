// Package trafficguardast extracts structural, source-level facts from Go files.
// It intentionally does not claim type resolution, reachability, runtime behavior,
// or a security verdict. All findings are static AST observations.
package trafficguardast

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/scanner"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

const AnalyzerVersion = "trafficguard-go-ast-v2"

type Symbol struct {
	Name       string `json:"name"`
	Receiver   string `json:"receiver,omitempty"`
	Kind       string `json:"kind"`
	Line       int    `json:"line"`
	EndLine    int    `json:"end_line"`
	ContentSHA string `json:"content_sha256"`
}

type CallSite struct {
	Caller     string   `json:"caller,omitempty"`
	Callee     string   `json:"callee"`
	Kind       string   `json:"kind"`
	Line       int      `json:"line"`
	Column     int      `json:"column"`
	Expression string   `json:"expression"`
	Evidence   []string `json:"evidence,omitempty"`
	ContentSHA string   `json:"content_sha256"`
}

type CallEdge struct {
	Caller string `json:"caller"`
	Callee string `json:"callee"`
	Line   int    `json:"line"`
}

type ParseDiagnostic struct {
	Message string `json:"message"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
}

type Result struct {
	Path        string            `json:"path"`
	Package     string            `json:"package,omitempty"`
	ContentSHA  string            `json:"content_sha256"`
	Analyzer    string            `json:"analyzer_version"`
	Imports     []string          `json:"imports,omitempty"`
	Symbols     []Symbol          `json:"symbols,omitempty"`
	Calls       []CallSite        `json:"calls,omitempty"`
	CallGraph   []CallEdge        `json:"call_graph,omitempty"`
	Diagnostics []ParseDiagnostic `json:"diagnostics,omitempty"`
}

// Analyze parses one Go source file and returns deterministic structural facts.
// A syntax error is returned as a diagnostic alongside any partial facts emitted
// by go/parser; callers should persist diagnostics instead of silently dropping it.
func Analyze(path string, src []byte) Result {
	sum := sha256.Sum256(src)
	result := Result{Path: path, ContentSHA: fmt.Sprintf("%x", sum), Analyzer: AnalyzerVersion}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.AllErrors|parser.ParseComments)
	if file == nil {
		result.Diagnostics = append(result.Diagnostics, diagnosticFromError(fset, err))
		return result
	}
	result.Package = file.Name.Name
	for _, imp := range file.Imports {
		if value, unquoteErr := strconv.Unquote(imp.Path.Value); unquoteErr == nil {
			result.Imports = append(result.Imports, value)
		}
	}
	sort.Strings(result.Imports)

	funcs := make(map[*ast.FuncDecl]string)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name, receiver := functionName(fn)
		funcs[fn] = name
		pos, end := fset.Position(fn.Pos()), fset.Position(fn.End())
		kind := "function"
		if receiver != "" {
			kind = "method"
		}
		result.Symbols = append(result.Symbols, Symbol{Name: name, Receiver: receiver, Kind: kind, Line: pos.Line, EndLine: end.Line, ContentSHA: result.ContentSHA})
	}

	// Walk each function body separately so calls inside closures are attributed
	// to a stable closure identity instead of being incorrectly assigned to the
	// enclosing function. This remains a lexical call graph, not reachability.
	var inspectBody func(ast.Node, string)
	inspectBody = func(root ast.Node, caller string) {
		ast.Inspect(root, func(child ast.Node) bool {
			if child == nil {
				return true
			}
			if literal, ok := child.(*ast.FuncLit); ok {
				line := fset.Position(literal.Pos()).Line
				inspectBody(literal.Body, caller+"$closure@"+strconv.Itoa(line))
				return false
			}
			call, ok := child.(*ast.CallExpr)
			if !ok {
				return true
			}
			pos := fset.Position(call.Pos())
			callee := renderExpr(fset, call.Fun)
			expression := renderExpr(fset, call)
			result.CallGraph = append(result.CallGraph, CallEdge{Caller: caller, Callee: callee, Line: pos.Line})
			for _, finding := range classifyCall(callee, call, fset) {
				result.Calls = append(result.Calls, CallSite{Caller: caller, Callee: callee, Kind: finding.kind, Line: pos.Line, Column: pos.Column, Expression: expression, Evidence: finding.evidence, ContentSHA: result.ContentSHA})
			}
			return true
		})
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		inspectBody(fn.Body, funcs[fn])
	}

	if err != nil {
		result.Diagnostics = append(result.Diagnostics, diagnosticFromError(fset, err))
	}
	sort.Slice(result.Symbols, func(i, j int) bool {
		if result.Symbols[i].Line != result.Symbols[j].Line {
			return result.Symbols[i].Line < result.Symbols[j].Line
		}
		return result.Symbols[i].Name < result.Symbols[j].Name
	})
	sort.Slice(result.Calls, func(i, j int) bool {
		if result.Calls[i].Line != result.Calls[j].Line {
			return result.Calls[i].Line < result.Calls[j].Line
		}
		if result.Calls[i].Kind != result.Calls[j].Kind {
			return result.Calls[i].Kind < result.Calls[j].Kind
		}
		return result.Calls[i].Expression < result.Calls[j].Expression
	})
	sort.Slice(result.CallGraph, func(i, j int) bool {
		if result.CallGraph[i].Line != result.CallGraph[j].Line {
			return result.CallGraph[i].Line < result.CallGraph[j].Line
		}
		if result.CallGraph[i].Caller != result.CallGraph[j].Caller {
			return result.CallGraph[i].Caller < result.CallGraph[j].Caller
		}
		return result.CallGraph[i].Callee < result.CallGraph[j].Callee
	})
	return result
}

func functionName(fn *ast.FuncDecl) (string, string) {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name, ""
	}
	receiver := exprTypeName(fn.Recv.List[0].Type)
	return receiver + "." + fn.Name.Name, receiver
}

func exprTypeName(expr ast.Expr) string {
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return "*" + exprTypeName(x.X)
	case *ast.IndexExpr:
		return exprTypeName(x.X)
	case *ast.IndexListExpr:
		return exprTypeName(x.X)
	case *ast.SelectorExpr:
		return exprTypeName(x.X) + "." + x.Sel.Name
	default:
		return "unknown"
	}
}

func renderExpr(fset *token.FileSet, node ast.Node) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, node); err != nil {
		return "<unprintable>"
	}
	return b.String()
}

type classification struct {
	kind     string
	evidence []string
}

func classifyCall(callee string, call *ast.CallExpr, fset *token.FileSet) []classification {
	lower := strings.ToLower(callee)
	literals := make([]string, 0, len(call.Args))
	for _, arg := range call.Args {
		if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if value, err := strconv.Unquote(lit.Value); err == nil {
				literals = append(literals, strings.ToLower(value))
			} else {
				literals = append(literals, strings.ToLower(lit.Value))
			}
		} else {
			literals = append(literals, "")
		}
	}
	var out []classification
	add := func(kind, evidence string) {
		out = append(out, classification{kind: kind, evidence: []string{evidence}})
	}

	// Recognize direct executable arguments and shell commands passed to
	// exec.Command/CommandContext. Do not use substring matching: names such as
	// "iptables-backup" or prose mentioning iptables are not executions.
	command := ""
	isExec := strings.HasSuffix(lower, "exec.command") || strings.HasSuffix(lower, "exec.commandcontext")
	commandOffset := 0
	if strings.HasSuffix(lower, "exec.commandcontext") {
		commandOffset = 1 // exec.CommandContext(ctx, name, args...)
	}
	firstExecutable := ""
	if len(literals) > commandOffset {
		firstExecutable = executableBase(literals[commandOffset])
	}
	for _, tool := range []string{"iptables", "ip6tables", "ipset", "systemctl"} {
		if firstExecutable == tool {
			command = tool
			break
		}
		if !isExec || len(literals) <= commandOffset+1 {
			continue
		}
		switch firstExecutable {
		case "sh", "bash", "dash", "zsh", "ksh":
			for index := commandOffset + 2; index < len(literals); index++ {
				if containsCommandToken(literals[index], tool) {
					command = tool
					break
				}
			}
		case "env", "sudo":
			for index := commandOffset + 1; index < len(literals); index++ {
				if executableBase(literals[index]) == tool {
					command = tool
					break
				}
			}
		}
		if command != "" {
			break
		}
	}
	if command != "" {
		add("command-execution:"+command, "call arguments identify executable token "+command)
		if destructiveCommand(command, literals) {
			add("firewall-destructive-operation", "command arguments contain an operation that removes or resets firewall state")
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

func executableBase(value string) string {
	value = strings.Trim(strings.TrimSpace(value), "\"'")
	if slash := strings.LastIndexAny(value, "/\\"); slash >= 0 {
		value = value[slash+1:]
	}
	return strings.ToLower(value)
}

func containsCommandToken(value, tool string) bool {
	for offset := 0; ; {
		index := strings.Index(value[offset:], tool)
		if index < 0 {
			return false
		}
		start := offset + index
		end := start + len(tool)
		leftOK := start == 0 || strings.ContainsRune(" \t\r\n;&|()", rune(value[start-1])) || value[start-1] == '/' || value[start-1] == '\\'
		rightOK := end == len(value) || strings.ContainsRune(" \t\r\n;&|()", rune(value[end]))
		if leftOK && rightOK {
			return true
		}
		offset = end
		if offset >= len(value) {
			return false
		}
	}
}

func destructiveCommand(tool string, literals []string) bool {
	for _, value := range literals {
		value = strings.ToLower(strings.TrimSpace(value))
		for _, token := range strings.Fields(value) {
			switch tool {
			case "iptables", "ip6tables":
				if token == "-f" || token == "--flush" || token == "-x" || token == "--delete-chain" || token == "-d" || token == "--delete" {
					return true
				}
			case "ipset":
				if token == "destroy" || token == "flush" || token == "delete" || token == "-x" || token == "-f" || token == "-d" {
					return true
				}
			}
		}
	}
	return false
}

func hasStringLiteral(call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			return true
		}
	}
	return false
}

func hasAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

func dedupeClassifications(in []classification) []classification {
	seen := make(map[string]bool)
	out := make([]classification, 0, len(in))
	for _, item := range in {
		key := item.kind + "\x00" + strings.Join(item.evidence, "\x00")
		if !seen[key] {
			seen[key] = true
			out = append(out, item)
		}
	}
	return out
}

func diagnosticFromError(fset *token.FileSet, err error) ParseDiagnostic {
	if err == nil {
		return ParseDiagnostic{Message: "parser returned no syntax tree"}
	}
	switch value := err.(type) {
	case scanner.ErrorList:
		if len(value) > 0 {
			pos := value[0].Pos
			return ParseDiagnostic{Message: value.Error(), Line: pos.Line, Column: pos.Column}
		}
	}
	return ParseDiagnostic{Message: err.Error()}
}

type Delta struct {
	Kind     string `json:"kind"`
	Identity string `json:"identity"`
	Upstream bool   `json:"upstream"`
	Fork     bool   `json:"fork"`
}

// Compare returns deterministic path-local structural differences between two
// already-analyzed snapshots. A shared identity means only that the normalized
// AST fact exists in both snapshots; it does not imply semantic equivalence.
func Compare(upstream, fork Result) []Delta {
	left := make(map[string]bool)
	right := make(map[string]bool)
	for _, symbol := range upstream.Symbols {
		left["symbol\x00"+symbol.Name] = true
	}
	for _, symbol := range fork.Symbols {
		right["symbol\x00"+symbol.Name] = true
	}
	for _, call := range upstream.Calls {
		left["call\x00"+callIdentity(call)] = true
	}
	for _, call := range fork.Calls {
		right["call\x00"+callIdentity(call)] = true
	}
	keys := make(map[string]bool, len(left)+len(right))
	for key := range left {
		keys[key] = true
	}
	for key := range right {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	out := make([]Delta, 0, len(ordered))
	for _, key := range ordered {
		kind, identity, _ := strings.Cut(key, "\x00")
		out = append(out, Delta{Kind: kind, Identity: identity, Upstream: left[key], Fork: right[key]})
	}
	return out
}

func callIdentity(call CallSite) string {
	return strings.Join([]string{call.Caller, call.Callee, call.Kind, normalizeExpression(call.Expression)}, "\x1f")
}

func normalizeExpression(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
