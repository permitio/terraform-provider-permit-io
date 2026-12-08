//go:build unix

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeRun is a gate run against fake tools: diff returns the fixture, the module
// root is root (with files written to it) unless rootErr is set, and gremlins writes
// results (when set) and events: events when set, none with noEvents, and otherwise
// a test process of the coverage run and one with a mutant. git diff as gremlins runs it
// returns gremlinsDiff when set, and the fixture otherwise, and records the module
// root it ran in.
type fakeRun struct {
	root         string
	files        map[string]string
	diff         string
	gremlinsDiff *string
	results      string
	events       string
	noEvents     bool
	gremlinsExit int
	probeErr     error
	rootErr      error
	self         string
	goPath       string
	calls        int
	env          []string
	diffRoot     string
}

func (f *fakeRun) tools() tools {
	self := f.self
	if self == "" {
		self = "/opt/mutationgate"
	}
	goPath := f.goPath
	if goPath == "" {
		goPath = "/usr/local/go/bin/go"
	}
	return tools{
		self:   self,
		goPath: goPath,
		diff:   func(string) ([]byte, error) { return []byte(f.diff), nil },
		gremlinsDiff: func(root, _ string, _ []string) ([]byte, error) {
			f.diffRoot = root
			if f.gremlinsDiff != nil {
				return []byte(*f.gremlinsDiff), nil
			}
			return []byte(f.diff), nil
		},
		moduleRoot: func() (string, error) { return f.root, f.rootErr },
		probe:      func(gateOptions) (int64, error) { return 1600, f.probeErr },
		gremlins:   f.gremlins,
	}
}

func (f *fakeRun) gremlins(_ string, args, env []string) (int, error) {
	f.calls++
	f.env = env
	if f.results != "" {
		out := args[slices.Index(args, "--output")+1]
		if err := os.WriteFile(out, []byte(f.results), 0o600); err != nil {
			return 0, err
		}
	}
	events := f.events
	if events == "" {
		events = "baseline\tpkg.test\t4s\nrun\tpkg.test\t3s\n"
	}
	if !f.noEvents {
		// The gate appends its -exec to any GOFLAGS it runs with, as when these
		// tests run under the gate itself, so its -log is the last one.
		goflags := envValue(env, "GOFLAGS")
		log := goflags[strings.LastIndex(goflags, "-log=")+len("-log="):]
		log = strings.TrimSuffix(log, "'")
		if err := os.WriteFile(log, []byte(events), 0o600); err != nil {
			return 0, err
		}
	}
	return f.gremlinsExit, nil
}

func envValue(env []string, key string) string {
	i := slices.IndexFunc(env, func(kv string) bool { return strings.HasPrefix(kv, key+"=") })
	if i < 0 {
		return ""
	}
	return strings.TrimPrefix(env[i], key+"=")
}

const newFileDiff = "--- /dev/null\n+++ b/pkg/new.go\n@@ -0,0 +1,3 @@\n" +
	"+package pkg\n+\n+func n() {}\n"

func results(mutations ...string) string {
	return `{"go_module":"m","files":[{"file_name":"pkg/new.go","mutations":[` +
		strings.Join(mutations, ",") + `]}]}`
}

func mutant(line int, status string) string {
	return fmt.Sprintf(`{"type":"CONDITIONALS_NEGATION","status":%q,"line":%d,"column":2}`,
		status, line)
}

