package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// result is what the fake govulncheck returns for one target.
type result struct {
	stdout []byte
	stderr string
	code   int
	err    error
}

// fakeScanner stands in for go tool govulncheck. It answers by the scanned target,
// the last argument, and records every command line it gets.
type fakeScanner struct {
	results map[string]result
	calls   [][]string
}

func (f *fakeScanner) scan(args []string) ([]byte, []byte, int, error) {
	f.calls = append(f.calls, args)
	r, ok := f.results[args[len(args)-1]]
	if !ok {
		return nil, []byte("no fake result for this target"), 1, nil
	}
	return r.stdout, []byte(r.stderr), r.code, r.err
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

// rewrite decodes a govulncheck JSON stream and encodes it again with each message
// passed through change, which edits the message in place or returns false to
// drop it.
func rewrite(t *testing.T, data []byte, change func(message map[string]any) bool) []byte {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	for {
		var message map[string]any
		err := decoder.Decode(&message)
		if errors.Is(err, io.EOF) {
			return out.Bytes()
		}
		if err != nil {
			t.Fatalf("decode fixture: %v", err)
		}
		if !change(message) {
			continue
		}
		if err := encoder.Encode(message); err != nil {
			t.Fatalf("encode fixture: %v", err)
		}
	}
}

// withModules returns the fixture with its module list cut to its first n modules.
func withModules(t *testing.T, name string, n int) []byte {
	t.Helper()
	return rewrite(t, fixture(t, name), func(message map[string]any) bool {
		sbom, ok := message["SBOM"].(map[string]any)
		if !ok {
			return true
		}
		modules, _ := sbom["modules"].([]any)
		if len(modules) < n {
			t.Fatalf("%s has %d modules, want at least %d", name, len(modules), n)
		}
		sbom["modules"] = modules[:n]
		return true
	})
}

// acceptFile writes an accept file with the given lines and returns its path.
func acceptFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accept.txt")
	content := "# accepted vulnerabilities\n\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write accept file: %v", err)
	}
	return path
}

// binaries creates n empty files to scan and returns their paths.
func binaries(t *testing.T, n int) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i := range n {
		path := filepath.Join(dir, "terraform-provider-permit-io_"+string(rune('a'+i)))
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatalf("write binary: %v", err)
		}
		paths = append(paths, path)
	}
	return paths
}

func runWith(t *testing.T, scanner *fakeScanner, args ...string) (int, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr, scanner.scan)
	out := stdout.String() + stderr.String()
	t.Logf("exit %d, output:\n%s", code, out)
	return code, out
}

func assertContains(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output does not contain %q", w)
		}
	}
}

func TestSourceScanWithoutFindingsPasses(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-clean.json")},
	}}
	code, out := runWith(t, scanner, "-mode", "source", "./...")
	if code != exitClean {
		t.Fatalf("exit %d, want %d", code, exitClean)
	}
	want := []string{"-mode", "source", "-format", "json", "./..."}
	if len(scanner.calls) != 1 || !slices.Equal(scanner.calls[0], want) {
		t.Errorf("govulncheck calls %q, want one call with %q", scanner.calls, want)
	}
	assertContains(t, out, "govulncheck v1.8.0", "59 modules", "PASS")
}

func TestUnacceptedUncalledVulnerabilityFails(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-uncalled.json")},
	}}
	code, out := runWith(t, scanner, "-mode", "source", "./...")
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
	assertContains(t, out, "GO-2026-5932", "not accepted", "golang.org/x/crypto v0.57.0", "FAIL")
}

func TestAcceptedVulnerabilityIsPrintedWithItsReason(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-uncalled.json")},
	}}
	accept := acceptFile(t, "GO-2026-5932 source   openpgp is not imported by any package")
	code, out := runWith(t, scanner, "-mode", "source", "-accept", accept, "./...")
	if code != exitClean {
		t.Fatalf("exit %d, want %d", code, exitClean)
	}
	assertContains(t, out, "GO-2026-5932", "accepted: openpgp is not imported by any package",
		"x/crypto/openpgp package is unmaintained", "1 accepted", "PASS")
}

