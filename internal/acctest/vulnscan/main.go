// Command vulnscan runs govulncheck on the provider's source or on built provider
// binaries, prints a report, and fails on every vulnerability govulncheck reports
// unless an accept file lists it with a reason.
//
// govulncheck itself fails only on vulnerable code that is called. vulnscan also
// fails on a vulnerable module that is required or imported but not called, so
// each one is either fixed or accepted on the record. Called code cannot be
// accepted. An accepted vulnerability is still printed, with its reason, and an
// accept entry whose vulnerability a complete scan no longer reports fails, so
// the accept file cannot go stale.
//
// The accept file has one vulnerability per line: its ID, the scan mode that
// reports it (source or binary), and the reason, separated by spaces. Blank lines
// and lines starting with # are ignored.
//
// Exit codes:
//
//	0  every vulnerability reported is accepted
//	1  a vulnerability is not accepted, called code is vulnerable, an accept entry
//	   is stale, or govulncheck exited 3 (vulnerabilities found)
//	2  the scan did not complete: govulncheck failed, its output was empty,
//	   truncated or of another scan mode, it found fewer modules than
//	   -min-modules, a binary is missing or their number is not -binaries, or the
//	   command line or accept file is wrong
//
// Each vulnerability that fails the scan, each stale accept entry and each reason a
// scan did not complete is also written to stderr as a GitHub Actions ::error
// annotation, with the data escaped so no text from the vulnerability database can
// end the command. The report goes to stdout and may hold that text unescaped, so a
// workflow that prints it should wrap it in stop-commands. -json FILE writes every
// finding, accepted or not, and why a scan did not complete, for the security scan's
// Slack message: a report in the findings format of permitio/actions/slack-notify, which
// escapes the text from the vulnerability database itself. -comment FILE writes the
// verdict as Markdown, for a pull request comment, with that text escaped and at most 15
// findings.
//
// govulncheck is the version in go.mod's tool directive (go tool govulncheck), so
// run vulnscan in the module. Build it before use; go run reports every non-zero
// exit as 1:
//
//	go build -o vulnscan ./internal/acctest/vulnscan
//	./vulnscan -mode source -accept .github/vulnscan-accept.txt ./...
//	./vulnscan -mode binary -binaries 13 -accept .github/vulnscan-accept.txt bin/*
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	exitClean     = 0
	exitFindings  = 1
	exitDidNotRun = 2
)

// govulncheckFound is govulncheck's exit code when it finds vulnerabilities in its
// text output. With -format json it exits 0 and the findings are in the output.
const govulncheckFound = 3

const (
	modeSource = "source"
	modeBinary = "binary"
)

// defaultMinModules is the fewest modules a scan must find, by mode: fewer means it
// did not load what it was meant to scan. The provider's source has 59 modules and
// its binaries 32.
var defaultMinModules = map[string]int{modeSource: 50, modeBinary: 25}

// commentMaxFindings is the most findings the pull request comment lists; the rest are
// counted.
const commentMaxFindings = 15

var vulnIDPattern = regexp.MustCompile(`^GO-[0-9]{4}-[0-9]{4,}$`)

// scanFunc runs govulncheck with args and returns its stdout, its stderr and its
// exit code, or an error when it could not be started.
type scanFunc func(args []string) (stdout, stderr []byte, exitCode int, err error)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, goVulncheck))
}

