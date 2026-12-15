package main

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// diffFixture is git diff -U0 output: an edit and an addition in a.go, a deletion,
// a test file, a deleted file, a non-Go file, a new file, and a removed line that
// reads like a file header.
const diffFixture = `diff --git a/a.go b/a.go
index 1111111..2222222 100644
--- a/a.go
+++ b/a.go
@@ -3 +3 @@ func a() {
-	x := 1
+	x := 2
@@ -10,0 +11,2 @@ func b() {
+	y := 3
+	z := 4
@@ -20,2 +21,0 @@ func c() {
--- looks like a header
-	gone
diff --git a/a_test.go b/a_test.go
--- a/a_test.go
+++ b/a_test.go
@@ -1 +1 @@
-x
+y
diff --git a/old.go b/old.go
deleted file mode 100644
--- a/old.go
+++ /dev/null
@@ -1,2 +0,0 @@
-package x
-
diff --git a/README.md b/README.md
--- a/README.md
+++ b/README.md
@@ -1 +1 @@
-a
+b
diff --git a/pkg/new.go b/pkg/new.go
new file mode 100644
--- /dev/null
+++ b/pkg/new.go
@@ -0,0 +1,3 @@
+package pkg
+
+func n() {}
\ No newline at end of file
`

func TestParseAddedLines(t *testing.T) {
	got, err := parseAddedLines([]byte(diffFixture))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]lineRange{
		"a.go":       {{3, 3}, {11, 12}},
		"pkg/new.go": {{1, 3}},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for file, ranges := range want {
		if !slices.Equal(got[file], ranges) {
			t.Errorf("%s: got %v, want %v", file, got[file], ranges)
		}
	}
}

// Go files in directories that go test ./... leaves out, testdata and names that
// begin with . or _, are out of scope: no test covers them.
func TestParseAddedLinesLeavesOutSkippedDirectories(t *testing.T) {
	var diff strings.Builder
	for _, file := range []string{"internal/a/testdata/walk/walk.go", ".claude/w/a.go",
		"internal/_old/b.go", "testdata/c.go", "internal/a/a.go", "internal/a/testdata.go"} {
		fmt.Fprintf(&diff, "--- a/%s\n+++ b/%s\n@@ -1 +1 @@\n-x\n+y\n", file, file)
	}
	got, err := parseAddedLines([]byte(diff.String()))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"internal/a/a.go", "internal/a/testdata.go"}
	if files := slices.Sorted(maps.Keys(got)); !slices.Equal(files, want) {
		t.Errorf("got %v, want %v", files, want)
	}
}

// gremlins' --exclude-files pattern must leave out the same files as the gate.
func TestExcludeSkippedDirsMatchesTheGatesScope(t *testing.T) {
	exclude := regexp.MustCompile(excludeSkippedDirs)
	for _, file := range []string{"a.go", "internal/a/a.go", "internal/a/testdata.go",
		"internal/a/my_testdata/a.go", "internal/a.b/a.go", "testdata/a.go",
		"internal/a/testdata/walk/walk.go", ".claude/worktrees/x/main.go", "_tools/a.go",
		"internal/_old/a.go", "internal/.cache/a.go"} {
		if excluded := exclude.MatchString(file); excluded == inScope(file) {
			t.Errorf("%s: gremlins excludes it: %v, the gate's scope holds it: %v", file, excluded,
				inScope(file))
		}
	}
}

func TestParseAddedLinesErrors(t *testing.T) {
	tests := map[string]string{
		"quoted file name": "--- a/x.go\n+++ \"b/sp\\tace.go\"\n",
		"bad hunk header":  "--- a/x.go\n+++ b/x.go\n@@ bad @@\n",
		"hunk cut short":   "--- a/x.go\n+++ b/x.go\n@@ -1 +1,2 @@\n-a\n+b\n",
		"hunk ends early":  "--- a/x.go\n+++ b/x.go\n@@ -1 +1,2 @@\n-a\n+b\ndiff --git a/y b/y\n",
	}
	for name, diff := range tests {
		t.Run(name, func(t *testing.T) {
			if got, err := parseAddedLines([]byte(diff)); err == nil {
				t.Fatalf("got %v and no error", got)
			}
		})
	}
}