func TestStaleAcceptEntryFails(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-clean.json")},
	}}
	accept := acceptFile(t, "GO-2026-5932 source openpgp is not imported by any package")
	code, out := runWith(t, scanner, "-mode", "source", "-accept", accept, "./...")
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
	assertContains(t, out, "GO-2026-5932", "stale", "FAIL")
}

func TestAcceptEntryIsNotCalledStaleWhenAScanDidNotComplete(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-clean.json"), stderr: "loading packages: boom", code: 1},
	}}
	accept := acceptFile(t, "GO-2026-5932 source openpgp is not imported by any package")
	code, out := runWith(t, scanner, "-mode", "source", "-accept", accept, "./...")
	if code != exitDidNotRun {
		t.Fatalf("exit %d, want %d", code, exitDidNotRun)
	}
	assertContains(t, out, "accept entries not checked", "0 stale accept entries", "DID NOT COMPLETE")
	if strings.Contains(out, "stale accept entry:") {
		t.Errorf("output calls an accept entry stale after a scan that did not complete")
	}
}

func TestAcceptEntryOfTheOtherModeIsNotStale(t *testing.T) {
	bins := binaries(t, 1)
	scanner := &fakeScanner{results: map[string]result{
		bins[0]: {stdout: fixture(t, "binary-clean.json")},
	}}
	accept := acceptFile(t, "GO-2026-5932 source openpgp is not imported by any package")
	code, _ := runWith(t, scanner, "-mode", "binary", "-binaries", "1", "-accept", accept, bins[0])
	if code != exitClean {
		t.Fatalf("exit %d, want %d", code, exitClean)
	}
}

func TestCalledVulnerabilitiesFailInEveryBinary(t *testing.T) {
	bins := binaries(t, 2)
	scanner := &fakeScanner{results: map[string]result{
		bins[0]: {stdout: fixture(t, "binary-clean.json")},
		bins[1]: {stdout: fixture(t, "binary-called.json")},
	}}
	args := append([]string{"-mode", "binary", "-binaries", "2"}, bins...)
	code, out := runWith(t, scanner, args...)
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
	if len(scanner.calls) != 2 {
		t.Fatalf("govulncheck ran %d times, want once per binary", len(scanner.calls))
	}
	for i, call := range scanner.calls {
		want := []string{"-mode", "binary", "-format", "json", bins[i]}
		if !slices.Equal(call, want) {
			t.Errorf("govulncheck call %q, want %q", call, want)
		}
	}
	assertContains(t, out, "GO-2025-3488", "GO-2024-2611", "called", "jws.Verify",
		"fixed in v0.27.0", filepath.Base(bins[1]), "2 to fix", "FAIL")
}

func TestCalledVulnerabilityCannotBeAccepted(t *testing.T) {
	bins := binaries(t, 1)
	scanner := &fakeScanner{results: map[string]result{
		bins[0]: {stdout: fixture(t, "binary-called.json")},
	}}
	accept := acceptFile(t,
		"GO-2025-3488 binary a reason that does not cover called code",
		"GO-2024-2611 binary a reason that does not cover called code")
	args := []string{"-mode", "binary", "-binaries", "1", "-accept", accept, bins[0]}
	code, out := runWith(t, scanner, args...)
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
	assertContains(t, out, "called code cannot be accepted", "in: all 1 binaries")
}

func TestGovulncheckExit3CountsAsFindings(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-clean.json"), code: 3},
	}}
	code, out := runWith(t, scanner, "-mode", "source", "./...")
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
	assertContains(t, out, "exit 3")
}

