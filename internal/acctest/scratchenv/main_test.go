package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	planted = "permit_key_PLANTED0123456789"
	project = "proj1"
)

var start = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// fakeClock moves only when the command sleeps, and records each sleep.
type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(d time.Duration) {
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
}

type fakeEnv struct {
	id, key, createdAt string
}

// fakePermit serves the environment routes. Each request first takes the next planned
// answer for its method and path, if one is planned; otherwise it answers as the API does.
type fakePermit struct {
	mu        sync.Mutex
	envs      []fakeEnv
	planned   map[string][]int
	headers   map[string]string
	requests  []string
	pageSize  int
	scopeBody string
	// undead keeps an environment after a DELETE that answers 2xx, until it is deleted
	// this many more times.
	undead int
}

func newFake(t *testing.T) (*fakePermit, *httptest.Server) {
	t.Helper()
	fake := &fakePermit{
		planned:   map[string][]int{},
		headers:   map[string]string{},
		pageSize:  2,
		scopeBody: `{"project_id":"` + project + `","environment_id":null}`,
	}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return fake, server
}

func (f *fakePermit) add(id, key string, age time.Duration) {
	f.envs = append(f.envs, fakeEnv{id: id, key: key,
		createdAt: start.Add(-age).Format("2006-01-02T15:04:05.000000+00:00")})
}

func (f *fakePermit) plan(request string, statuses ...int) {
	f.planned[request] = append(f.planned[request], statuses...)
}

func (f *fakePermit) find(ref string) int {
	for i, env := range f.envs {
		if env.id == ref || env.key == ref {
			return i
		}
	}
	return -1
}