// writeFiles writes files, paths relative to root with their contents, under root.
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNotBuiltHere(t *testing.T) {
	root := t.TempDir()
	other := "plan9"
	if runtime.GOOS == other {
		other = "windows"
	}
	writeFiles(t, root, map[string]string{
		"p/built.go":            "package p\n",
		"p/os_" + other + ".go": "package p\n",
		"p/ignored.go":          "//go:build ignore\n\npackage p\n",
		"p/unreadable.go":       "//go:build (\n\npackage p\n",
		"p/sub/tagged.go":       "//go:build e2e\n\npackage sub\n",
		"p/sub/tagged_test.go":  "//go:build e2e\n\npackage sub\n",
		"p/README.md":           "//go:build ignore\n",
		"p/testdata/ignored.go": "//go:build ignore\n\npackage p\n",
		"_tools/ignored.go":     "//go:build ignore\n\npackage p\n",
	})
	files := []string{"p/built.go", "p/ignored.go", "p/missing.go", "p/os_" + other + ".go",
		"p/unreadable.go"}
	got := notBuiltHere(root, files)
	want := []string{"p/ignored.go", "p/os_" + other + ".go"}
	if !slices.Equal(got, want) {
		t.Errorf("notBuiltHere: got %v, want %v", got, want)
	}

	got, err := moduleFilesNotBuilt(root)
	want = []string{"p/ignored.go", "p/os_" + other + ".go", "p/sub/tagged.go"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("moduleFilesNotBuilt: got %v, %v, want %v", got, err, want)
	}
	if _, err := moduleFilesNotBuilt(filepath.Join(root, "missing")); err == nil {
		t.Error("moduleFilesNotBuilt of a missing root: no error")
	}
}