// The workflows run vulnscan without -min-modules, so the defaults are the module
// minimums CI enforces.
func TestDefaultModuleMinimum(t *testing.T) {
	bins := binaries(t, 1)
	tests := map[string]struct {
		mode    string
		target  string
		fixture string
		modules int
		want    int
		output  string
	}{
		"source at the minimum": {
			mode: modeSource, target: "./...", fixture: "source-clean.json",
			modules: 50, want: exitClean, output: "50 modules (at least 50 expected)",
		},
		"source below the minimum": {
			mode: modeSource, target: "./...", fixture: "source-clean.json",
			modules: 49, want: exitDidNotRun, output: "49 modules, fewer than the 50 expected",
		},
		"binary at the minimum": {
			mode: modeBinary, target: bins[0], fixture: "binary-clean.json",
			modules: 25, want: exitClean, output: "25 modules (at least 25 expected)",
		},
		"binary below the minimum": {
			mode: modeBinary, target: bins[0], fixture: "binary-clean.json",
			modules: 24, want: exitDidNotRun, output: "24 modules, fewer than the 25 expected",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			scanner := &fakeScanner{results: map[string]result{
				tt.target: {stdout: withModules(t, tt.fixture, tt.modules)},
			}}
			args := []string{"-mode", tt.mode}
			if tt.mode == modeBinary {
				args = append(args, "-binaries", "1")
			}
			code, out := runWith(t, scanner, append(args, tt.target)...)
			if code != tt.want {
				t.Fatalf("exit %d, want %d", code, tt.want)
			}
			assertContains(t, out, tt.output)
		})
	}
}

func TestScanThatDidNotCompleteExits2(t *testing.T) {
	clean := fixture(t, "source-clean.json")
	configAndSBOM := clean[:bytes.Index(clean, []byte(`"osv"`))]
	configAndSBOM = configAndSBOM[:bytes.LastIndexByte(configAndSBOM, '{')]
	withoutSBOM := rewrite(t, clean, func(message map[string]any) bool {
		_, isSBOM := message["SBOM"]
		return !isSBOM
	})
	moduleLevel := rewrite(t, clean, func(message map[string]any) bool {
		if config, ok := message["config"].(map[string]any); ok {
			config["scan_level"] = "module"
		}
		return true
	})
	findingWithout := func(field string) []byte {
		return rewrite(t, fixture(t, "source-uncalled.json"), func(message map[string]any) bool {
			if finding, ok := message["finding"].(map[string]any); ok {
				delete(finding, field)
			}
			return true
		})
	}
	tests := map[string]struct {
		result result
		args   []string
		want   string
	}{
		"govulncheck fails": {
			result: result{stdout: clean, stderr: "govulncheck: loading packages: boom", code: 1},
			want:   "loading packages: boom",
		},
		"govulncheck killed": {result: result{stdout: clean, code: -1}, want: "exit -1"},
		"govulncheck not started": {
			result: result{err: errors.New(`exec: "go": executable file not found`)},
			want:   "executable file not found",
		},
		"empty output":     {result: result{}, want: "no config"},
		"truncated output": {result: result{stdout: clean[:len(clean)/2]}, want: "unexpected EOF"},
		"output cut after the module list": {
			result: result{stdout: configAndSBOM},
			want:   "no vulnerability database entries",
		},
		"not govulncheck output": {
			result: result{stdout: []byte("No vulnerabilities found.\n")},
			want:   "invalid",
		},
		"too few modules": {
			result: result{stdout: clean},
			args:   []string{"-min-modules", "60"},
			want:   "59 modules, fewer than the 60 expected",
		},
		"no module list":     {result: result{stdout: withoutSBOM}, want: "no module list"},
		"module level scan":  {result: result{stdout: moduleLevel}, want: `scan level "module"`},
		"finding without ID": {result: result{stdout: findingWithout("osv")}, want: "without an ID"},
		"finding without a trace": {
			result: result{stdout: findingWithout("trace")},
			want:   "without an ID or a trace",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			scanner := &fakeScanner{results: map[string]result{"./...": tt.result}}
			args := append([]string{"-mode", "source"}, tt.args...)
			code, out := runWith(t, scanner, append(args, "./...")...)
			if code != exitDidNotRun {
				t.Fatalf("exit %d, want %d", code, exitDidNotRun)
			}
			assertContains(t, out, tt.want, "DID NOT COMPLETE")
		})
	}
}