func (f *fakePermit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	request := r.Method + " " + r.URL.Path
	f.requests = append(f.requests, request)
	if r.Header.Get("Authorization") != "Bearer "+planted {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if statuses := f.planned[request]; len(statuses) > 0 {
		f.planned[request] = statuses[1:]
		if value, ok := f.headers[request]; ok {
			w.Header().Set("Retry-After", value)
		}
		w.WriteHeader(statuses[0])
		return
	}
	envs := "/v2/projects/" + project + "/envs"
	switch {
	case request == "GET /v2/api-key/scope":
		_, _ = w.Write([]byte(f.scopeBody))
	case request == "GET "+envs:
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		items := []map[string]string{}
		for i := (page - 1) * f.pageSize; i < min(page*f.pageSize, len(f.envs)); i++ {
			env := f.envs[i]
			items = append(items, map[string]string{
				"id": env.id, "key": env.key, "created_at": env.createdAt,
			})
		}
		_ = json.NewEncoder(w).Encode(items)
	case strings.HasPrefix(request, "GET "+envs+"/"):
		if f.find(strings.TrimPrefix(r.URL.Path, envs+"/")) < 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case strings.HasPrefix(request, "DELETE "+envs+"/"):
		i := f.find(strings.TrimPrefix(r.URL.Path, envs+"/"))
		if i < 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if f.undead > 0 {
			f.undead--
		} else {
			f.envs = append(f.envs[:i], f.envs[i+1:]...)
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func (f *fakePermit) count(request string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, seen := range f.requests {
		if seen == request {
			n++
		}
	}
	return n
}

type outcome struct {
	code    int
	out     string
	output  string
	summary string
	clock   *fakeClock
}

func runWith(t *testing.T, server *httptest.Server, command string,
	vars map[string]string) outcome {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{
		"PERMITIO_PROJECT_API_KEY": planted,
		"PERMITIO_API_URL":         server.URL,
		"GITHUB_OUTPUT":            filepath.Join(dir, "output"),
		"GITHUB_STEP_SUMMARY":      filepath.Join(dir, "summary"),
	}
	for name, value := range vars {
		env[name] = value
	}
	clock := &fakeClock{now: start}
	var out bytes.Buffer
	code := run([]string{command}, func(name string) string { return env[name] }, clock, &out)
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		return string(data)
	}
	got := outcome{code: code, out: out.String(), output: read("output"),
		summary: read("summary"), clock: clock}
	t.Logf("exit %d\n%s", code, got.out)
	if strings.Contains(got.out+got.output+got.summary, planted) {
		t.Errorf("the key was printed")
	}
	return got
}

const (
	envKey     = "tf-acc-42-1-test"
	envsPrefix = "/v2/projects/" + project + "/envs/"
)

func deleteVars() map[string]string {
	return map[string]string{
		"TF_ACC_ENVIRONMENT_KEY": envKey,
		"TF_ACC_ENVIRONMENT_ID":  "id1",
		"TF_ACC_PROJECT_ID":      project,
	}
}

func TestDeleteDeletesByIDAndConfirmsByIDAndKey(t *testing.T) {
	fake, server := newFake(t)
	fake.add("id1", envKey, time.Minute)
	got := runWith(t, server, "delete", deleteVars())
	if got.code != exitOK || len(fake.envs) != 0 {
		t.Fatalf("exit %d, %d environments left; want 0 and none", got.code, len(fake.envs))
	}
	for _, request := range []string{"DELETE " + envsPrefix + "id1", "GET " + envsPrefix + "id1",
		"GET " + envsPrefix + envKey} {
		if fake.count(request) != 1 {
			t.Errorf("%s sent %d times, want 1", request, fake.count(request))
		}
	}
	if !strings.Contains(got.out, "Deleted scratch environment "+envKey+".") {
		t.Errorf("output does not say it deleted the environment")
	}
}

func TestDeleteGoesByKeyWhenTheIDAnswers404(t *testing.T) {
	fake, server := newFake(t)
	fake.add("other-id", envKey, time.Minute)
	got := runWith(t, server, "delete", deleteVars())
	if got.code != exitOK || len(fake.envs) != 0 {
		t.Fatalf("exit %d, %d left; want 0 and none", got.code, len(fake.envs))
	}
	if fake.count("DELETE "+envsPrefix+envKey) != 1 {
		t.Errorf("no DELETE by key after the ID answered 404")
	}
}

func TestDeleteGoesByKeyWithoutAnID(t *testing.T) {
	fake, server := newFake(t)
	fake.add("id1", envKey, time.Minute)
	vars := deleteVars()
	delete(vars, "TF_ACC_ENVIRONMENT_ID")
	got := runWith(t, server, "delete", vars)
	if got.code != exitOK || fake.count("DELETE "+envsPrefix+envKey) != 1 {
		t.Fatalf("exit %d, %d DELETE requests by key; want 0 and 1", got.code,
			fake.count("DELETE "+envsPrefix+envKey))
	}
}

func TestDeleteRetriesAfterRetryAfterAndBackoff(t *testing.T) {
	for _, status := range []int{408, 429, 500, 502, 503, 504} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			fake, server := newFake(t)
			fake.add("id1", envKey, time.Minute)
			fake.plan("DELETE "+envsPrefix+"id1", status, status, status)
			fake.headers["DELETE "+envsPrefix+"id1"] = "7"
			got := runWith(t, server, "delete", deleteVars())
			if got.code != exitOK || len(fake.envs) != 0 {
				t.Fatalf("exit %d, %d left; want 0 and none", got.code, len(fake.envs))
			}
			// Retry-After 7 beats the backoff of 2 and 4, and the backoff of 8 beats it.
			want := []time.Duration{7 * time.Second, 7 * time.Second, 8 * time.Second}
			if fmt.Sprint(got.clock.sleeps) != fmt.Sprint(want) {
				t.Errorf("slept %v, want %v", got.clock.sleeps, want)
			}
		})
	}
}