func goVulncheck(args []string) ([]byte, []byte, int, error) {
	cmd := exec.Command("go", append([]string{"tool", "govulncheck"}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.Bytes(), stderr.Bytes(), exitErr.ExitCode(), nil
	}
	return stdout.Bytes(), stderr.Bytes(), 0, err
}

// options is the parsed command line.
type options struct {
	mode        string
	minModules  int
	binaries    int
	acceptPath  string
	jsonPath    string
	commentPath string
	accepted    map[string]acceptEntry
	targets     []string
}

// run parses the command line, scans every target and prints the report. A command
// line or accept file it cannot use counts as not having run, so a mistyped CI step
// cannot pass.
func run(args []string, stdout, stderr io.Writer, scan scanFunc) int {
	opts, err := parseArgs(args, stderr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "vulnscan: %v\nvulnscan: DID NOT COMPLETE\n", err)
		writeAnnotation(stderr, "vulnscan: did not complete: "+err.Error())
		return exitDidNotRun
	}
	r := &report{opts: opts, vulns: map[string]*vuln{}}
	for _, target := range opts.targets {
		r.scan(target, scan)
	}
	r.print(stdout)
	r.annotate(stderr)
	messages := []struct {
		path, name string
		text       func() (string, error)
	}{
		{opts.jsonPath, "JSON report", r.json},
		{opts.commentPath, "comment message", func() (string, error) { return r.comment(), nil }},
	}
	for _, message := range messages {
		if message.path == "" {
			continue
		}
		text, err := message.text()
		if err == nil {
			err = os.WriteFile(message.path, []byte(text), 0o600)
		}
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "vulnscan: %s: %v\nvulnscan: DID NOT COMPLETE\n",
				message.name, err)
			writeAnnotation(stderr, "vulnscan: did not complete: "+message.name+": "+err.Error())
			return exitDidNotRun
		}
	}
	return r.code
}

// writeAnnotation writes one ::error annotation. The message is escaped so that a
// line break or % in it cannot end the command or start another one.
func writeAnnotation(w io.Writer, message string) {
	escaped := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(message)
	_, _ = fmt.Fprintf(w, "::error title=vulnscan::%s\n", escaped)
}

func parseArgs(args []string, stderr io.Writer) (options, error) {
	flags := flag.NewFlagSet("vulnscan", flag.ContinueOnError)
	flags.SetOutput(stderr)
	mode := flags.String("mode", "", "source (scan package patterns) or binary (scan binaries)")
	acceptPath := flags.String("accept", "", "the accept file")
	minModules := flags.Int("min-modules", 0, fmt.Sprintf(
		"the fewest modules each scan must find (default %d for source, %d for binary)",
		defaultMinModules[modeSource], defaultMinModules[modeBinary]))
	binaries := flags.Int("binaries", 0, "the number of binaries given, in binary mode")
	jsonPath := flags.String("json", "", "write this scan's findings report for Slack to FILE")
	commentPath := flags.String("comment", "", "write this scan's pull request comment to FILE")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	opts := options{
		mode:        *mode,
		minModules:  *minModules,
		binaries:    *binaries,
		acceptPath:  *acceptPath,
		jsonPath:    *jsonPath,
		commentPath: *commentPath,
		accepted:    map[string]acceptEntry{},
		targets:     flags.Args(),
	}

	switch opts.mode {
	case modeSource:
		if len(opts.targets) == 0 {
			return options{}, errors.New("source mode needs a package pattern (./... for every package)")
		}
		if opts.binaries != 0 {
			return options{}, errors.New("-binaries is for binary mode only")
		}
	case modeBinary:
		if err := checkBinaries(opts.targets, opts.binaries); err != nil {
			return options{}, err
		}
	default:
		err := fmt.Errorf("-mode is %q, want %s or %s", opts.mode, modeSource, modeBinary)
		return options{}, err
	}

	if opts.minModules < 0 {
		return options{}, fmt.Errorf("-min-modules is %d, want 0 or more", opts.minModules)
	}
	if opts.minModules == 0 {
		opts.minModules = defaultMinModules[opts.mode]
	}

	if *acceptPath != "" {
		entries, err := readAcceptFile(*acceptPath)
		if err != nil {
			return options{}, err
		}
		for _, entry := range entries {
			if entry.mode == opts.mode {
				opts.accepted[entry.id] = entry
			}
		}
	}
	return opts, nil
}