func TestBinaryScanOfTheWrongModeExits2(t *testing.T) {
	bins := binaries(t, 1)
	scanner := &fakeScanner{results: map[string]result{
		bins[0]: {stdout: fixture(t, "source-clean.json")},
	}}
	code, out := runWith(t, scanner, "-mode", "binary", "-binaries", "1", bins[0])
	if code != exitDidNotRun {
		t.Fatalf("exit %d, want %d", code, exitDidNotRun)
	}
	assertContains(t, out, `scan mode "source", want "binary"`)
}

func TestIncompleteBinaryScanOutranksFindings(t *testing.T) {
	bins := binaries(t, 2)
	scanner := &fakeScanner{results: map[string]result{
		bins[0]: {stdout: fixture(t, "binary-called.json")},
		bins[1]: {code: 1, stderr: "not a Go binary"},
	}}
	args := append([]string{"-mode", "binary", "-binaries", "2"}, bins...)
	code, out := runWith(t, scanner, args...)
	if code != exitDidNotRun {
		t.Fatalf("exit %d, want %d", code, exitDidNotRun)
	}
	assertContains(t, out, "GO-2025-3488", "not a Go binary")
}

func TestBadInputExits2WithoutScanning(t *testing.T) {
	bins := binaries(t, 2)
	missing := filepath.Join(t.TempDir(), "missing")
	tests := map[string]struct {
		args []string
		want string
	}{
		"no mode":             {args: []string{"./..."}, want: "-mode"},
		"unknown mode":        {args: []string{"-mode", "module", "./..."}, want: "-mode"},
		"source without args": {args: []string{"-mode", "source"}, want: "package pattern"},
		"source with -binaries": {
			args: []string{"-mode", "source", "-binaries", "2", "./..."},
			want: "-binaries",
		},
		"binary without -binaries": {
			args: append([]string{"-mode", "binary"}, bins...),
			want: "-binaries",
		},
		"fewer binaries than expected": {
			args: append([]string{"-mode", "binary", "-binaries", "3"}, bins...),
			want: "2 binaries, want 3",
		},
		"missing binary": {
			args: []string{"-mode", "binary", "-binaries", "2", bins[0], missing},
			want: "missing",
		},
		"binary is a directory": {
			args: []string{"-mode", "binary", "-binaries", "2", bins[0], t.TempDir()},
			want: "not a regular file",
		},
		"negative module minimum": {
			args: []string{"-mode", "source", "-min-modules", "-1", "./..."},
			want: "-min-modules",
		},
		"missing accept file": {
			args: []string{"-mode", "source", "-accept", missing, "./..."},
			want: "accept file",
		},
		"accept entry without a reason": {
			args: []string{"-mode", "source", "-accept",
				acceptFile(t, "GO-2026-5932 source"), "./..."},
			want: "line 3",
		},
		"accept entry with a bad ID": {
			args: []string{"-mode", "source", "-accept",
				acceptFile(t, "CVE-2026-1 source why"), "./..."},
			want: "not a Go vulnerability ID",
		},
		"accept entry with a bad mode": {
			args: []string{"-mode", "source", "-accept",
				acceptFile(t, "GO-2026-5932 module why"), "./..."},
			want: "mode",
		},
		"duplicate accept entry": {
			args: []string{"-mode", "source", "-accept",
				acceptFile(t, "GO-2026-5932 source why", "GO-2026-5932 source why again"), "./..."},
			want: "listed twice",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			scanner := &fakeScanner{}
			code, out := runWith(t, scanner, tt.args...)
			if code != exitDidNotRun {
				t.Fatalf("exit %d, want %d", code, exitDidNotRun)
			}
			if len(scanner.calls) != 0 {
				t.Errorf("govulncheck ran %d times, want none", len(scanner.calls))
			}
			assertContains(t, out, tt.want)
		})
	}
}

// runSplit is runWith with stdout and stderr kept apart, since annotations go to
// stderr and the report to stdout.
func runSplit(t *testing.T, scanner *fakeScanner, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr, scanner.scan)
	t.Logf("exit %d, stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	return code, stdout.String(), stderr.String()
}

// annotations returns the lines of stderr that are ::error annotations.
func annotations(stderr string) []string {
	var found []string
	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.HasPrefix(line, "::error ") {
			found = append(found, line)
		}
	}
	return found
}