func TestDeleteCapsRetryAfterAtAMinute(t *testing.T) {
	fake, server := newFake(t)
	fake.add("id1", envKey, time.Minute)
	fake.plan("DELETE "+envsPrefix+"id1", 429)
	fake.headers["DELETE "+envsPrefix+"id1"] = "3600"
	got := runWith(t, server, "delete", deleteVars())
	if got.code != exitOK || fmt.Sprint(got.clock.sleeps) != "[1m0s]" {
		t.Fatalf("exit %d, slept %v; want 0 and one minute", got.code, got.clock.sleeps)
	}
}

func TestDeleteReadsRetryAfterAsADate(t *testing.T) {
	fake, server := newFake(t)
	fake.add("id1", envKey, time.Minute)
	fake.plan("DELETE "+envsPrefix+"id1", 503)
	fake.headers["DELETE "+envsPrefix+"id1"] = start.Add(20 * time.Second).Format(http.TimeFormat)
	got := runWith(t, server, "delete", deleteVars())
	if got.code != exitOK || fmt.Sprint(got.clock.sleeps) != "[20s]" {
		t.Fatalf("exit %d, slept %v; want 0 and 20s", got.code, got.clock.sleeps)
	}
}

func TestDeleteDoesNotRetryOtherErrors(t *testing.T) {
	fake, server := newFake(t)
	fake.add("id1", envKey, time.Minute)
	fake.plan("DELETE "+envsPrefix+"id1", 403)
	got := runWith(t, server, "delete", deleteVars())
	// The 403 is not sent again at once; the environment is still there, so it is deleted
	// again after the backoff.
	if got.code != exitOK || got.clock.sleeps[0] != firstBackoff {
		t.Fatalf("exit %d, slept %v; want 0 after one backoff", got.code, got.clock.sleeps)
	}
}

func TestDeleteDeletesAgainWhileAGETFindsIt(t *testing.T) {
	fake, server := newFake(t)
	fake.add("id1", envKey, time.Minute)
	fake.undead = 2
	got := runWith(t, server, "delete", deleteVars())
	if got.code != exitOK || fake.count("DELETE "+envsPrefix+"id1") != 3 {
		t.Fatalf("exit %d, %d DELETE requests; want 0 and 3", got.code,
			fake.count("DELETE "+envsPrefix+"id1"))
	}
}

func TestDeleteGivesUpAfterItsTimeAndSaysWhatTheAPIAnswered(t *testing.T) {
	fake, server := newFake(t)
	fake.add("id1", envKey, time.Minute)
	fake.undead = 1000
	got := runWith(t, server, "delete", deleteVars())
	if got.code != exitMayRemain {
		t.Fatalf("exit %d, want %d", got.code, exitMayRemain)
	}
	if elapsed := got.clock.now.Sub(start); elapsed > perEnvironment {
		t.Errorf("it took %v, more than %v", elapsed, perEnvironment)
	}
	for _, want := range []string{"::warning title=Scratch environment may remain::",
		"GET by ID HTTP 200", "GET by key HTTP 200"} {
		if !strings.Contains(got.out, want) {
			t.Errorf("output does not contain %q", want)
		}
	}
	if !strings.Contains(got.summary, envKey+" may still exist") {
		t.Errorf("the job summary does not name the environment:\n%s", got.summary)
	}
}

func TestDeleteGivesUpWhenTheAPIDoesNotAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			return
		}
		conn, _, err := hijacker.Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(server.Close)
	got := runWith(t, server, "delete", deleteVars())
	if got.code != exitMayRemain || !strings.Contains(got.out, "no answer") {
		t.Fatalf("exit %d; want %d and no answer named", got.code, exitMayRemain)
	}
}

func TestDeleteFollowsNoRedirect(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
	}))
	t.Cleanup(target.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL+"/elsewhere")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	got := runWith(t, server, "delete", deleteVars())
	if n := hits.Load(); n != 0 {
		t.Errorf("a redirect was followed %d times, with the key", n)
	}
	if got.code != exitMayRemain {
		t.Errorf("exit %d, want %d", got.code, exitMayRemain)
	}
}

