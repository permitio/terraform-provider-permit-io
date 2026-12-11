// Command mutationgate runs gremlins mutation testing on the Go lines a change adds
// or edits, or on the whole module, with every test run it starts bounded in time,
// memory and output, and fails when the tests detect too few of the mutants.
//
// gremlins alone cannot serve as the gate, so mutationgate wraps it:
//
//   - gremlins bounds a test run only by a timeout, the whole module's coverage run
//     times a coefficient, which leaves a mutant of any package minutes to run and
//     no bound on its memory or output. mutationgate runs every test process
//     through its own exec subcommand (go test -exec, set in GOFLAGS), which stops
//     the process when it runs longer than -cap, uses more than -memory-mib, writes
//     more than 64 MiB of output, or outlives the go command. On Linux the kernel
//     enforces the memory limit (RLIMIT_AS, as ulimit -v does); macOS does not, so
//     there exec polls the process's physical footprint every 100ms. Before
//     gremlins starts, a probe process that allocates without end must be stopped
//     by the limit, or the run does not start. GOFLAGS also sets go test -p to
//     -workers, so gremlins' coverage run, which tests every package without a
//     mutant, runs at most that many test processes at a time too. A test process
//     of that run may take half of -cap, so that a mutant of its package has room
//     before the cap counts it as killed.
//   - gremlins counts a mutant as not viable only when go test exits 2, but go test
//     exits 1 when the build fails, so a mutant that does not compile would count
//     as killed. mutationgate puts its go subcommand first on gremlins' PATH, which
//     builds a mutated package before testing it and exits 2 when it does not
//     compile. Mutants that do not compile are not counted.
//   - gremlins counts a timed-out mutant as neither killed nor lived. mutationgate
//     counts killed and timed-out mutants as detected, and fails when detected /
//     (detected + lived) is below -threshold.
//   - That efficacy leaves out mutants on lines no test covers, so untested lines
//     would not count against it. mutationgate also fails when the mutant
//     coverage, (detected + lived) / (detected + lived + not covered), is below
//     -coverage-threshold, and lists the lines no test covers.
//   - gremlins exits 0 when it finds no mutant at all, and with --diff it treats an
//     empty diff as a change to every line. mutationgate does not start gremlins
//     when no Go line changed, passes with a notice then or when the changed lines
//     hold nothing to mutate or only mutants that do not compile, and otherwise
//     fails with exit code 2 when no mutant ran.
//   - gremlins reads which lines changed from git diff, run in the module root, and
//     reads the user's git config and GIT_EXTERNAL_DIFF; an external diff tool
//     leaves it an empty diff. mutationgate runs gremlins, and its own git diff,
//     without the user's and the system's git config, such as diff.algorithm, and
//     runs gremlins with diff.context set to 0, so that each hunk gremlins reads is
//     one run of changed lines, as in the gate's own git diff -U0. It checks that
//     git diff run as gremlins runs it reports the changed lines it reads itself,
//     and fails when gremlins' changed lines differ from them.
//   - Nothing in gremlins' results shows that go test ran the tests through exec.
//     exec logs every test process it lets finish, and the gate fails the run with
//     exit code 2 when exec logged no test process of gremlins' coverage run, or
//     none with a mutant though mutants were killed or lived.
//   - gremlins does not mutate a file the go command does not build on this
//     platform, such as limit_darwin.go on Linux, and does not say so. mutationgate
//     lists those files, of the changed ones or with -all of the module's, as not
//     mutated, and does not start gremlins when they are the only changed Go files.
//   - gremlins mutates Go files under testdata, and under directories whose names
//     begin with . or _, which go test ./... leaves out, so no test covers them.
//     mutationgate leaves them out of its scope and passes gremlins
//     --exclude-files for them.
//   - gremlins reports a mutant that a //nomutant comment turns off as SKIPPED, as
//     it does one on a line that did not change. mutationgate does not accept those
//     comments: a skipped mutant on a changed line, or any skipped mutant with
//     -all, fails the run with exit code 2.
//
// The gate is written for gremlins 0.7.0, the version mutation.yml installs. Test
// runs skip the acceptance tests, which need the Permit API, with -skip
// '^TestAcc[A-Z]', which runs tests such as TestAcceptEntry..., and gremlins runs
// them with -count=1, so not from the test cache. Offline tests run Terraform, so
// set TF_ACC_TERRAFORM_PATH. mutationgate runs on Linux and macOS, in the module
// root, which must be the repository root:
//
//	go build -o mutationgate ./internal/acctest/mutationgate
//	./mutationgate -gremlins path/to/gremlins -base origin/main
//	./mutationgate -gremlins path/to/gremlins -all
//
// Locally, pass a -memory-mib below any memory watchdog on the machine, so that the
// gate's limit, not the watchdog, stops a runaway test process.
//
// The report goes to stdout and, with -summary or GITHUB_STEP_SUMMARY, to that
// file as Markdown. Under GitHub Actions the result is also an annotation.
//
// Exit codes:
//
//	0  the tests detect at least -threshold percent of the mutants that ran and
//	   cover the lines of at least -coverage-threshold percent of the mutants, no
//	   Go line changed, or only in files the go command does not build here, or
//	   the changed lines hold nothing to mutate or only mutants that do not compile
//	1  the tests detect fewer than -threshold percent of the mutants that ran, or
//	   cover the lines of fewer than -coverage-threshold percent of the mutants
//	2  the run did not complete: the command line is wrong, the memory limit is
//	   not enforced, git diff as gremlins runs it differs from the gate's, gremlins
//	   failed or wrote no results, its changed lines differ from git diff's or a
//	   //nomutant comment turned off a mutant in scope, a mutant was left unrun,
//	   exec or go could not do their part, exec saw no test process of the
//	   coverage run or with a mutant, or Go lines changed and no mutant on them ran
package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
)

const (
	exitPassed    = 0
	exitFailed    = 1
	exitDidNotRun = 2
)

const (
	commandExec     = "exec"
	commandAllocate = "allocate"
)

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdout, os.Stderr))
}

// dispatch runs the gate, or one of the subcommands the gate runs itself as: exec,
// which go test runs each test binary with, allocate, the memory limit probe, and
// go, which gremlins runs as the go command.
func dispatch(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case commandExec:
			return runExecCommand(args[1:], stderr)
		case commandAllocate:
			return runAllocate(args[1:], stdout, stderr)
		case commandGo:
			return runGoShim(args[1:], stderr)
		}
	}
	if runtime.GOOS == "windows" {
		_, _ = fmt.Fprintln(stderr,
			"mutationgate: runs on Linux and macOS only\nmutationgate: DID NOT RUN")
		return exitDidNotRun
	}
	t, err := systemTools()
	if err != nil {
		return sink{stdout: stdout, stderr: stderr}.didNotRun(err, nil)
	}
	return runGate(args, stdout, stderr, t)
}