func TestUnacceptedVulnerabilityIsAnnotatedOnStderr(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-uncalled.json")},
	}}
	code, stdout, stderr := runSplit(t, scanner, "-mode", "source", "./...")
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
	found := annotations(stderr)
	if len(found) != 1 {
		t.Fatalf("%d annotations, want 1 for the one unaccepted vulnerability:\n%s", len(found), stderr)
	}
	assertContains(t, found[0], "GO-2026-5932", "golang.org/x/crypto v0.57.0", "no fixed version")
	if strings.Contains(stdout, "::error") {
		t.Errorf("the report on stdout holds an annotation; annotations belong on stderr")
	}
}

func TestAcceptedVulnerabilityIsNotAnnotated(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-uncalled.json")},
	}}
	accept := acceptFile(t, "GO-2026-5932 source openpgp is not imported by any package")
	code, _, stderr := runSplit(t, scanner, "-mode", "source", "-accept", accept, "./...")
	if code != exitClean {
		t.Fatalf("exit %d, want %d", code, exitClean)
	}
	if found := annotations(stderr); len(found) != 0 {
		t.Errorf("annotations %q for a passing scan, want none", found)
	}
}

// Vulnerability text comes from the vulnerability database. A line break in it must
// not start a workflow command, and a % must not change what the annotation says.
func TestAnnotationEscapesVulnerabilityText(t *testing.T) {
	hostile := rewrite(t, fixture(t, "source-uncalled.json"), func(message map[string]any) bool {
		if osv, ok := message["osv"].(map[string]any); ok {
			osv["summary"] = "first line\n::warning title=planted::injected 100%"
		}
		return true
	})
	scanner := &fakeScanner{results: map[string]result{"./...": {stdout: hostile}}}
	_, _, stderr := runSplit(t, scanner, "-mode", "source", "./...")
	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.HasPrefix(line, "::warning") {
			t.Fatalf("stderr has a line that starts a workflow command: %q", line)
		}
	}
	assertContains(t, stderr, "first line%0A::warning title=planted::injected 100%25")
}

func TestStaleAcceptEntryIsAnnotated(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stdout: fixture(t, "source-clean.json")},
	}}
	accept := acceptFile(t, "GO-2026-5932 source openpgp is not imported by any package")
	_, _, stderr := runSplit(t, scanner, "-mode", "source", "-accept", accept, "./...")
	found := annotations(stderr)
	if len(found) != 1 {
		t.Fatalf("%d annotations, want 1 for the stale entry:\n%s", len(found), stderr)
	}
	assertContains(t, found[0], "GO-2026-5932", "remove the entry")
}

func TestScanThatDidNotCompleteIsAnnotated(t *testing.T) {
	scanner := &fakeScanner{results: map[string]result{
		"./...": {stderr: "loading packages: boom", code: 1},
	}}
	code, _, stderr := runSplit(t, scanner, "-mode", "source", "./...")
	if code != exitDidNotRun {
		t.Fatalf("exit %d, want %d", code, exitDidNotRun)
	}
	found := annotations(stderr)
	if len(found) != 1 {
		t.Fatalf("%d annotations, want 1:\n%s", len(found), stderr)
	}
	assertContains(t, found[0], "scan did not complete", "loading packages: boom")
}

func TestBadInputIsAnnotated(t *testing.T) {
	_, _, stderr := runSplit(t, &fakeScanner{}, "-mode", "module", "./...")
	found := annotations(stderr)
	if len(found) != 1 {
		t.Fatalf("%d annotations, want 1:\n%s", len(found), stderr)
	}
	assertContains(t, found[0], "did not complete", "-mode")
}

// readJSONReport runs vulnscan with -json and returns its exit code and the report.
func readJSONReport(t *testing.T, scanner *fakeScanner, args ...string) (int, jsonReport) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "report.json")
	code, _, _ := runSplit(t, scanner, append([]string{"-json", path}, args...)...)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read JSON report: %v", err)
	}
	var report jsonReport
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil {
		t.Fatalf("decode JSON report: %v\n%s", err, data)
	}
	return code, report
}