func TestDeleteRefusesAKeyCIDoesNotMake(t *testing.T) {
	_, server := newFake(t)
	for _, key := range []string{"", "tf-acc-", "prod", "tfacc-42-1", "tf-acc-42"} {
		vars := deleteVars()
		vars["TF_ACC_ENVIRONMENT_KEY"] = key
		if got := runWith(t, server, "delete", vars); got.code != exitDidNotRun {
			t.Errorf("key %q: exit %d, want %d", key, got.code, exitDidNotRun)
		}
	}
}

func sweepFake(t *testing.T) (*fakePermit, *httptest.Server) {
	t.Helper()
	fake, server := newFake(t)
	fake.add("a", "tf-acc-1-1-test", 7*time.Hour)
	fake.add("b", "tf-acc-2-1", 30*time.Hour)
	fake.add("c", "tf-acc-3-1-test", time.Hour)
	fake.add("d", "prod", 100*time.Hour)
	fake.add("e", "tfacc-x9", 100*time.Hour)
	// The environment TestAccProjectKeyEnvironment creates in CI.
	fake.add("f", "tf-acc-4-1-test-env", 100*time.Hour)
	fake.add("g", "xtf-acc-5-1-test", 100*time.Hour)
	fake.add("h", "tf-acc-6-1-Test", 100*time.Hour)
	return fake, server
}

// scratch-env-sweep.yml sets SCRATCH_ENV_DELETE to "false" when it only lists, and a
// run outside it leaves it unset.
func TestSweepListsOnlyCIKeysOlderThanTheAgeAndDeletesNothing(t *testing.T) {
	for _, value := range []string{"", "false"} {
		t.Run(fmt.Sprintf("SCRATCH_ENV_DELETE=%q", value), func(t *testing.T) {
			sweepListsOnly(t, value)
		})
	}
}

func sweepListsOnly(t *testing.T, deleteValue string) {
	t.Helper()
	fake, server := sweepFake(t)
	got := runWith(t, server, "sweep", map[string]string{
		"MAX_AGE_HOURS": "6", "SCRATCH_ENV_DELETE": deleteValue,
	})
	if got.code != exitOK || len(fake.envs) != 8 {
		t.Fatalf("exit %d, %d environments; want 0 and all 8", got.code, len(fake.envs))
	}
	if got.output != "found=3\ndeleted=0\nfailed=0\n" {
		t.Errorf("outputs %q, want 3 found, none deleted", got.output)
	}
	for _, key := range []string{"tf-acc-1-1-test", "tf-acc-2-1", "tf-acc-4-1-test-env"} {
		if !strings.Contains(got.summary, "`"+key+"`") {
			t.Errorf("the summary does not list %s", key)
		}
	}
	for _, key := range []string{"tf-acc-3-1-test", "prod", "tfacc-x9", "xtf-acc", "Test"} {
		if strings.Contains(got.summary, key) {
			t.Errorf("the summary lists %s", key)
		}
	}
	for _, request := range fake.requests {
		if strings.HasPrefix(request, "DELETE") {
			t.Errorf("list mode sent %s", request)
		}
	}
}

func TestSweepDeletesWhenAsked(t *testing.T) {
	fake, server := sweepFake(t)
	got := runWith(t, server, "sweep", map[string]string{
		"MAX_AGE_HOURS": "6", "SCRATCH_ENV_DELETE": "true",
	})
	if got.code != exitOK || len(fake.envs) != 5 {
		t.Fatalf("exit %d, %d environments; want 0 and 5", got.code, len(fake.envs))
	}
	if got.output != "found=3\ndeleted=3\nfailed=0\n" {
		t.Errorf("outputs %q, want 3 found and deleted", got.output)
	}
}

func TestSweepExits1WhenALeftoverMayRemain(t *testing.T) {
	fake, server := sweepFake(t)
	fake.undead = 1000
	got := runWith(t, server, "sweep", map[string]string{
		"MAX_AGE_HOURS": "6", "SCRATCH_ENV_DELETE": "true",
	})
	if got.code != exitMayRemain || !strings.Contains(got.output, "failed=3") {
		t.Fatalf("exit %d, outputs %q; want %d and 3 failed", got.code, got.output, exitMayRemain)
	}
}