func TestParseGateArgs(t *testing.T) {
	good := [][]string{
		{"-base", "origin/main"},
		{"-all", "-workers", "1", "-timeout-coefficient", "1", "-threshold", "0"},
		{"-base", "HEAD", "-timeout-coefficient", "5", "-threshold", "100", "-memory-mib", "512"},
		{"-base", "HEAD", "-workers", "4", "-cap", "30m", "-memory-mib", "8192"},
		{"-base", "HEAD", "-coverage-threshold", "0"},
		{"-base", "HEAD", "-coverage-threshold", "100"},
	}
	for _, args := range good {
		if _, err := parseGateArgs(args, &bytes.Buffer{}); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	bad := [][]string{
		{},
		{"-base", "main", "-all"},
		{"-base", "main", "extra"},
		{"-base", "main", "-workers", "0"},
		{"-base", "main", "-workers", "5"},
		{"-base", "main", "-cap", "30m1s"},
		{"-base", "main", "-memory-mib", "8193"},
		{"-base", "main", "-timeout-coefficient", "6"},
		{"-base", "main", "-timeout-coefficient", "0"},
		{"-base", "main", "-cap", "0s"},
		{"-base", "main", "-memory-mib", "0"},
		{"-base", "main", "-threshold", "100.5"},
		{"-base", "main", "-threshold", "-1"},
		{"-base", "main", "-coverage-threshold", "100.5"},
		{"-base", "main", "-coverage-threshold", "-1"},
		{"-base", "main", "-nope"},
	}
	for _, args := range bad {
		if _, err := parseGateArgs(args, &bytes.Buffer{}); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}

// A bound that is out of range names the range it must be in.
func TestParseGateArgsNamesTheRange(t *testing.T) {
	for flag, want := range map[string]string{
		"-workers=0":        "-workers 0: need 1 to 4",
		"-workers=5":        "-workers 5: need 1 to 4",
		"-cap=0s":           "-cap 0s: need more than 0s and at most 30m0s",
		"-cap=31m":          "-cap 31m0s: need more than 0s and at most 30m0s",
		"-memory-mib=0":     "-memory-mib 0: need 1 to 8192",
		"-memory-mib=16384": "-memory-mib 16384: need 1 to 8192",
	} {
		_, err := parseGateArgs([]string{"-base", "main", flag}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", flag, err, want)
		}
	}
}

func TestParseGateArgsDefaults(t *testing.T) {
	t.Setenv("GITHUB_STEP_SUMMARY", "/tmp/summary.md")
	opts, err := parseGateArgs([]string{"-base", "main"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.workers != 2 || opts.coefficient != 5 || opts.cap.Minutes() != 10 ||
		opts.memoryMiB != 4096 || opts.threshold != 90 || opts.coverageThreshold != 70 ||
		opts.summary != "/tmp/summary.md" {
		t.Errorf("defaults: %+v", opts)
	}
}

// The mutation workflow and CLAUDE.md must state the bounds and thresholds the gate
// defaults to.
func TestDefaultsMatchTheWorkflowAndCLAUDE(t *testing.T) {
	flags := fmt.Sprintf("-workers %d -timeout-coefficient %d -cap %dm -memory-mib %d",
		defaultWorkers, defaultCoefficient, int(defaultCap.Minutes()), defaultMemoryMiB)
	thresholds := fmt.Sprintf("-threshold %d -coverage-threshold %d", defaultThreshold,
		defaultCoverageThreshold)
	documented := []string{
		fmt.Sprintf("1 efficacy below -threshold %d or mutant coverage below -coverage-threshold %d",
			defaultThreshold, defaultCoverageThreshold),
		fmt.Sprintf("%d workers and go test -p %d (max %d)", defaultWorkers, defaultWorkers,
			maxWorkers),
		fmt.Sprintf("-timeout-coefficient %d (max %d)", defaultCoefficient, maxCoefficient),
		fmt.Sprintf("-cap %dm and -memory-mib %d (max %dm and %d)", int(defaultCap.Minutes()),
			defaultMemoryMiB, int(maxCap.Minutes()), maxMemoryMiB),
	}
	for file, wants := range map[string][]string{
		"../../../.github/workflows/mutation.yml": {flags, thresholds},
		"../../../CLAUDE.md":                      documented,
	} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(data), want) {
				t.Errorf("%s does not state %q", file, want)
			}
		}
	}
}

func TestGremlinsEnv(t *testing.T) {
	environ := []string{
		"HOME=/home/u", "PATH=/bin", "GOFLAGS=-mod=mod", "GREMLINS_UNLEASH_WORKERS=16",
		"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c",
		"GIT_EXTERNAL_DIFF=true", "GIT_DIFF_OPTS=-u9", "GIT_CONFIG_GLOBAL=/home/u/.gitconfig",
		"GIT_CONFIG_NOSYSTEM=0", "GIT_CONFIG_PARAMETERS='diff.noprefix'='true'",
	}
	opts := gateOptions{workers: 2, cap: defaultCap, memoryMiB: 1536}
	w := workFiles{events: "/tmp/w/events.log", bin: "/tmp/w/bin"}
	got := gremlinsEnv(environ, "/opt/mutationgate", opts, w)
	want := []string{
		"HOME=/home/u", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c",
		"PATH=/tmp/w/bin" + string(os.PathListSeparator) + "/bin",
		"GOFLAGS=-mod=mod -skip=^TestAcc[A-Z] -p=2 " +
			"'-exec=/opt/mutationgate exec -cap=10m0s -memory-mib=1536 -log=/tmp/w/events.log'",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_KEY_2=diff.context", "GIT_CONFIG_VALUE_2=0", "GIT_CONFIG_COUNT=3",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}

	got = gremlinsEnv(nil, "/opt/mutationgate", gateOptions{workers: 1, cap: time.Minute,
		memoryMiB: 64}, w)
	if !slices.Contains(got, "PATH=/tmp/w/bin") || !slices.Contains(got, "GIT_CONFIG_COUNT=1") {
		t.Errorf("empty environment: got %q", got)
	}
}

// Test processes skip the acceptance tests, which need the Permit API, and run every
// other test, vulnscan's TestAccept* ones included.
func TestGremlinsEnvSkipsOnlyTheAcceptanceTests(t *testing.T) {
	env := gremlinsEnv(nil, "/opt/mutationgate", gateOptions{workers: 1, cap: time.Minute,
		memoryMiB: 64}, workFiles{events: "/w/events.log", bin: "/w/bin"})
	var pattern string
	for _, kv := range env {
		goflags, ok := strings.CutPrefix(kv, "GOFLAGS=")
		for _, flag := range strings.Fields(goflags) {
			if value, found := strings.CutPrefix(flag, "-skip="); ok && found {
				pattern = value
			}
		}
	}
	skip, err := regexp.Compile(pattern)
	if pattern == "" || err != nil {
		t.Fatalf("GOFLAGS -skip %q: %v", pattern, err)
	}
	for _, name := range []string{"TestAccUserResource", "TestAccRoleDerivation"} {
		if !skip.MatchString(name) {
			t.Errorf("-skip %q runs the acceptance test %s", pattern, name)
		}
	}
	for _, name := range []string{"TestAcceptedVulnerabilityIsPrintedWithItsReason",
		"TestAcceptEntryOfTheOtherModeIsNotStale", "TestRunGate"} {
		if skip.MatchString(name) {
			t.Errorf("-skip %q skips %s, which is not an acceptance test", pattern, name)
		}
	}
}

func TestBuildGremlinsArgs(t *testing.T) {
	opts := gateOptions{workers: 2, coefficient: 5}
	s := scope{base: "origin/main"}
	got := strings.Join(buildGremlinsArgs(opts, s, "/w/results.json", "/w/gremlins.yaml"), " ")
	want := "unleash --config /w/gremlins.yaml --workers 2 --timeout-coefficient 5 " +
		"--output /w/results.json --exclude-files (^|/)(testdata|[._][^/]*)/ --diff origin/main"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	s.all = true
	got = strings.Join(buildGremlinsArgs(opts, s, "/r", "/c"), " ")
	want = "unleash --config /c --workers 2 --timeout-coefficient 5 --output /r " +
		"--exclude-files (^|/)(testdata|[._][^/]*)/"
	if got != want {
		t.Errorf("-all: got  %s\nwant %s", got, want)
	}
}

func TestIsolateGit(t *testing.T) {
	environ := []string{"HOME=/home/u", "GIT_EXTERNAL_DIFF=true", "GIT_CONFIG_GLOBAL=/home/u/g",
		"GIT_DIR=/r/.git"}
	got := isolateGit(environ)
	want := []string{"HOME=/home/u", "GIT_DIR=/r/.git", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCheckPlainPath(t *testing.T) {
	if err := checkPlainPath("gate", "/usr/local/bin/mutationgate"); err != nil {
		t.Error(err)
	}
	for _, p := range []string{"", "/my dir/mutationgate", "/it's/mutationgate", `C:\gate`} {
		if checkPlainPath("gate", p) == nil {
			t.Errorf("%q: no error", p)
		}
	}
}