// checkBinaries checks that there are as many binaries as expected and that each
// one is a file, so a build that lost a platform cannot pass.
func checkBinaries(paths []string, want int) error {
	if want <= 0 {
		return errors.New("binary mode needs -binaries, the number of binaries expected")
	}
	if len(paths) != want {
		return fmt.Errorf("%d binaries, want %d", len(paths), want)
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("binary: %w", err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("binary %s is not a regular file", path)
		}
	}
	return nil
}

// acceptEntry is one line of the accept file.
type acceptEntry struct {
	id     string
	mode   string
	reason string
}

func readAcceptFile(path string) ([]acceptEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("accept file: %w", err)
	}
	defer func() { _ = file.Close() }()

	var entries []acceptEntry
	seen := map[string]bool{}
	lines := bufio.NewScanner(file)
	for number := 1; lines.Scan(); number++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		where := fmt.Sprintf("accept file %s line %d", path, number)
		fields := strings.Fields(line)
		if len(fields) < 3 {
			return nil, fmt.Errorf("%s: want an ID, a mode and a reason", where)
		}
		entry := acceptEntry{id: fields[0], mode: fields[1], reason: strings.Join(fields[2:], " ")}
		if !vulnIDPattern.MatchString(entry.id) {
			return nil, fmt.Errorf("%s: %q is not a Go vulnerability ID", where, entry.id)
		}
		if entry.mode != modeSource && entry.mode != modeBinary {
			return nil, fmt.Errorf("%s: mode %q, want %s or %s",
				where, entry.mode, modeSource, modeBinary)
		}
		key := entry.id + " " + entry.mode
		if seen[key] {
			return nil, fmt.Errorf("%s: %s is listed twice for %s mode",
				where, entry.id, entry.mode)
		}
		seen[key] = true
		entries = append(entries, entry)
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("accept file %s: %w", path, err)
	}
	return entries, nil
}

// level is how far govulncheck traced a vulnerability into the scanned code.
type level int

const (
	levelRequired level = iota // the module is in the build; no vulnerable package is imported
	levelImported              // a vulnerable package is imported; no vulnerable symbol is called
	levelCalled                // a vulnerable symbol is called, or linked into the binary
)

func (l level) String() string {
	switch l {
	case levelRequired:
		return "required, not imported"
	case levelImported:
		return "imported, not called"
	case levelCalled:
		return "called"
	}
	return fmt.Sprintf("level %d", int(l))
}

// vuln is one vulnerability across every scanned target.
type vuln struct {
	id      string
	summary string
	level   level
	module  string
	version string
	fixed   string
	symbols []string
	targets []string
}

// message is one object of govulncheck's -format json output, a stream of objects
// that each have one field.
type message struct {
	Config  *scanConfig `json:"config"`
	SBOM    *sbom       `json:"SBOM"`
	OSV     *osvEntry   `json:"osv"`
	Finding *finding    `json:"finding"`
}

type scanConfig struct {
	ScannerVersion string `json:"scanner_version"`
	DBLastModified string `json:"db_last_modified"`
	ScanLevel      string `json:"scan_level"`
	ScanMode       string `json:"scan_mode"`
}

type sbom struct {
	GoVersion string `json:"go_version"`
	Modules   []struct {
		Path string `json:"path"`
	} `json:"modules"`
}

type osvEntry struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
}

type finding struct {
	OSV          string  `json:"osv"`
	FixedVersion string  `json:"fixed_version"`
	Trace        []frame `json:"trace"`
}

type frame struct {
	Module   string `json:"module"`
	Version  string `json:"version"`
	Package  string `json:"package"`
	Function string `json:"function"`
	Receiver string `json:"receiver"`
}

