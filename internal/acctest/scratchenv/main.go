// Command scratchenv deletes the acceptance tests' scratch Permit environments: the one a
// CI run created (delete), and the ones runs left behind (sweep). checks.yml's acceptance
// job runs delete in its last step, and scratch-env-sweep.yml runs sweep every day.
//
//	scratchenv delete   deletes TF_ACC_ENVIRONMENT_KEY (and TF_ACC_ENVIRONMENT_ID, when
//	                    set) from the project TF_ACC_PROJECT_ID.
//	scratchenv sweep    lists the environments of the key's project whose key has the
//	                    form CI gives them (tf-acc-<run id>-...) and that are older than
//	                    MAX_AGE_HOURS, and deletes them when SCRATCH_ENV_DELETE is true.
//
// Both read the project-level key from PERMITIO_PROJECT_API_KEY, in their environment,
// never on their command line, and the API from PERMITIO_API_URL (default
// https://api.permit.io). No request follows a redirect, and nothing prints the key.
//
// A delete goes by ID, and by key when there is no ID or the ID answers 404. No answer,
// or 408, 429, 500, 502, 503 or 504, is sent again after what Retry-After asks (at most
// a minute) and never sooner than a backoff of 2 seconds doubling to 30, for about 3
// minutes per environment. An environment is gone when a GET by ID and a GET by key both
// answer 404; while either finds it, it is deleted again. One that may still exist is a
// ::warning:: with what the API answered, a line in the job summary, and exit 1.
//
// The sweep writes found, deleted and failed to GITHUB_OUTPUT and lists each leftover,
// with its ID, creation time and what became of it, in GITHUB_STEP_SUMMARY.
//
// Exit codes: 0 deleted, or listed or deleted every leftover; 1 an environment may still
// exist; 2 did not run (an input is missing or wrong, or the listing failed).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	exitOK        = 0
	exitMayRemain = 1
	exitDidNotRun = 2

	defaultAPI = "https://api.permit.io"
	// perEnvironment is how long one environment's delete may take, retries included.
	perEnvironment = 3 * time.Minute
	firstBackoff   = 2 * time.Second
	maxBackoff     = 30 * time.Second
	maxRetryAfter  = time.Minute
	requestTimeout = 30 * time.Second
	pageSize       = 100
	maxPages       = 1000
	minAgeHours    = 1
)

// keyPattern matches the keys CI gives scratch environments: tf-acc-<run id>-<attempt>
// and a job suffix, and the tf-acc-<run id>-<attempt> form from before the suffix.
var keyPattern = regexp.MustCompile(`^tf-acc-[0-9]+(-[a-z0-9]+)+$`)

// retriable are the answers that are sent again.
var retriable = map[int]bool{
	http.StatusRequestTimeout:      true,
	http.StatusTooManyRequests:     true,
	http.StatusInternalServerError: true,
	http.StatusBadGateway:          true,
	http.StatusServiceUnavailable:  true,
	http.StatusGatewayTimeout:      true,
}

// clock is the time the command reads and waits on; the tests give a fake one.
type clock interface {
	Now() time.Time
	Sleep(d time.Duration)
}

type realClock struct{}

func (realClock) Now() time.Time        { return time.Now() }
func (realClock) Sleep(d time.Duration) { time.Sleep(d) }

// api sends the Permit API requests with the project key.
type api struct {
	base   string
	key    string
	client *http.Client
	clock  clock
	out    io.Writer
}

// answer is what one request got: a status, or no answer and why.
type answer struct {
	status int
	body   []byte
	err    error
}

func (a answer) String() string {
	if a.err != nil {
		return "no answer (" + a.err.Error() + ")"
	}
	return "HTTP " + strconv.Itoa(a.status)
}

func (a answer) ok() bool { return a.err == nil && a.status >= 200 && a.status < 300 }

func (a answer) notFound() bool { return a.err == nil && a.status == http.StatusNotFound }

func newAPI(env func(string) string, c clock, out io.Writer) (*api, error) {
	key := env("PERMITIO_PROJECT_API_KEY")
	if key == "" {
		return nil, errors.New("PERMITIO_PROJECT_API_KEY is not set; CI sets it from the " +
			"organization secret PERMITIO_SDK_CI_PROJECT_API_KEY")
	}
	base := env("PERMITIO_API_URL")
	if base == "" {
		base = defaultAPI
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, fmt.Errorf("PERMITIO_API_URL %q is not an http(s) URL", base)
	}
	client := &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	base = strings.TrimRight(base, "/")
	return &api{base: base, key: key, client: client, clock: c, out: out}, nil
}

// retryAfter is how long the answer asks to wait, at most maxRetryAfter; 0 when it does
// not ask.
func retryAfter(header string, now time.Time) time.Duration {
	if header == "" {
		return 0
	}
	var wait time.Duration
	if seconds, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && seconds > 0 {
		wait = time.Duration(seconds) * time.Second
	} else if at, err := http.ParseTime(header); err == nil {
		wait = at.Sub(now)
	}
	return min(max(wait, 0), maxRetryAfter)
}

