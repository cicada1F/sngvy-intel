package trafficguardast

import (
	"testing"
)

func TestAnalyzeExtractsSymbolsEdgesAndFirewallCalls(t *testing.T) {
	source := []byte(`package firewall
import "os/exec"
type Manager struct{}
func (m *Manager) Apply() error {
    cmd := exec.Command("iptables", "-F", "INPUT")
    return cmd.Run()
}
func Download() { http.Get("https://example.invalid/list") }
`)
	got := Analyze("manager.go", source)
	if got.Package != "firewall" {
		t.Fatalf("package = %q", got.Package)
	}
	if len(got.Symbols) != 2 {
		t.Fatalf("symbols = %#v", got.Symbols)
	}
	if got.Symbols[0].Name != "*Manager.Apply" {
		t.Fatalf("method symbol = %#v", got.Symbols[0])
	}
	kinds := map[string]bool{}
	for _, call := range got.Calls {
		kinds[call.Kind] = true
	}
	for _, want := range []string{"command-execution:iptables", "firewall-destructive-operation", "network-list-download"} {
		if !kinds[want] {
			t.Errorf("missing call kind %q; got %#v", want, got.Calls)
		}
	}
	if len(got.CallGraph) == 0 {
		t.Fatal("expected call graph edges")
	}
}

func TestAnalyzeRecognizesIP6TablesAndIPSet(t *testing.T) {
	source := []byte(`package main
func Configure() {
  run("ip6tables", "-A", "INPUT")
  run("ipset", "add", "blocked", "192.0.2.1")
  systemctl.Enable("example.service")
}
`)
	got := Analyze("main.go", source)
	kinds := map[string]bool{}
	for _, call := range got.Calls {
		kinds[call.Kind] = true
	}
	for _, want := range []string{"command-execution:ip6tables", "command-execution:ipset", "systemd-persistence"} {
		if !kinds[want] {
			t.Errorf("missing %q", want)
		}
	}
}

func TestAnalyzeReportsSyntaxDiagnostics(t *testing.T) {
	got := Analyze("broken.go", []byte("package main\nfunc broken( {\n"))
	if len(got.Diagnostics) == 0 {
		t.Fatal("expected parser diagnostic")
	}
	if got.ContentSHA == "" || got.Analyzer != AnalyzerVersion {
		t.Fatal("missing immutable analysis metadata")
	}
}

func TestAnalyzeIsDeterministic(t *testing.T) {
	source := []byte("package p\nfunc B(){ z() }\nfunc A(){ y() }\n")
	first, second := Analyze("x.go", source), Analyze("x.go", source)
	if len(first.CallGraph) != len(second.CallGraph) || len(first.Symbols) != len(second.Symbols) {
		t.Fatal("different result sizes")
	}
	for i := range first.Symbols {
		if first.Symbols[i] != second.Symbols[i] {
			t.Fatal("symbol ordering is not deterministic")
		}
	}
}

func TestCompareReportsForkOnlyAndSharedFacts(t *testing.T) {
	upstream := Analyze("main.go", []byte("package p\nfunc Start(){ run(\"iptables\", \"-A\") }\n"))
	fork := Analyze("main.go", []byte("package p\nfunc Start(){ run(\"iptables\", \"-A\") }\nfunc Extra(){ run(\"ipset\", \"add\") }\n"))
	deltas := Compare(upstream, fork)
	shared, forkOnly := false, false
	for _, delta := range deltas {
		if delta.Identity == "Start" && delta.Kind == "symbol" && delta.Upstream && delta.Fork {
			shared = true
		}
		if delta.Kind == "symbol" && delta.Identity == "Extra" && !delta.Upstream && delta.Fork {
			forkOnly = true
		}
	}
	if !shared || !forkOnly {
		t.Fatalf("unexpected deltas: %#v", deltas)
	}
}

func TestAnalyzeRecognizesCommandContextAndShellWrappedFirewallCommand(t *testing.T) {
	source := []byte(`package main
import "os/exec"
func Apply() { exec.CommandContext(ctx, "bash", "-c", "iptables -F").Run() }
`)
	got := Analyze("main.go", source)
	kinds := map[string]bool{}
	for _, call := range got.Calls {
		kinds[call.Kind] = true
	}
	if !kinds["command-execution:iptables"] || !kinds["firewall-destructive-operation"] {
		t.Fatalf("expected shell-wrapped iptables evidence, got %#v", got.Calls)
	}
}

func TestAnalyzeAttributesClosureCallsToClosure(t *testing.T) {
	source := []byte("package p\nfunc Outer(){\n func(){ run(\"iptables\", \"-F\") }()\n}\n")
	got := Analyze("closure.go", source)
	found := false
	for _, call := range got.Calls {
		if call.Kind == "command-execution:iptables" && call.Caller == "Outer$closure@3" {
			found = true
		}
	}
	if !found {
		t.Fatalf("closure call was not attributed to closure: %#v", got.Calls)
	}
}

func TestAnalyzeDoesNotTreatProseOrLookalikeNamesAsCommandExecution(t *testing.T) {
	source := []byte(`package main
import "os/exec"
func Safe() {
  exec.Command("echo", "iptables is disabled")
  exec.Command("iptables-backup", "-F")
  run("documentation mentions iptables but does not execute it")
}
`)
	got := Analyze("safe.go", source)
	for _, call := range got.Calls {
		if call.Kind == "command-execution:iptables" || call.Kind == "firewall-destructive-operation" {
			t.Fatalf("false-positive command classification: %#v", call)
		}
	}
}

func TestAnalyzeRecognizesEnvWrappedExecutable(t *testing.T) {
	source := []byte(`package main
import "os/exec"
func Flush() { exec.Command("env", "iptables", "-F", "INPUT").Run() }
`)
	got := Analyze("env.go", source)
	kinds := map[string]bool{}
	for _, call := range got.Calls {
		kinds[call.Kind] = true
	}
	if !kinds["command-execution:iptables"] || !kinds["firewall-destructive-operation"] {
		t.Fatalf("expected env-wrapped destructive command, got %#v", got.Calls)
	}
}