func TestRunGate(t *testing.T) {
	base := []string{"-base", "main"}
	emptyDiff := ""
	tests := []struct {
		name        string
		args        []string
		run         fakeRun
		wantExit    int
		wantOutput  []string
		wantSummary []string
		noGremlins  bool
		noSummary   bool
	}{
		{
			name:     "no Go line changed",
			args:     base,
			run:      fakeRun{diff: "--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-a\n+b\n"},
			wantExit: exitPassed, noGremlins: true,
			wantOutput: []string{
				"No non-test Go line outside testdata, and directories whose names begin with . or _, " +
					"was added or changed since the merge base with main; nothing to mutate.",
			},
		},
		{
			name: "only a testdata fixture changed",
			args: base,
			run: fakeRun{diff: "--- a/internal/x/testdata/walk/walk.go\n" +
				"+++ b/internal/x/testdata/walk/walk.go\n@@ -1 +1 @@\n-a\n+b\n"},
			wantExit: exitPassed, noGremlins: true,
			wantOutput: []string{
				"No non-test Go line outside testdata, and directories whose names begin with . or _,",
			},
		},
		{
			name: "not run in the module root",
			args: base,
			run: fakeRun{diff: newFileDiff,
				rootErr: errors.New("run mutationgate in the module root")},
			wantExit: exitDidNotRun, noGremlins: true,
			wantOutput: []string{"run mutationgate in the module root", "DID NOT RUN"},
		},
		{
			name: "only a file the go command does not build here changed",
			args: base,
			run: fakeRun{
				files: map[string]string{"pkg/limit_windows.go": "package pkg\n"},
				diff:  "--- a/pkg/limit_windows.go\n+++ b/pkg/limit_windows.go\n@@ -1 +1 @@\n-a\n+b\n",
			},
			wantExit: exitPassed, noGremlins: true,
			wantOutput: []string{
				"but only files the go command does not build on " + runtime.GOOS,
				"#### Changed files not mutated (1)", "- `pkg/limit_windows.go`",
			},
		},
		{
			name: "a changed file the go command does not build here is listed",
			args: base,
			run: fakeRun{
				files: map[string]string{"pkg/limit_windows.go": "package pkg\n"},
				diff: newFileDiff +
					"--- a/pkg/limit_windows.go\n+++ b/pkg/limit_windows.go\n@@ -1 +1 @@\n-a\n+b\n",
				results: results(mutant(1, statusKilled)),
			},
			wantExit: exitPassed,
			wantOutput: []string{
				"changed files: 1.", "#### Changed files not mutated (1)", "- `pkg/limit_windows.go`",
			},
		},
		{
			name: "the memory limit is not enforced",
			args: base,
			run: fakeRun{
				diff: newFileDiff, probeErr: errors.New("the limit is not enforced"),
			},
			wantExit: exitDidNotRun, noGremlins: true,
			wantOutput:  []string{"memory limit check: the limit is not enforced", "DID NOT RUN"},
			wantSummary: []string{"**DID NOT RUN**: memory limit check: the limit is not enforced"},
		},
		{
			name:     "a wrong command line",
			args:     []string{"-base", "main", "-workers", "0"},
			run:      fakeRun{diff: newFileDiff},
			wantExit: exitDidNotRun, noGremlins: true, noSummary: true,
			wantOutput: []string{"-workers 0"},
		},
		{
			name:     "an executable path GOFLAGS cannot carry",
			args:     base,
			run:      fakeRun{diff: newFileDiff, self: "/my dir/mutationgate"},
			wantExit: exitDidNotRun, noGremlins: true, wantOutput: []string{"GOFLAGS and the go shim"},
		},
		{
			name:     "a go command path the go shim cannot carry",
			args:     base,
			run:      fakeRun{diff: newFileDiff, goPath: "/it's/go"},
			wantExit: exitDidNotRun, noGremlins: true, wantOutput: []string{`go command "/it's/go"`},
		},
		{
			name:     "git diff as gremlins runs it is empty",
			args:     base,
			run:      fakeRun{diff: newFileDiff, gremlinsDiff: &emptyDiff},
			wantExit: exitDidNotRun, noGremlins: true,
			wantOutput: []string{"as gremlins runs it reports changed lines in 0 Go files, " +
				"git diff -U0 --no-ext-diff in 1"},
			wantSummary: []string{
				"**DID NOT RUN**: git diff --relative --merge-base main as gremlins runs it",
			},
		},
		{
			name: "gremlins fails",
			args: base,
			run: fakeRun{diff: newFileDiff, gremlinsExit: 1,
				events: "baseline\tpkg.test\t4s\n" +
					"cap\tprovider.test\tran longer than 1m30s without a mutant\n"},
			wantExit: exitDidNotRun,
			wantOutput: []string{
				"gremlins exited 1; provider.test: ran longer than 1m30s without a mutant",
			},
			wantSummary: []string{
				"**DID NOT RUN**: gremlins exited 1",
				"- `provider.test` (cap): ran longer than 1m30s without a mutant",
			},
		},
		{
			name:     "gremlins writes no results",
			args:     base,
			run:      fakeRun{diff: newFileDiff},
			wantExit: exitDidNotRun, wantOutput: []string{"gremlins wrote no results"},
		},
		{
			name: "the tests detect enough mutants",
			args: []string{"-base", "main", "-threshold", "50"},
			run: fakeRun{diff: newFileDiff, results: results(mutant(1, statusKilled),
				mutant(2, statusLived), mutant(3, statusTimedOut), mutant(3, statusNotViable))},
			wantExit: exitPassed,
			wantOutput: []string{
				"**PASSED**", "detected 2 of the 3 mutants that ran: 66.67%, threshold 50%",
				"1 mutants that do not compile are not counted",
				"#### Surviving mutants (1)", "| `pkg/new.go:2:2` | CONDITIONALS_NEGATION | LIVED |",
				" --diff main\n", "Slowest test process without a mutant: `pkg.test`, 4s.",
				"Slowest test process with a mutant: `pkg.test`, 3s.",
			},
		},
		{
			name: "go test did not run the tests through exec",
			args: base,
			run: fakeRun{diff: newFileDiff, results: results(mutant(1, statusKilled)),
				noEvents: true},
			wantExit:   exitDidNotRun,
			wantOutput: []string{"exec logged no test process of gremlins' coverage run"},
		},
		{
			name: "a //nomutant comment turned off a mutant on a changed line",
			args: base,
			run: fakeRun{diff: newFileDiff, results: results(mutant(1, statusKilled),
				mutant(3, statusSkipped))},
			wantExit: exitDidNotRun,
			wantOutput: []string{
				"**DID NOT RUN**: 1 mutants (listed below) were skipped in the gate's scope",
				"a //nomutant comment, which the gate does not accept",
				"#### Mutants skipped in the gate's scope or run outside it (1)",
				"| `pkg/new.go:3:2` | CONDITIONALS_NEGATION | SKIPPED |",
			},
		},
		{
			name: "the tests detect too few mutants",
			args: base,
			run: fakeRun{diff: newFileDiff, results: results(mutant(1, statusKilled),
				mutant(2, statusLived), mutant(3, statusLived))},
			wantExit: exitFailed, wantOutput: []string{"**FAILED**", "33.33%, threshold 90%"},
		},
		{
			name: "the tests cover too few of the changed lines",
			args: base,
			run: fakeRun{diff: newFileDiff, results: results(mutant(1, statusKilled),
				mutant(2, statusNotCovered), mutant(3, statusNotCovered))},
			wantExit: exitFailed,
			wantOutput: []string{
				"**FAILED**", "detected 1 of the 1 mutants that ran: 100.00%, threshold 90%",
				"1 of the 3 mutants are on lines the tests cover: 33.33%, coverage threshold 70%",
				"#### Changed lines no test covers (2)", "- `pkg/new.go:2`\n- `pkg/new.go:3`\n",
			},
			wantSummary: []string{"#### Changed lines no test covers (2)"},
		},
		{
			name: "only mutants that do not compile",
			args: base,
			run: fakeRun{diff: newFileDiff, results: results(mutant(1, statusNotViable),
				mutant(3, statusNotViable))},
			wantExit: exitPassed, wantOutput: []string{"**PASSED**: None of the 2 mutants"},
		},
		{
			name: "exec could not apply a limit",
			args: base,
			run: fakeRun{diff: newFileDiff, results: results(mutant(1, statusKilled)),
				events: "error\tpkg.test\tcannot limit memory to 4096 MiB: EPERM\n"},
			wantExit:   exitDidNotRun,
			wantOutput: []string{"could not do its part: pkg.test: cannot limit memory"},
		},
		{
			name: "whole module",
			args: []string{"-all", "-threshold", "0"},
			run: fakeRun{results: results(mutant(1, statusLived)),
				files: map[string]string{"pkg/new.go": "package pkg\n",
					"cmd/limit_windows.go": "package main\n", "cmd/limit_test.go": "package main\n"},
				events: "baseline\tpkg.test\t4s\nbaseline\tprovider.test\t1m1s\n" +
					"cap\tpkg.test\tran longer than the 3m0s cap\n"},
			wantExit: exitPassed,
			wantOutput: []string{
				"Scope: every Go file in the module.",
				"Slowest test process without a mutant: `provider.test`, 1m1s.",
				"#### Test processes exec stopped, and errors (1)",
				"- `pkg.test` (cap): ran longer than the 3m0s cap",
				"#### Files not mutated (1)", "- `cmd/limit_windows.go`",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary := filepath.Join(t.TempDir(), "summary.md")
			tt.run.root = t.TempDir()
			writeFiles(t, tt.run.root, tt.run.files)
			var stdout, stderr bytes.Buffer
			args := append(slices.Clone(tt.args), "-summary", summary)
			exit := runGate(args, &stdout, &stderr, tt.run.tools())
			output := stdout.String() + stderr.String()
			if exit != tt.wantExit {
				t.Errorf("exit %d, want %d\n%s", exit, tt.wantExit, output)
			}
			for _, want := range tt.wantOutput {
				if !strings.Contains(output, want) {
					t.Errorf("output lacks %q:\n%s", want, output)
				}
			}
			if tt.noGremlins != (tt.run.calls == 0) {
				t.Errorf("gremlins ran %d times", tt.run.calls)
			}
			written, err := os.ReadFile(summary)
			if tt.noSummary {
				if !errors.Is(err, os.ErrNotExist) {
					t.Errorf("summary %q, %v", written, err)
				}
				return
			}
			if err != nil || !strings.HasPrefix(string(written), "### Mutation tests") {
				t.Errorf("summary %q, %v", written, err)
			}
			for _, want := range tt.wantSummary {
				if !strings.Contains(string(written), want) {
					t.Errorf("summary lacks %q:\n%s", want, written)
				}
			}
		})
	}
}