// do sends a request until it gets an answer that is not retriable or the deadline
// passes, and returns the last answer.
func (a *api) do(method, path string, deadline time.Time) answer {
	backoff := firstBackoff
	for {
		got, header := a.sendWithHeader(method, path)
		if got.err == nil && !retriable[got.status] {
			return got
		}
		wait := max(backoff, retryAfter(header, a.clock.Now()))
		if a.clock.Now().Add(wait).After(deadline) {
			return got
		}
		a.clock.Sleep(wait)
		backoff = min(backoff*2, maxBackoff)
	}
}

// sendWithHeader sends one request once, and returns the answer and its Retry-After
// header.
func (a *api) sendWithHeader(method, path string) (answer, string) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, http.NoBody)
	if err != nil {
		return answer{err: err}, ""
	}
	req.Header.Set("Authorization", "Bearer "+a.key)
	resp, err := a.client.Do(req)
	if err != nil {
		return answer{err: errors.New(strings.ReplaceAll(err.Error(), a.key, "***"))}, ""
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<22))
	if err != nil {
		return answer{err: err}, ""
	}
	return answer{status: resp.StatusCode, body: body}, resp.Header.Get("Retry-After")
}

func envPath(project, ref string) string {
	return "/v2/projects/" + url.PathEscape(project) + "/envs/" + url.PathEscape(ref)
}

// deleteEnvironment deletes the environment and confirms it is gone. It returns "" when
// it is gone, and what the API last answered when it may still exist.
func (a *api) deleteEnvironment(project, id, key string) string {
	deadline := a.clock.Now().Add(perEnvironment)
	backoff := firstBackoff
	for {
		ref := key
		if id != "" {
			ref = id
		}
		got := a.do(http.MethodDelete, envPath(project, ref), deadline)
		if got.notFound() && ref != key {
			got = a.do(http.MethodDelete, envPath(project, key), deadline)
		}
		last := "DELETE " + got.String()
		goneByID := id == ""
		if !goneByID {
			byID := a.do(http.MethodGet, envPath(project, id), deadline)
			goneByID = byID.notFound()
			if !goneByID {
				last += ", GET by ID " + byID.String()
			}
		}
		byKey := a.do(http.MethodGet, envPath(project, key), deadline)
		if goneByID && byKey.notFound() {
			return ""
		}
		if !byKey.notFound() {
			last += ", GET by key " + byKey.String()
		}
		if a.clock.Now().Add(backoff).After(deadline) {
			return last
		}
		a.clock.Sleep(backoff)
		backoff = min(backoff*2, maxBackoff)
	}
}

// projectOfKey reads the project of the key from its scope, and refuses a key that is
// not a project-level key.
func (a *api) projectOfKey() (string, error) {
	got := a.do(http.MethodGet, "/v2/api-key/scope", a.clock.Now().Add(perEnvironment))
	if !got.ok() {
		return "", fmt.Errorf("reading the key's scope got %s", got)
	}
	var scope struct {
		ProjectID     string `json:"project_id"`
		EnvironmentID string `json:"environment_id"`
	}
	if err := json.Unmarshal(got.body, &scope); err != nil {
		return "", errors.New("the key's scope is not JSON")
	}
	if scope.ProjectID == "" || scope.EnvironmentID != "" {
		return "", errors.New("PERMITIO_PROJECT_API_KEY is not a project-level key")
	}
	return scope.ProjectID, nil
}

type environment struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	CreatedAt string `json:"created_at"`
}

// list reads every page of the project's environments.
func (a *api) list(project string) ([]environment, error) {
	var all []environment
	for page := 1; page <= maxPages; page++ {
		path := fmt.Sprintf("/v2/projects/%s/envs?page=%d&per_page=%d",
			url.PathEscape(project), page, pageSize)
		got := a.do(http.MethodGet, path, a.clock.Now().Add(perEnvironment))
		if !got.ok() {
			return nil, fmt.Errorf("listing page %d of the environments got %s", page, got)
		}
		var items []environment
		if err := json.Unmarshal(got.body, &items); err != nil {
			return nil, fmt.Errorf("page %d of the environments is not a list", page)
		}
		if len(items) == 0 {
			return all, nil
		}
		all = append(all, items...)
	}
	return nil, fmt.Errorf("the environments run past %d pages", maxPages)
}

// createdAt reads an environment's creation time; a time with no zone is UTC.
func createdAt(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999"} {
		if at, err := time.Parse(layout, value); err == nil {
			return at, nil
		}
	}
	return time.Time{}, fmt.Errorf("created_at %q is not an ISO 8601 time", value)
}

func annotate(out io.Writer, level, title, message string) {
	message = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(message)
	_, _ = fmt.Fprintf(out, "::%s title=%s::%s\n", level, title, message)
}

func appendFile(path, text string) error {
	if path == "" {
		return nil
	}
	// The runner's own file, which GITHUB_OUTPUT or GITHUB_STEP_SUMMARY names.
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600) //nolint:gosec // G304
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