func TestSweepExits2WhenItDidNotRun(t *testing.T) {
	tests := map[string]struct {
		vars  map[string]string
		setup func(*fakePermit)
	}{
		"no key":        {vars: map[string]string{"PERMITIO_PROJECT_API_KEY": ""}},
		"age under 1":   {vars: map[string]string{"MAX_AGE_HOURS": "0"}},
		"age not a num": {vars: map[string]string{"MAX_AGE_HOURS": "six"}},
		"env-level key": {setup: func(f *fakePermit) {
			f.scopeBody = `{"project_id":"` + project + `","environment_id":"e"}`
		}},
		"listing fails": {setup: func(f *fakePermit) {
			f.plan("GET /v2/projects/"+project+"/envs", 403)
		}},
		"bad created_at": {setup: func(f *fakePermit) {
			f.envs = append(f.envs, fakeEnv{id: "z", key: "tf-acc-9-1", createdAt: "yesterday"})
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fake, server := sweepFake(t)
			if tt.setup != nil {
				tt.setup(fake)
			}
			vars := map[string]string{"MAX_AGE_HOURS": "6"}
			for k, v := range tt.vars {
				vars[k] = v
			}
			if got := runWith(t, server, "sweep", vars); got.code != exitDidNotRun {
				t.Fatalf("exit %d, want %d", got.code, exitDidNotRun)
			}
		})
	}
}

func TestSweepReadsEveryPage(t *testing.T) {
	fake, server := newFake(t)
	for i := range 7 {
		fake.add("id"+strconv.Itoa(i), "tf-acc-"+strconv.Itoa(i)+"-1-test", 10*time.Hour)
	}
	got := runWith(t, server, "sweep", map[string]string{"MAX_AGE_HOURS": "6"})
	if got.output != "found=7\ndeleted=0\nfailed=0\n" {
		t.Fatalf("outputs %q, want all 7 found across the pages", got.output)
	}
}

func TestUsage(t *testing.T) {
	_, server := newFake(t)
	if got := runWith(t, server, "purge", nil); got.code != exitDidNotRun {
		t.Fatalf("exit %d, want %d", got.code, exitDidNotRun)
	}
}

func TestCreatedAtReadsTheAPIsForms(t *testing.T) {
	for value, want := range map[string]time.Time{
		"2026-12-15T10:00:00+00:00":        start.Add(-2 * time.Hour),
		"2026-12-15T10:00:00.123456Z":      start.Add(-2*time.Hour + 123456*time.Microsecond),
		"2026-12-15T12:00:00+02:00":        start.Add(-2 * time.Hour),
		"2026-12-15T10:00:00":              start.Add(-2 * time.Hour),
		"2026-12-15T10:00:00.5":            start.Add(-2*time.Hour + 500*time.Millisecond),
		"2026-12-15T07:00:00.000000-03:00": start.Add(-2 * time.Hour),
	} {
		got, err := createdAt(value)
		if err != nil || !got.Equal(want) {
			t.Errorf("createdAt(%q) = %v, %v; want %v", value, got, err, want)
		}
	}
}

func TestDeleteIsNotGoneWhileTheKeyStillFindsIt(t *testing.T) {
	fake, server := newFake(t)
	fake.add("id1", envKey, time.Minute)
	fake.undead = 1
	fake.plan("GET "+envsPrefix+"id1", http.StatusNotFound)
	got := runWith(t, server, "delete", deleteVars())
	if got.code != exitOK || fake.count("DELETE "+envsPrefix+"id1") != 2 {
		t.Fatalf("exit %d, %d DELETE requests by ID; want 0 and 2: a 404 by ID alone is not gone",
			got.code, fake.count("DELETE "+envsPrefix+"id1"))
	}
}
