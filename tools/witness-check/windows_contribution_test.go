package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestWindowsWitnessFlagsHelper(t *testing.T) {
	if os.Getenv("WINDOWS_WITNESS_FLAGS_HELPER") != "1" {
		return
	}
	flag.CommandLine = flag.NewFlagSet("witness-check", flag.ContinueOnError)
	os.Args = []string{"witness-check", "-windows-contribution", "-require="}
	main()
	os.Exit(0)
}

func TestWindowsWitnessRejectsCombinedRequireFlag(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsWitnessFlagsHelper$")
	cmd.Env = append(os.Environ(), "WINDOWS_WITNESS_FLAGS_HELPER=1")
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "cannot be combined") {
		t.Fatalf("combined flags: %v, output %s", err, output)
	}
}

func TestWindowsWitnessHelper(t *testing.T) {
	if os.Getenv("WINDOWS_WITNESS_HELPER") != "1" {
		return
	}
	if _, err := fmt.Fprint(os.Stdout, os.Getenv("WINDOWS_WITNESS_STREAM")); err != nil {
		os.Exit(2)
	}
	_, _ = fmt.Fprint(os.Stderr, os.Getenv("WINDOWS_WITNESS_STDERR"))
	if os.Getenv("WINDOWS_WITNESS_FAIL") == "1" {
		os.Exit(1)
	}
	os.Exit(0)
}

func witnessCommand(streams map[string]string, fail bool) func(string) *exec.Cmd {
	return func(pkg string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsWitnessHelper$")
		cmd.Env = append(os.Environ(), "WINDOWS_WITNESS_HELPER=1", "WINDOWS_WITNESS_STREAM="+streams[pkg], "WINDOWS_WITNESS_STDERR=producer diagnostic\n")
		if fail {
			cmd.Env = append(cmd.Env, "WINDOWS_WITNESS_FAIL=1")
		}
		return cmd
	}
}

func passingEvents(pkg, test string) []event {
	return []event{
		{Action: "start", Package: pkg},
		{Action: "run", Package: pkg, Test: test},
		{Action: "pass", Package: pkg, Test: test},
		{Action: "pass", Package: pkg},
	}
}

// spec: windows-contributor-foundation/a-contributor-reproduces-the-supported-test-slice
// spec: windows-contributor-foundation/a-port-extends-rather-than-replaces-evidence
func TestWindowsWitnessPackagesAreScopedAndAdditive(t *testing.T) {
	packages := []packageWitnesses{{"one", []string{"TestOne"}}, {"two", []string{"TestTwo"}}}
	streams := map[string]string{"one": stream(t, passingEvents("one", "TestOne")...), "two": stream(t, passingEvents("two", "TestTwo")...)}
	var out strings.Builder
	if err := runWindowsPackages(packages, &out, witnessCommand(streams, false)); err != nil {
		t.Fatalf("two passing packages: %v\n%s", err, out.String())
	}
	for _, want := range []string{"package one", "package two", "required TestOne", "required TestTwo", "producer diagnostic"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q: %s", want, out.String())
		}
	}
	// A newly declared package does not replace the existing required witnesses.
	streams["one"] = stream(t, passingEvents("one", "TestRenamed")...)
	if err := runWindowsPackages(packages, &strings.Builder{}, witnessCommand(streams, false)); err == nil || !strings.Contains(err.Error(), "TestOne: never ran") {
		t.Fatalf("missing baseline witness: %v", err)
	}
}

// spec: windows-contributor-foundation/an-incomplete-run-cannot-certify-a-contribution
func TestWindowsWitnessRejectsIncompleteRuns(t *testing.T) {
	pkg := "one"
	required := []packageWitnesses{{pkg, []string{"TestRequired"}}}
	pass := passingEvents(pkg, "TestRequired")
	tests := []struct {
		name   string
		events []event
		raw    string
		fail   bool
		want   string
	}{
		{"missing", passingEvents(pkg, "TestRenamed"), "", false, "never ran"},
		{"wrong package", append(passingEvents(pkg, "TestOther"), event{Action: "pass", Package: "other", Test: "TestRequired"}), "", false, "never ran"},
		{"child skip", []event{{Action: "start", Package: pkg}, {Action: "skip", Package: pkg, Test: "TestRequired/child"}, {Action: "pass", Package: pkg, Test: "TestRequired"}, {Action: "pass", Package: pkg}}, "", false, "TestRequired/child: skip"},
		{"child fail", []event{{Action: "start", Package: pkg}, {Action: "fail", Package: pkg, Test: "TestRequired/child"}, {Action: "pass", Package: pkg, Test: "TestRequired"}, {Action: "pass", Package: pkg}}, "", false, "TestRequired/child: fail"},
		{"top skip", []event{{Action: "start", Package: pkg}, {Action: "skip", Package: pkg, Test: "TestRequired"}, {Action: "pass", Package: pkg}}, "", false, "TestRequired: skip"},
		{"package fail", []event{{Action: "start", Package: pkg}, {Action: "output", Package: pkg, Output: "build error\n"}, {Action: "fail", Package: pkg}}, "", false, "test packages failed"},
		{"no start", pass[1:], "", false, "did not start and pass"},
		{"no finish", pass[:3], "", false, "never reported a result"},
		{"truncated event", pass, `{"Action":`, false, "malformed"},
		{"empty stream", nil, "", false, "no go test"},
		{"nonzero after pass", pass, "", true, "exit status"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			err := runWindowsPackages(required, &out, witnessCommand(map[string]string{pkg: stream(t, tc.events...) + tc.raw}, tc.fail))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q; output: %s", err, tc.want, out.String())
			}
			if !strings.Contains(out.String(), "producer diagnostic") {
				t.Fatalf("lost producer stderr: %s", out.String())
			}
			if tc.name == "package fail" && !strings.Contains(out.String(), "build error") {
				t.Fatalf("lost build diagnostic: %s", out.String())
			}
		})
	}
	for _, packages := range [][]packageWitnesses{nil, {{"one", nil}}, {{"", []string{"TestOne"}}}, {{"one", []string{""}}}} {
		if err := runWindowsPackages(packages, &strings.Builder{}, witnessCommand(nil, false)); err == nil {
			t.Fatalf("accepted invalid declarations: %v", packages)
		}
	}
}

func TestWindowsBaselineDeclaration(t *testing.T) {
	for _, p := range windowsPackages {
		if p.pkg == "github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc" &&
			slices.Contains(p.tests, "TestJSONReadersRetainAcceptedDepthAndNativeBytes") &&
			slices.Contains(p.tests, "TestJSONReadersRetainNestedDiagnosticPaths") {
			return
		}
	}
	t.Fatal("Windows baseline package and both required tests must remain declared")
}