func TestJSONReportForEachVerdict(t *testing.T) {
	bins := binaries(t, 1)
	tests := map[string]struct {
		args     []string
		results  map[string]result
		exit     int
		result   string
		toFix    int
		problems int
	}{
		"passed": {
			args:    []string{"-mode", "source", "./..."},
			results: map[string]result{"./...": {stdout: fixture(t, "source-clean.json")}},
			exit:    exitClean,
			result:  "pass",
		},
		"findings": {
			args:    []string{"-mode", "binary", "-binaries", "1", bins[0]},
			results: map[string]result{bins[0]: {stdout: fixture(t, "binary-called.json")}},
			exit:    exitFindings,
			result:  "fail",
			toFix:   2,
		},
		"did not complete": {
			args:     []string{"-mode", "source", "./..."},
			results:  map[string]result{"./...": {stderr: "loading packages: boom", code: 1}},
			exit:     exitDidNotRun,
			result:   "did-not-complete",
			problems: 1,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			code, report := readJSONReport(t, &fakeScanner{results: tt.results}, tt.args...)
			if code != tt.exit || report.ExitCode != tt.exit {
				t.Fatalf("exit %d, report's exit_code %d, want %d", code, report.ExitCode, tt.exit)
			}
			if report.Result != tt.result || len(report.ToFix) != tt.toFix ||
				len(report.Problems) != tt.problems {
				t.Errorf("report %+v, want result %s, %d to fix, %d problems",
					report, tt.result, tt.toFix, tt.problems)
			}
			if report.ToFix == nil || report.Accepted == nil || report.Stale == nil ||
				report.Problems == nil {
				t.Errorf("report %+v has a null list; every list is [] when empty", report)
			}
		})
	}
}

func TestJSONReportHoldsEachFindingAndTheAcceptReason(t *testing.T) {
	bins := binaries(t, 1)
	scanner := &fakeScanner{results: map[string]result{
		bins[0]: {stdout: fixture(t, "binary-called.json")},
	}}
	code, report := readJSONReport(t, scanner, "-mode", "binary", "-binaries", "1", bins[0])
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
	first := report.ToFix[0]
	if first.ID != "GO-2024-2611" || first.Level != "called" || first.Module == "" ||
		first.Version == "" || first.Summary == "" || first.Reason != "" {
		t.Errorf("first finding %+v, want GO-2024-2611, called, with its module, version "+
			"and summary, and no reason", first)
	}
	if report.Mode != modeBinary || report.ScansComplete != 1 || report.ScansTotal != 1 {
		t.Errorf("report %+v, want binary mode and 1 of 1 scans complete", report)
	}
}

func TestJSONReportListsAcceptedAndStaleEntries(t *testing.T) {
	r := &report{
		opts: options{
			mode:    modeSource,
			targets: []string{"./..."},
			accepted: map[string]acceptEntry{
				"GO-2026-0001": {id: "GO-2026-0001", mode: modeSource, reason: "not reachable"},
			},
		},
		scanned:  1,
		code:     exitFindings,
		accepted: []*vuln{{id: "GO-2026-0001", module: "m", version: "v1", level: levelImported}},
		stale:    []string{"GO-2026-0002"},
	}
	text, err := r.json()
	if err != nil {
		t.Fatal(err)
	}
	var report jsonReport
	if err := json.Unmarshal([]byte(text), &report); err != nil {
		t.Fatal(err)
	}
	want := jsonVuln{ID: "GO-2026-0001", Module: "m", Version: "v1", Level: "imported",
		Reason: "not reachable"}
	if len(report.Accepted) != 1 || report.Accepted[0] != want {
		t.Errorf("accepted %+v, want [%+v]", report.Accepted, want)
	}
	if !slices.Equal(report.Stale, []string{"GO-2026-0002"}) {
		t.Errorf("stale %v, want [GO-2026-0002]", report.Stale)
	}
}

