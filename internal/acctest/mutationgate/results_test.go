package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func m(file string, line int, status string) mutation {
	return mutation{file: file, line: line, column: 1, kind: "CONDITIONALS_BOUNDARY", status: status}
}

func TestEvaluate(t *testing.T) {
	diffScope := scope{base: "main", changed: map[string][]lineRange{"a.go": {{10, 12}}}}
	tests := []struct {
		name      string
		scope     scope
		threshold float64
		// coverage is the coverage threshold: 0 unless set.
		coverage  float64
		mutations []mutation
		events    []event
		// execEvents are the events of the test processes exec let finish: by
		// default one of the coverage run and one with a mutant.
		execEvents []event
		wantExit   int
		wantNotice string
	}{
		{
			name: "efficacy equal to the threshold passes", scope: diffScope, threshold: 75,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 10, statusKilled),
				m("a.go", 11, statusKilled), m("a.go", 12, statusLived), m("a.go", 3, statusSkipped),
				m("b.go", 1, statusSkipped)},
			wantExit: exitPassed, wantNotice: "detected 3 of the 4 mutants that ran: 75.00%",
		},
		{
			name: "efficacy below the threshold fails", scope: diffScope, threshold: 75.01,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 10, statusKilled),
				m("a.go", 11, statusKilled), m("a.go", 12, statusLived)},
			wantExit: exitFailed, wantNotice: "75.00%, threshold 75.01%",
		},
		{
			name: "timed-out mutants count as detected", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 10, statusTimedOut), m("a.go", 11, statusKilled),
				m("a.go", 12, statusNotCovered), m("a.go", 12, statusNotViable)},
			wantExit: exitPassed, wantNotice: "detected 2 of the 2 mutants that ran: 100.00%",
		},
		{
			name: "coverage equal to the coverage threshold passes", scope: diffScope,
			threshold: 90, coverage: 75,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 10, statusKilled),
				m("a.go", 11, statusKilled), m("a.go", 12, statusNotCovered)},
			wantExit: exitPassed,
			wantNotice: "detected 3 of the 3 mutants that ran: 100.00%, threshold 90%. 3 of the 4 " +
				"mutants are on lines the tests cover: 75.00%, coverage threshold 75%.",
		},
		{
			name: "coverage below the coverage threshold fails", scope: diffScope,
			threshold: 90, coverage: 75.01,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 10, statusKilled),
				m("a.go", 11, statusKilled), m("a.go", 12, statusNotCovered)},
			wantExit: exitFailed, wantNotice: "75.00%, coverage threshold 75.01%",
		},
		{
			name: "one killed mutant does not carry untested changed lines", scope: diffScope,
			threshold: 90, coverage: 70,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 11, statusNotCovered),
				m("a.go", 11, statusNotCovered), m("a.go", 12, statusNotCovered)},
			wantExit:   exitFailed,
			wantNotice: "100.00%, threshold 90%. 1 of the 4 mutants are on lines the tests cover: 25.00%",
		},
		{
			name: "lived and timed-out mutants count as covered", scope: diffScope,
			threshold: 50, coverage: 100,
			mutations:  []mutation{m("a.go", 10, statusTimedOut), m("a.go", 11, statusLived)},
			wantExit:   exitPassed,
			wantNotice: "2 of the 2 mutants are on lines the tests cover: 100.00%",
		},
		{
			name: "mutants that do not compile are not counted in the coverage", scope: diffScope,
			threshold: 90, coverage: 50.01,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 10, statusNotViable),
				m("a.go", 11, statusNotViable), m("a.go", 12, statusNotCovered)},
			wantExit: exitFailed,
			wantNotice: "1 of the 2 mutants are on lines the tests cover: 50.00%, coverage threshold " +
				"50.01%. 2 mutants that do not compile are not counted.",
		},
		{
			name: "changed lines with nothing to mutate pass", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 3, statusSkipped), m("b.go", 1, statusSkipped)},
			wantExit:  exitPassed, wantNotice: "hold nothing gremlins mutates",
		},
		{
			name: "no test covers the changed lines", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 10, statusNotCovered), m("a.go", 11, statusNotCovered),
				m("a.go", 3, statusSkipped)},
			wantExit:   exitDidNotRun,
			wantNotice: "No mutant ran: of the 2 mutants in scope, 2 are on lines no test",
		},
		{
			name: "gremlins skipped a changed line", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 11, statusSkipped)},
			wantExit:  exitDidNotRun, wantNotice: "1 mutants (listed below) were skipped in the gate's",
		},
		{
			name: "gremlins mutated an unchanged line", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 13, statusLived)},
			wantExit:  exitDidNotRun, wantNotice: "gremlins' changed lines differ from git diff's",
		},
		{
			name: "a mutant was left unrun", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 11, statusRunnable)},
			wantExit:  exitDidNotRun, wantNotice: "left 1 mutants unrun",
		},
		{
			name: "exec could not apply a limit", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 10, statusKilled)},
			events: []event{
				{kind: eventCap, binary: "a.test", detail: "ran long"},
				{kind: eventError, binary: "a.test", detail: "EPERM"},
			},
			wantExit: exitDidNotRun, wantNotice: "could not do its part: a.test: EPERM",
		},
		{
			name: "mutants that do not compile are not counted", scope: diffScope, threshold: 50,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 11, statusLived),
				m("a.go", 11, statusNotViable), m("a.go", 12, statusNotViable),
				m("a.go", 12, statusNotViable)},
			wantExit: exitPassed,
			wantNotice: "detected 1 of the 2 mutants that ran: 50.00%, threshold 50%. 2 of the 2 " +
				"mutants are on lines the tests cover: 100.00%, coverage threshold 0%. 3 mutants " +
				"that do not compile are not counted.",
		},
		{
			name:  "a weak test fails once mutants that do not compile are left out",
			scope: diffScope, threshold: 50,
			mutations: []mutation{m("a.go", 10, statusKilled), m("a.go", 11, statusLived),
				m("a.go", 12, statusLived), m("a.go", 12, statusNotViable)},
			wantExit: exitFailed, wantNotice: "detected 1 of the 3 mutants that ran: 33.33%",
		},
		{
			name: "changed lines whose mutants do not compile pass", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 10, statusNotViable), m("a.go", 11, statusNotViable),
				m("a.go", 3, statusSkipped)},
			wantExit: exitPassed, wantNotice: "None of the 2 mutants on the lines changed",
		},
		{
			name: "no mutant ran, and some are on lines no test covers", scope: diffScope,
			threshold: 90,
			mutations: []mutation{m("a.go", 10, statusNotViable), m("a.go", 11, statusNotCovered)},
			wantExit:  exitDidNotRun,
			wantNotice: "No mutant ran: of the 2 mutants in scope, 1 are on lines no test covers " +
				"and 1 do not compile",
		},
		{
			name: "whole module where no mutant compiles", scope: scope{all: true}, threshold: 50,
			mutations: []mutation{m("a.go", 1, statusNotViable)},
			wantExit:  exitDidNotRun, wantNotice: "No mutant ran",
		},
		{
			name: "stopped test processes do not fail a run", scope: diffScope, threshold: 90,
			mutations: []mutation{m("a.go", 10, statusKilled)},
			events:    []event{{kind: eventMemory, binary: "a.test", detail: "used 1700 MiB"}},
			wantExit:  exitPassed, wantNotice: "100.00%",
		},
		{
			name: "whole module", scope: scope{all: true}, threshold: 50,
			mutations: []mutation{m("a.go", 1, statusKilled), m("b.go", 2, statusLived)},
			wantExit:  exitPassed, wantNotice: "detected 1 of the 2 mutants that ran: 50.00%",
		},
		{
			name:  "whole module with a mutant a //nomutant comment turned off",
			scope: scope{all: true}, threshold: 50,
			mutations: []mutation{m("a.go", 1, statusKilled), m("b.go", 2, statusSkipped)},
			wantExit:  exitDidNotRun, wantNotice: "a //nomutant comment, which the gate does not accept",
		},
		{
			name: "exec saw no test process of the coverage run", scope: diffScope, threshold: 90,
			mutations:  []mutation{m("a.go", 10, statusKilled)},
			execEvents: []event{{eventRun, "a.test", "3s"}},
			wantExit:   exitDidNotRun,
			wantNotice: "exec logged no test process of gremlins' coverage run",
		},
		{
			name: "exec saw no test process with a mutant", scope: diffScope, threshold: 90,
			mutations:  []mutation{m("a.go", 10, statusKilled), m("a.go", 11, statusLived)},
			execEvents: []event{{eventBaseline, "a.test", "4s"}},
			wantExit:   exitDidNotRun,
			wantNotice: "gremlins killed or kept 2 mutants, but exec logged no test process with a",
		},
		{
			name: "a test process exec stopped shows a mutant ran through it", scope: diffScope,
			threshold: 90, mutations: []mutation{m("a.go", 10, statusKilled)},
			execEvents: []event{{eventBaseline, "a.test", "4s"}},
			events:     []event{{kind: eventCap, binary: "a.test", detail: "ran longer than the cap"}},
			wantExit:   exitPassed, wantNotice: "100.00%",
		},
		{
			name: "no mutant needs a test process when none was tested", scope: diffScope,
			threshold: 90, mutations: []mutation{m("a.go", 10, statusNotViable)},
			execEvents: []event{{eventBaseline, "a.test", "4s"}},
			wantExit:   exitPassed, wantNotice: "None of the 1 mutants",
		},
		{
			name: "whole module with nothing to mutate", scope: scope{all: true}, threshold: 50,
			wantExit: exitDidNotRun, wantNotice: "found nothing to mutate in the module",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			execEvents := tt.execEvents
			if execEvents == nil {
				execEvents = []event{{eventBaseline, "a.test", "4s"}, {eventRun, "a.test", "3s"}}
			}
			r := report{opts: gateOptions{threshold: tt.threshold, coverageThreshold: tt.coverage},
				scope: tt.scope, mutations: tt.mutations,
				events: append(slices.Clone(execEvents), tt.events...)}
			o := r.evaluate()
			if o.exit != tt.wantExit || !strings.Contains(o.notice, tt.wantNotice) {
				t.Errorf("got exit %d %q, want exit %d and %q", o.exit, o.notice, tt.wantExit, tt.wantNotice)
			}
		})
	}
}