// gremlins must find the go shim first on its PATH, run through the go subcommand
// with the real go command, and go test must run at most -workers test processes.
func TestRunGateGivesGremlinsTheGoShim(t *testing.T) {
	run := fakeRun{root: t.TempDir(), diff: newFileDiff, results: results(mutant(1, statusKilled))}
	args := []string{"-base", "main", "-workers", "1", "-summary", ""}
	var shim []byte
	tools := run.tools()
	gremlins := tools.gremlins
	tools.gremlins = func(binary string, args, env []string) (int, error) {
		first, _, _ := strings.Cut(envValue(env, "PATH"), string(os.PathListSeparator))
		var err error
		shim, err = os.ReadFile(filepath.Join(first, "go"))
		if err != nil {
			return 0, err
		}
		return gremlins(binary, args, env)
	}
	if exit := runGate(args, &bytes.Buffer{}, &bytes.Buffer{}, tools); exit != exitPassed {
		t.Fatalf("exit %d", exit)
	}
	want := "exec '/opt/mutationgate' go -real-go='/usr/local/go/bin/go' -log='"
	if !strings.HasPrefix(string(shim), "#!/bin/sh\n"+want) {
		t.Errorf("go shim:\n%s", shim)
	}
	if goflags := envValue(run.env, "GOFLAGS"); !strings.Contains(goflags, " -p=1 ") {
		t.Errorf("GOFLAGS %q", goflags)
	}
	if run.diffRoot != run.root {
		t.Errorf("git diff as gremlins runs it ran in %q, not the module root", run.diffRoot)
	}
}