func TestJSONReportKeepsTheDatabaseTextAsItIs(t *testing.T) {
	summary := "<!channel> a & b <https://example.invalid|pkg.go.dev>"
	r := &report{
		opts:       options{mode: modeSource, targets: []string{"./..."}},
		code:       exitFindings,
		unaccepted: []*vuln{{id: "GO-2026-0001", module: "m", version: "v1", summary: summary}},
	}
	text, err := r.json()
	if err != nil {
		t.Fatal(err)
	}
	var report jsonReport
	if err := json.Unmarshal([]byte(text), &report); err != nil {
		t.Fatal(err)
	}
	if report.ToFix[0].Summary != summary {
		t.Errorf("summary %q, want %q as it is: the reader escapes it", report.ToFix[0].Summary,
			summary)
	}
}

func TestJSONReportSaysWhenGovulncheckFoundVulnerabilitiesWithoutAList(t *testing.T) {
	r := &report{opts: options{mode: modeSource, targets: []string{"./..."}}, code: exitFindings,
		exit3: true}
	text, err := r.json()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, `"unlisted": true`) {
		t.Errorf("report does not say the findings are unlisted:\n%s", text)
	}
}

// TestMessageFileNotWritableExits2 gives -json and then -comment a file in a
// directory that does not exist, and checks that the scan exits 2 and names the
// message it could not write.
func TestMessageFileNotWritableExits2(t *testing.T) {
	messages := map[string]string{"-json": "JSON report", "-comment": "comment message"}
	for flag, message := range messages {
		t.Run(flag, func(t *testing.T) {
			scanner := &fakeScanner{results: map[string]result{
				"./...": {stdout: fixture(t, "source-clean.json")},
			}}
			file := filepath.Join(t.TempDir(), "missing-dir", "message.txt")
			code, _, stderr := runSplit(t, scanner, "-mode", "source", flag, file, "./...")
			if code != exitDidNotRun {
				t.Fatalf("exit %d, want %d", code, exitDidNotRun)
			}
			assertContains(t, stderr, message, "DID NOT COMPLETE")
		})
	}
}

func TestCommentMessageForEachVerdict(t *testing.T) {
	bins := binaries(t, 1)
	tests := map[string]struct {
		args    []string
		results map[string]result
		want    []string
		exit    int
	}{
		"passed": {
			args:    []string{"-mode", "source", "./..."},
			results: map[string]result{"./...": {stdout: fixture(t, "source-clean.json")}},
			want:    []string{"**Source vulnerability scan: passed**, 0 accepted."},
			exit:    exitClean,
		},
		"findings": {
			args:    []string{"-mode", "binary", "-binaries", "1", bins[0]},
			results: map[string]result{bins[0]: {stdout: fixture(t, "binary-called.json")}},
			want: []string{
				"**Release binaries vulnerability scan: 2 to fix**, 0 accepted, 0 stale accept entries.",
				"- [GO-2024-2611](https://pkg.go.dev/vuln/GO-2024-2611) ",
			},
			exit: exitFindings,
		},
		"did not complete": {
			args:    []string{"-mode", "source", "./..."},
			results: map[string]result{"./...": {stderr: "loading packages: boom", code: 1}},
			want: []string{
				"**Source vulnerability scan did not complete.**",
				"- ./...: govulncheck exit 1: loading packages: boom",
			},
			exit: exitDidNotRun,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			comment := filepath.Join(t.TempDir(), "comment.md")
			args := append([]string{"-comment", comment}, tt.args...)
			code, _, _ := runSplit(t, &fakeScanner{results: tt.results}, args...)
			if code != tt.exit {
				t.Fatalf("exit %d, want %d", code, tt.exit)
			}
			data, err := os.ReadFile(comment)
			if err != nil {
				t.Fatalf("read comment message: %v", err)
			}
			for _, want := range tt.want {
				assertContains(t, string(data), want)
			}
		})
	}
}

func TestCommentMessageEscapesVulnerabilityText(t *testing.T) {
	r := &report{
		opts: options{mode: modeSource, targets: []string{"./..."}},
		code: exitFindings,
		unaccepted: []*vuln{{
			id:      "GO-2026-0001",
			module:  "example.com/m",
			version: "v1.0.0",
			summary: "ping @org/team <b>x</b> [link](https://example.invalid) `code` *em* | tbl",
		}},
	}
	comment := r.comment()
	assertContains(t, comment,
		`\@org/team`, `\<b\>x\</b\>`, "\\[link\\](https://example.invalid)", "\\`code\\`",
		`\*em\*`, `\| tbl`)
	if strings.Contains(comment, "ping @org") {
		t.Errorf("the comment has an unescaped mention:\n%s", comment)
	}
}