// The report lists each line with a mutant no test covers once, in file and line
// order, up to maxListedLines, and counts the rest.
func TestMarkdownListsUncoveredLines(t *testing.T) {
	r := report{scope: scope{base: "main"}, mutations: []mutation{
		m("b.go", 2, statusNotCovered), m("a.go", 10, statusNotCovered), m("a.go", 9, statusKilled),
		m("a.go", 10, statusNotCovered), m("a.go", 9, statusNotCovered),
	}}
	got := r.markdown(outcome{})
	want := "#### Changed lines no test covers (3)\n\n" +
		"No test runs these lines, so their mutants count against the coverage threshold.\n\n" +
		"- `a.go:9`\n- `a.go:10`\n- `b.go:2`\n\n"
	if !strings.Contains(got, want) {
		t.Errorf("report lacks\n%s\ngot\n%s", want, got)
	}

	r = report{scope: scope{all: true}}
	for line := 1; line <= maxListedLines+2; line++ {
		r.mutations = append(r.mutations, m("c.go", line, statusNotCovered))
	}
	got = r.markdown(outcome{})
	last := fmt.Sprintf("- `c.go:%d`\n", maxListedLines)
	for _, want := range []string{
		fmt.Sprintf("#### Lines no test covers (%d)", maxListedLines+2), "- `c.go:1`\n", last,
		last + "\nAnd 2 more lines.\n\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, fmt.Sprintf("`c.go:%d`", maxListedLines+1)) {
		t.Errorf("report lists more than %d lines", maxListedLines)
	}
}