// report collects the scans of every target and decides the exit code.
type report struct {
	opts       options
	lines      []string
	vulns      map[string]*vuln
	scanned    int
	incomplete bool
	exit3      bool

	// problems are the reasons a scan did not complete, one each.
	problems []string
	// unaccepted are the vulnerabilities that fail the scan, in ID order.
	unaccepted []*vuln
	// accepted are the vulnerabilities the accept file accepts, in ID order.
	accepted []*vuln
	// stale are the accept entries whose vulnerability the scan no longer reports.
	stale []string
	code  int
}

func (r *report) logf(format string, args ...any) {
	r.lines = append(r.lines, fmt.Sprintf(format, args...))
}

// fail records a reason the scan did not complete.
func (r *report) fail(reason string) {
	r.incomplete = true
	r.problems = append(r.problems, reason)
}

// scan runs govulncheck on one target and adds its findings to the report.
func (r *report) scan(target string, scan scanFunc) {
	args := []string{"-mode", r.opts.mode, "-format", "json", target}
	stdout, stderr, code, err := scan(args)
	switch {
	case err != nil:
		reason := fmt.Sprintf("%s: could not run govulncheck: %v", target, err)
		r.logf("%s", reason)
		r.fail(reason)
		return
	case code == govulncheckFound:
		r.exit3 = true
		r.logf("%s: govulncheck exit 3: vulnerabilities found", target)
	case code != 0:
		reason := fmt.Sprintf("%s: govulncheck exit %d: %s",
			target, code, strings.TrimSpace(string(stderr)))
		r.logf("%s", reason)
		r.fail(reason)
		return
	}

	config, goVersion, modules, err := r.parse(target, stdout)
	if err != nil {
		// Output that cannot be read after exit 3 still reports vulnerabilities.
		r.logf("%s: %v", target, err)
		if code != govulncheckFound {
			r.fail(fmt.Sprintf("%s: %v", target, err))
		}
		return
	}
	r.scanned++
	r.logf("%s scan of %s: %d modules (at least %d expected); govulncheck %s, %s, database of %s",
		r.opts.mode, target, modules, r.opts.minModules,
		config.ScannerVersion, goVersion, config.DBLastModified)
}

// parse reads one govulncheck -format json output and returns its config, Go
// version and module count. It adds the findings to the report only when the
// output is complete: govulncheck writes its config, then the modules it found,
// then the vulnerability database entries for them, and the standard library
// always has some.
func (r *report) parse(target string, output []byte) (scanConfig, string, int, error) {
	var config *scanConfig
	var modules *sbom
	summaries := map[string]string{}
	var findings []finding
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var m message
		err := decoder.Decode(&m)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			err = fmt.Errorf("govulncheck output is not complete JSON: %w", err)
			return scanConfig{}, "", 0, err
		}
		switch {
		case m.Config != nil:
			config = m.Config
		case m.SBOM != nil:
			modules = m.SBOM
		case m.OSV != nil:
			summaries[m.OSV.ID] = m.OSV.Summary
		case m.Finding != nil:
			if m.Finding.OSV == "" || len(m.Finding.Trace) == 0 {
				err := errors.New("govulncheck output has a finding without an ID or a trace")
				return scanConfig{}, "", 0, err
			}
			findings = append(findings, *m.Finding)
		}
	}

	var err error
	switch {
	case config == nil:
		err = errors.New("govulncheck output has no config: it is empty or not -format json")
	case config.ScanMode != r.opts.mode:
		err = fmt.Errorf("govulncheck output is of scan mode %q, want %q",
			config.ScanMode, r.opts.mode)
	case config.ScanLevel != "symbol":
		err = fmt.Errorf("govulncheck output is of scan level %q, want symbol", config.ScanLevel)
	case modules == nil:
		err = errors.New("govulncheck output has no module list: it was cut short")
	case len(summaries) == 0:
		err = errors.New("govulncheck output has no vulnerability database entries: " +
			"it was cut short")
	case len(modules.Modules) < r.opts.minModules:
		err = fmt.Errorf("govulncheck found %d modules, fewer than the %d expected; lower "+
			"-min-modules only if the build lost modules on purpose",
			len(modules.Modules), r.opts.minModules)
	}
	if err != nil {
		return scanConfig{}, "", 0, err
	}

	for _, f := range findings {
		r.add(target, f, summaries[f.OSV])
	}
	return *config, modules.GoVersion, len(modules.Modules), nil
}