func runDelete(env func(string) string, a *api) int {
	key := env("TF_ACC_ENVIRONMENT_KEY")
	project := env("TF_ACC_PROJECT_ID")
	if !keyPattern.MatchString(key) || project == "" {
		annotate(a.out, "error", "Scratch environment not deleted",
			"TF_ACC_ENVIRONMENT_KEY must be a tf-acc- key and TF_ACC_PROJECT_ID set.")
		return exitDidNotRun
	}
	if last := a.deleteEnvironment(project, env("TF_ACC_ENVIRONMENT_ID"), key); last != "" {
		message := fmt.Sprintf("Scratch environment %s may still exist: %s. The daily sweep "+
			"lists it (CONTRIBUTING.md, Leftover scratch environments).", key, last)
		annotate(a.out, "warning", "Scratch environment may remain", message)
		if err := appendFile(env("GITHUB_STEP_SUMMARY"), "- "+message+"\n"); err != nil {
			annotate(a.out, "warning", "Job summary not written", err.Error())
		}
		return exitMayRemain
	}
	_, _ = fmt.Fprintf(a.out, "Deleted scratch environment %s.\n", key)
	return exitOK
}

func runSweep(env func(string) string, a *api) int {
	hours, err := strconv.Atoi(env("MAX_AGE_HOURS"))
	if err != nil || hours < minAgeHours {
		annotate(a.out, "error", "Sweep did not run",
			fmt.Sprintf("MAX_AGE_HOURS must be a whole number of hours, at least %d.",
				minAgeHours))
		return exitDidNotRun
	}
	remove := env("SCRATCH_ENV_DELETE") == "true"
	project, err := a.projectOfKey()
	if err != nil {
		annotate(a.out, "error", "Sweep did not run", err.Error())
		return exitDidNotRun
	}
	all, err := a.list(project)
	if err != nil {
		annotate(a.out, "error", "Sweep did not run", err.Error())
		return exitDidNotRun
	}
	cutoff := a.clock.Now().Add(-time.Duration(hours) * time.Hour)
	var summary bytes.Buffer
	mode := "lists them only"
	if remove {
		mode = "deletes them"
	}
	_, _ = fmt.Fprintf(&summary, "### Leftover scratch environments\n\nKeys like "+
		"`tf-acc-<run id>-...`, older than %d hours. This run %s.\n\n", hours, mode)
	found, deleted, failed := 0, 0, 0
	for _, environment := range all {
		if !keyPattern.MatchString(environment.Key) {
			continue
		}
		at, err := createdAt(environment.CreatedAt)
		if err != nil {
			annotate(a.out, "error", "Sweep did not run", environment.Key+": "+err.Error())
			return exitDidNotRun
		}
		if !at.Before(cutoff) {
			continue
		}
		found++
		outcome := "listed"
		if remove {
			if last := a.deleteEnvironment(project, environment.ID, environment.Key); last != "" {
				failed++
				outcome = "may still exist: " + last
				annotate(a.out, "warning", "Scratch environment may remain",
					environment.Key+" may still exist: "+last)
			} else {
				deleted++
				outcome = "deleted"
			}
		}
		_, _ = fmt.Fprintf(a.out, "%s (%s, created %s): %s\n", environment.Key, environment.ID,
			environment.CreatedAt, outcome)
		_, _ = fmt.Fprintf(&summary, "- `%s` (`%s`, created %s): %s\n", environment.Key,
			environment.ID, at.UTC().Format(time.RFC3339), outcome)
	}
	if found == 0 {
		summary.WriteString("None.\n")
	}
	outputs := fmt.Sprintf("found=%d\ndeleted=%d\nfailed=%d\n", found, deleted, failed)
	for path, text := range map[string]string{
		env("GITHUB_OUTPUT"):       outputs,
		env("GITHUB_STEP_SUMMARY"): summary.String(),
	} {
		if err := appendFile(path, text); err != nil {
			annotate(a.out, "error", "Sweep did not complete", err.Error())
			return exitDidNotRun
		}
	}
	_, _ = fmt.Fprintf(a.out, "Found %d leftover scratch environments, deleted %d, %d may "+
		"still exist.\n", found, deleted, failed)
	if failed > 0 {
		return exitMayRemain
	}
	return exitOK
}

// run is the command: it returns the exit code.
func run(args []string, env func(string) string, c clock, out io.Writer) int {
	if len(args) != 1 || (args[0] != "delete" && args[0] != "sweep") {
		annotate(out, "error", "scratchenv", "usage: scratchenv delete|sweep")
		return exitDidNotRun
	}
	a, err := newAPI(env, c, out)
	if err != nil {
		annotate(out, "error", "scratchenv did not run", err.Error())
		return exitDidNotRun
	}
	if args[0] == "delete" {
		return runDelete(env, a)
	}
	return runSweep(env, a)
}

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, realClock{}, os.Stdout))
}