func TestRunGateAnnotatesUnderGitHubActions(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	run := fakeRun{root: t.TempDir(), diff: newFileDiff, results: results(mutant(1, statusLived))}
	var stdout bytes.Buffer
	args := []string{"-base", "main", "-summary", ""}
	exit := runGate(args, &stdout, &bytes.Buffer{}, run.tools())
	want := "::error title=Mutation tests::The tests detected 0 of the 1 mutants that ran: " +
		"0.00%25, threshold 90%25. 1 of the 1 mutants are on lines the tests cover: 100.00%25, " +
		"coverage threshold 70%25. The job summary lists the surviving mutants and the lines no " +
		"test covers.\n"
	if exit != exitFailed || !strings.HasSuffix(stdout.String(), want) {
		t.Errorf("exit %d, output:\n%s", exit, stdout.String())
	}
}

// scratchRepo makes a git repository in a new directory, commits files to it, then
// writes changed over them, and returns the directory. Git runs without the
// environment's GIT_ settings, such as the GIT_INDEX_FILE of a git hook these tests
// run under, and without the user's and the system's git config.
func scratchRepo(t *testing.T, files, changed map[string]string) string {
	t.Helper()
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	dir := t.TempDir()
	write := func(set map[string]string) {
		for name, content := range set {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(files)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "base")
	write(changed)
	return dir
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(isolateGit(os.Environ()), "GIT_AUTHOR_NAME=t",
		"GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// git diff as gremlins 0.7.0 runs it, in the module root with the environment the
// gate gives gremlins, must report the lines the gate reads from its own git diff
// -U0, also for two edits close enough to share a hunk at git's default context. It
// runs from another directory, so it must run git in the module root it is given.
// An external diff tool in the repository's git config, which applies to both, is
// caught.
func TestGremlinsGitDiffAgreesWithTheGatesOwn(t *testing.T) {
	var before strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&before, "line %d\n", i)
	}
	after := strings.NewReplacer("line 4\n", "line four\n", "line 8\n", "line eight\n").
		Replace(before.String()) + "line 13\n"
	repo := scratchRepo(t, map[string]string{"a.go": before.String(), "README.md": "a\n"},
		map[string]string{"a.go": after, "README.md": "b\n"})
	t.Chdir(repo)
	own, err := gitDiff("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	want, err := parseAddedLines(own)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != 1 || !slices.Equal(want["a.go"], []lineRange{{4, 4}, {8, 8}, {13, 13}}) {
		t.Fatalf("the gate's own git diff reads %v", want)
	}
	w := workFiles{events: filepath.Join(t.TempDir(), "events.log"), bin: t.TempDir()}
	opts := gateOptions{workers: 1, cap: time.Minute, memoryMiB: 64}
	env := gremlinsEnv(os.Environ(), "/opt/mutationgate", opts, w)
	gremlinsTools := tools{gremlinsDiff: gremlinsGitDiff}
	t.Chdir(t.TempDir())
	if err := checkGremlinsDiff(gremlinsTools, repo, "HEAD", env, want); err != nil {
		t.Fatal(err)
	}

	gitIn(t, repo, "config", "diff.external", "true")
	err = checkGremlinsDiff(gremlinsTools, repo, "HEAD", env, want)
	if err == nil || !strings.Contains(err.Error(), "in 0 Go files, git diff -U0 --no-ext-diff in 1") {
		t.Errorf("an external diff tool in .git/config: got %v", err)
	}
}