// add merges one finding into the report. govulncheck reports a vulnerability at
// the module level first, then again for each package and symbol it traces it to.
func (r *report) add(target string, f finding, summary string) {
	v, ok := r.vulns[f.OSV]
	if !ok {
		v = &vuln{id: f.OSV, summary: summary}
		r.vulns[f.OSV] = v
	}
	top := f.Trace[0]
	found := levelRequired
	switch {
	case top.Function != "":
		found = levelCalled
		symbol := filepath.Base(top.Package) + "."
		if top.Receiver != "" {
			symbol += strings.TrimPrefix(top.Receiver, "*") + "."
		}
		symbol += top.Function
		if !slices.Contains(v.symbols, symbol) {
			v.symbols = append(v.symbols, symbol)
		}
	case top.Package != "":
		found = levelImported
	}
	v.level = max(v.level, found)
	if top.Module != "" {
		v.module, v.version = top.Module, top.Version
	}
	if f.FixedVersion != "" {
		v.fixed = f.FixedVersion
	}
	if !slices.Contains(v.targets, target) {
		v.targets = append(v.targets, target)
	}
}

// print writes the report to w and sets the verdict: the exit code, the
// vulnerabilities that fail the scan, and the stale accept entries.
func (r *report) print(w io.Writer) {
	var out strings.Builder
	for _, line := range r.lines {
		out.WriteString(line + "\n")
	}

	for _, id := range slices.Sorted(maps.Keys(r.vulns)) {
		v := r.vulns[id]
		if r.printVuln(&out, v) {
			r.accepted = append(r.accepted, v)
		} else {
			r.unaccepted = append(r.unaccepted, v)
		}
	}

	// An entry is stale only when every scan completed: a scan that did not may have
	// missed the vulnerability it accepts.
	allScanned := r.scanned == len(r.opts.targets)
	for id := range r.opts.accepted {
		if _, reported := r.vulns[id]; allScanned && !reported {
			r.stale = append(r.stale, id)
		}
	}
	slices.Sort(r.stale)
	for _, id := range r.stale {
		_, _ = fmt.Fprintf(&out, "\n%s  FAIL, stale accept entry: %s mode no longer reports it; "+
			"remove it from the accept file\n", id, r.opts.mode)
	}
	if !allScanned && len(r.opts.accepted) > 0 {
		_, _ = fmt.Fprintf(&out, "\naccept entries not checked for staleness: "+
			"not every scan completed\n")
	}

	r.code = exitClean
	switch {
	case r.incomplete:
		r.code = exitDidNotRun
	case len(r.unaccepted) > 0 || len(r.stale) > 0 || r.exit3:
		r.code = exitFindings
	}
	verdict := map[int]string{
		exitClean:     "PASS",
		exitFindings:  "FAIL",
		exitDidNotRun: "DID NOT COMPLETE",
	}
	_, _ = fmt.Fprintf(&out, "\nvulnscan: %s: %d to fix, %d accepted, %d stale accept entries, "+
		"%d of %d scans complete\n",
		verdict[r.code], len(r.unaccepted), len(r.accepted), len(r.stale), r.scanned,
		len(r.opts.targets))
	_, _ = io.WriteString(w, out.String())
}