func TestReadResults(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("good.json", `{"files":[`+
		`{"file_name":"b.go","mutations":[{"type":"T","status":"LIVED","line":2,"column":1}]},`+
		`{"file_name":"a.go","mutations":[{"type":"T","status":"TIMED OUT","line":9,"column":4},`+
		`{"type":"T","status":"KILLED","line":3,"column":7}]}]}`)
	got, err := readResults(good)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, mu := range got {
		order = append(order, mu.String()+" "+mu.status)
	}
	want := "a.go:3:7 KILLED, a.go:9:4 TIMED OUT, b.go:2:1 LIVED"
	if strings.Join(order, ", ") != want {
		t.Errorf("got %s, want %s", strings.Join(order, ", "), want)
	}

	oneMutation := func(file, mutation string) string {
		return `{"files":[{` + file + `"mutations":[` + mutation + `]}]}`
	}
	bad := map[string]string{
		"missing":  filepath.Join(dir, "missing.json"),
		"not JSON": write("bad.json", `{"files":`),
		"unknown status": write("status.json",
			oneMutation(`"file_name":"a.go",`, `{"status":"DEAD","line":1}`)),
		"no line": write("line.json",
			oneMutation(`"file_name":"a.go",`, `{"status":"KILLED"}`)),
		"no file name": write("name.json",
			oneMutation("", `{"status":"KILLED","line":1}`)),
	}
	for name, p := range bad {
		if got, err := readResults(p); err == nil {
			t.Errorf("%s: got %v and no error", name, got)
		}
	}
}

func TestReadEvents(t *testing.T) {
	dir := t.TempDir()
	if events, err := readEvents(filepath.Join(dir, "none.log")); err != nil || events != nil {
		t.Errorf("no log: %v, %v", events, err)
	}
	p := filepath.Join(dir, "events.log")
	if err := os.WriteFile(p, []byte("cap\ta.test\tran long\tstill detail\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	events, err := readEvents(p)
	want := event{eventCap, "a.test", "ran long\tstill detail"}
	if err != nil || len(events) != 1 || events[0] != want {
		t.Errorf("got %v, %v", events, err)
	}
	if err := os.WriteFile(p, []byte("cap only\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if events, err := readEvents(p); err == nil {
		t.Errorf("malformed log: got %v and no error", events)
	}
}