func TestCommentMessageCapsFindings(t *testing.T) {
	r := &report{
		opts: options{mode: modeSource, targets: []string{"./..."}},
		code: exitFindings,
	}
	for i := range 16 {
		r.unaccepted = append(r.unaccepted, &vuln{
			id: "GO-2026-" + strings.Repeat("0", 3) + string(rune('A'+i)), module: "m", version: "v1",
		})
	}
	comment := r.comment()
	assertContains(t, comment, "- and 1 more; see the job summary.")
	if strings.Contains(comment, "GO-2026-000P") {
		t.Errorf("the comment lists the sixteenth finding; it lists %d at most", commentMaxFindings)
	}
}

func TestCommentMessageSaysWhenGovulncheckFoundVulnerabilitiesWithoutAList(t *testing.T) {
	r := &report{
		opts:  options{mode: modeSource, targets: []string{"./..."}},
		code:  exitFindings,
		exit3: true,
	}
	assertContains(t, r.comment(), "- govulncheck reported vulnerabilities; see the job summary.")

	r.unaccepted = []*vuln{{id: "GO-2026-0001", module: "m", version: "v1", summary: "s"}}
	if strings.Contains(r.comment(), "govulncheck reported vulnerabilities") {
		t.Errorf("the comment repeats the exit-3 line when it already lists a finding")
	}
}

func TestCommentMessageKeepsEachProblemOnOneLine(t *testing.T) {
	r := &report{
		opts:     options{mode: modeSource, targets: []string{"./..."}},
		code:     exitDidNotRun,
		problems: []string{"./...: govulncheck exit 1: loading packages:\nboom\r\nagain"},
	}
	assertContains(t, r.comment(), "- ./...: govulncheck exit 1: loading packages: boom again\n")
}

// TestJSONReportMatchesTheSecurityMessageTestData checks that vulnscan still writes the
// reports .github/scripts/security-slack.test.ts reads. UPDATE_TESTDATA=1 rewrites them.
func TestJSONReportMatchesTheSecurityMessageTestData(t *testing.T) {
	dir := filepath.Join("..", "..", "..", ".github", "scripts", "testdata", "security-slack")
	bins := binaries(t, 1)
	cases := map[string]struct {
		results map[string]result
		args    []string
	}{
		"release-to-fix.json": {
			results: map[string]result{bins[0]: {stdout: fixture(t, "binary-called.json")}},
			args:    []string{"-mode", "binary", "-binaries", "1", bins[0]},
		},
		"source-accepted.json": {
			results: map[string]result{"./...": {stdout: fixture(t, "source-uncalled.json")}},
			args: []string{"-mode", "source", "-accept",
				acceptFile(t, "GO-2026-5932 source openpgp is not imported by any package"), "./..."},
		},
		"source-clean.json": {
			results: map[string]result{"./...": {stdout: fixture(t, "source-clean.json")}},
			args:    []string{"-mode", "source", "./..."},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			args := append([]string{"-json", path}, tc.args...)
			runSplit(t, &fakeScanner{results: tc.results}, args...)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read JSON report: %v", err)
			}
			want := filepath.Join(dir, name)
			if os.Getenv("UPDATE_TESTDATA") == "1" {
				if err := os.WriteFile(want, got, 0o600); err != nil {
					t.Fatalf("update test data: %v", err)
				}
			}
			data, err := os.ReadFile(want)
			if err != nil {
				t.Fatalf("read test data: %v (UPDATE_TESTDATA=1 writes it)", err)
			}
			if !bytes.Equal(got, data) {
				t.Errorf("%s is out of date; UPDATE_TESTDATA=1 go test ./internal/acctest/vulnscan "+
					"rewrites it. vulnscan writes:\n%s", want, got)
			}
		})
	}
}