// annotate writes one ::error annotation for each vulnerability that fails the
// scan, each stale accept entry, each reason a scan did not complete, and a finding
// govulncheck reported without a vulnerability list.
func (r *report) annotate(w io.Writer) {
	for _, v := range r.unaccepted {
		writeAnnotation(w, fmt.Sprintf("%s %s %s, %s: %s. %s",
			v.id, v.module, v.version, v.level, fixedText(v), v.summary))
	}
	for _, id := range r.stale {
		writeAnnotation(w, fmt.Sprintf("%s: the accept file lists it, but %s mode no longer "+
			"reports it; remove the entry", id, r.opts.mode))
	}
	for _, problem := range r.problems {
		writeAnnotation(w, "scan did not complete: "+problem)
	}
	if r.onlyExit3() {
		writeAnnotation(w, "govulncheck reported vulnerabilities; see the report")
	}
}

// onlyExit3 reports whether govulncheck exited 3 and no other finding explains the
// failed scan, so the report has nothing to list.
func (r *report) onlyExit3() bool {
	return r.exit3 && len(r.unaccepted) == 0 && len(r.stale) == 0 && len(r.problems) == 0
}

// fixedText says which version fixes a vulnerability, if any is known.
func fixedText(v *vuln) string {
	if v.fixed == "" {
		return "no fixed version"
	}
	return "fixed in " + v.fixed
}

// jsonReport is what -json writes. Its format is slack-notify's: an unknown key makes the
// report unreadable there.
type jsonReport struct {
	Scanned string `json:"scanned"`
	// Incomplete is why the scan has no full result, which the message alerts on.
	Incomplete []string      `json:"incomplete"`
	Findings   []jsonFinding `json:"findings"`
}

// jsonFinding is one entry of the JSON report: a vulnerability, or a stale accept entry.
type jsonFinding struct {
	// Severity is always UNKNOWN: the Go vulnerability database has none.
	Severity string `json:"severity"`
	// Level is alert for what fails the scan and notice for what is accepted.
	Level     string   `json:"level"`
	IDs       []string `json:"ids"`
	URL       string   `json:"url,omitempty"`
	Title     string   `json:"title"`
	Package   string   `json:"package,omitempty"`
	Installed []string `json:"installed,omitempty"`
	// Fix is nil where a fix does not apply.
	Fix    *fixVersion `json:"fix,omitempty"`
	Advice string      `json:"advice,omitempty"`
}

// fixVersion is the version that fixes a vulnerability. "" is null in JSON: none is known.
type fixVersion string

func (f fixVersion) MarshalJSON() ([]byte, error) {
	if f == "" {
		return []byte("null"), nil
	}
	return json.Marshal(string(f))
}

func newJSONFinding(v *vuln, level, advice string) jsonFinding {
	fix := fixVersion(v.fixed)
	found := jsonFinding{
		Severity: "UNKNOWN", Level: level, IDs: []string{v.id},
		URL: "https://pkg.go.dev/vuln/" + v.id, Title: v.summary, Package: v.module,
		Fix: &fix, Advice: advice,
	}
	if v.version != "" {
		found.Installed = []string{v.version}
	}
	return found
}

// json returns the JSON report. Text from the vulnerability database is written as it is;
// whoever shows it escapes it.
func (r *report) json() (string, error) {
	out := jsonReport{
		Scanned:    fmt.Sprintf("%d of %d %s scans", r.scanned, len(r.opts.targets), r.opts.mode),
		Incomplete: append([]string{}, r.problems...),
		Findings:   []jsonFinding{},
	}
	if r.onlyExit3() {
		out.Incomplete = append(out.Incomplete,
			"govulncheck reported vulnerabilities that it did not list")
	}
	for _, v := range r.unaccepted {
		out.Findings = append(out.Findings, newJSONFinding(v, "alert", v.level.String()))
	}
	for _, id := range r.stale {
		out.Findings = append(out.Findings, jsonFinding{
			Severity: "UNKNOWN", Level: "alert", IDs: []string{id},
			Title: fmt.Sprintf("Stale accept entry: %s mode no longer reports it. Remove it from %s",
				r.opts.mode, r.opts.acceptPath),
		})
	}
	for _, v := range r.accepted {
		advice := fmt.Sprintf("%s; accepted: %s (%s)",
			v.level, r.opts.accepted[v.id].reason, r.opts.acceptPath)
		out.Findings = append(out.Findings, newJSONFinding(v, "notice", advice))
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode: %w", err)
	}
	return string(data) + "\n", nil
}

// markdownEscaper backslash-escapes the characters that GitHub Markdown reads as markup,
// so text from the vulnerability database prints as written and mentions nobody.
var markdownEscaper = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`,
	">", `\>`, "@", `\@`, "|", `\|`, "~", `\~`, "&", `\&`, "#", `\#`,
)

// comment returns the pull request comment for this scan: its verdict as Markdown, with up
// to commentMaxFindings findings.
func (r *report) comment() string {
	label := "Source"
	if r.opts.mode == modeBinary {
		label = "Release binaries"
	}
	var b strings.Builder
	switch r.code {
	case exitClean:
		_, _ = fmt.Fprintf(&b, "**%s vulnerability scan: passed**, %d accepted.",
			label, len(r.accepted))
	case exitFindings:
		_, _ = fmt.Fprintf(&b, "**%s vulnerability scan: %d to fix**, %d accepted, "+
			"%d stale accept entries.", label, len(r.unaccepted), len(r.accepted), len(r.stale))
	case exitDidNotRun:
		_, _ = fmt.Fprintf(&b, "**%s vulnerability scan did not complete.**", label)
	}
	for i, v := range r.unaccepted {
		if i == commentMaxFindings {
			_, _ = fmt.Fprintf(&b, "\n- and %d more; see the job summary.", len(r.unaccepted)-i)
			break
		}
		_, _ = fmt.Fprintf(&b, "\n- [%s](https://pkg.go.dev/vuln/%s) %s %s, %s: %s",
			markdownEscaper.Replace(v.id), v.id, markdownEscaper.Replace(v.module),
			markdownEscaper.Replace(v.version), fixedText(v), markdownEscaper.Replace(v.summary))
	}
	for _, id := range r.stale {
		_, _ = fmt.Fprintf(&b, "\n- stale accept entry: %s", markdownEscaper.Replace(id))
	}
	for _, problem := range r.problems {
		_, _ = fmt.Fprintf(&b, "\n- %s", markdownEscaper.Replace(oneLine(problem)))
	}
	if r.onlyExit3() {
		b.WriteString("\n- govulncheck reported vulnerabilities; see the job summary.")
	}
	return b.String() + "\n"
}

// oneLine joins the lines of text with single spaces, so a list item stays one line.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// printVuln writes one vulnerability and reports whether it is accepted.
func (r *report) printVuln(out io.Writer, v *vuln) bool {
	entry, listed := r.opts.accepted[v.id]
	isAccepted := listed && v.level != levelCalled
	verdict := "FAIL, " + v.level.String() + ", not accepted"
	switch {
	case isAccepted:
		verdict = "accepted, " + v.level.String()
	case listed:
		verdict = "FAIL, called; the accept entry does not apply: called code cannot be accepted"
	}
	_, _ = fmt.Fprintf(out, "\n%s  %s\n    %s %s, %s\n    %s\n",
		v.id, verdict, v.module, v.version, fixedText(v), v.summary)
	if len(v.symbols) > 0 {
		_, _ = fmt.Fprintf(out, "    calls: %s\n", strings.Join(v.symbols, ", "))
	}
	switch {
	case r.opts.mode != modeBinary:
	case len(v.targets) == len(r.opts.targets):
		_, _ = fmt.Fprintf(out, "    in: all %d binaries\n", len(v.targets))
	default:
		_, _ = fmt.Fprintf(out, "    in: %s\n", strings.Join(v.targets, ", "))
	}
	if isAccepted {
		_, _ = fmt.Fprintf(out, "    accepted: %s\n", entry.reason)
	}
	return isAccepted
}
