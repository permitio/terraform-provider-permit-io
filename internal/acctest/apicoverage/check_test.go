package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// testSpec is a small spec: things with a color enum, a beta operation that is not
// GA, and a deprecated one.
const testSpec = `{
  "openapi": "3.1.0",
  "info": {"title": "Test API", "version": "1"},
  "paths": {
    "/v2/things": {
      "get": {"operationId": "list_things", "tags": ["Things"], "responses": {"200": {
        "description": "ok", "content": {"application/json": {"schema": {
          "type": "array", "items": {"$ref": "#/components/schemas/ThingRead"}}}}}}},
      "post": {"operationId": "create_thing", "tags": ["Things"], "responses": {"200": {
        "content": {"application/json": {"schema": {"$ref": "#/components/schemas/ThingRead"}}}}}}
    },
    "/v2/things/{thing_id}": {
      "get": {"operationId": "get_thing", "tags": ["Things"], "summary": "Get a thing",
        "responses": {"200": {"content": {"application/json": {"schema": {
          "$ref": "#/components/schemas/ThingRead"}}}}}},
      "delete": {"operationId": "delete_thing", "tags": ["Things"], "responses": {"204": {}}}
    },
    "/v2/beta": {"get": {"operationId": "beta_op", "tags": ["Beta (EAP)"], "responses": {}}},
    "/v2/old": {"get": {"operationId": "old_op", "tags": ["Things"], "deprecated": true,
      "responses": {}}}
  },
  "components": {"schemas": {
    "Color": {"type": "string", "enum": ["red", "green"]},
    "ThingRead": {"type": "object", "properties": {
      "key": {"type": "string", "example": "a-key"},
      "color": {"allOf": [{"$ref": "#/components/schemas/Color"}]}}}
  }}
}`

const testTriage = `operations:
  list_things: {status: equivalent, surface: [permitio_thing], reason: list-variant}
  create_thing: {status: covered, surface: [permitio_thing], calls: [Things.Create]}
  get_thing: {status: covered, surface: [permitio_thing, data.permitio_thing], calls: [Things.Get]}
  delete_thing: {status: covered, surface: [permitio_thing], calls: ["things.remove (HTTP)"]}
  beta_op: {status: excluded, reason: not-ga}
  old_op: {status: excluded, reason: deprecated}
`

// testColor rejects the values it does not know, as the SDK's enums do.
type testColor string

func (c *testColor) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if value != "red" && value != "green" {
		return fmt.Errorf("%s is not a valid Color", value)
	}
	*c = testColor(value)
	return nil
}

type testThing struct {
	Key   string    `json:"key"`
	Color testColor `json:"color"`
}

// testOpenThing is a thing as a provider type reads it, with any color.
type testOpenThing struct {
	Key   string `json:"key"`
	Color string `json:"color"`
}

// testFacts are call sites that send create_thing, get_thing and delete_thing.
func testFacts() facts {
	return facts{
		sites: []callSite{
			{position: "things/client.go:10:2", pkg: "things", call: "Things.Create", sdk: true,
				routes: []route{{"POST", "/v2/things"}}},
			{position: "things/client.go:20:2", pkg: "things", call: "Things.Get", sdk: true,
				routes: []route{{"GET", "/v2/things/{id}"}}},
			{position: "things/client.go:30:2", pkg: "things", call: "things.remove (HTTP)",
				routes: []route{{"DELETE", "/v2/things/{thing_id}"}}},
		},
		sdkOperations: 3,
		models: map[string][]reflect.Type{
			route{"POST", "/v2/things"}.key():    {reflect.TypeFor[*testThing]()},
			route{"GET", "/v2/things/{x}"}.key(): {reflect.TypeFor[*testThing]()},
			route{"GET", "/v2/things"}.key():     {reflect.TypeFor[[]testThing]()},
		},
		surfaces: map[string][]string{
			".":      {"provider"},
			"things": {"permitio_thing", "data.permitio_thing"},
		},
		attributes: map[string][]string{
			"provider":            {"api_key"},
			"permitio_thing":      {"color", "key"},
			"data.permitio_thing": {"key"},
		},
		resources: 1, dataSources: 1,
	}
}

var testMinimums = minimums{operations: 5, tags: 2, sdkCallSites: 1, sdkOperations: 3,
	resources: 1, dataSources: 1}

// writeCoverage writes a coverage directory with the spec, in its vendored form
// when it is JSON, pinned by its lock.
func writeCoverage(t *testing.T, spec, triage string) string {
	t.Helper()
	dir := t.TempDir()
	if canonical, err := canonicalSpec([]byte(spec)); err == nil {
		spec = string(canonical)
	}
	lock := fmt.Sprintf(`{"url": "https://example.com/openapi.json", "sha256": %q, `+
		`"fetched_at": "2026-01-01T00:00:00Z"}`, sha256Hex([]byte(spec)))
	for name, content := range map[string]string{
		specFile: spec, lockName: lock, triageName: triage,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runCheck(t *testing.T, dir string, f facts, live string) *runResult {
	t.Helper()
	gather := func() (facts, error) { return f, nil }
	return check(options{dir: dir, live: live}, gather, testMinimums)
}

// wantResult fails the test unless the result has the exit code and, for each of
// want, a finding or reason it did not run that contains it.
func wantResult(t *testing.T, r *runResult, code int, want ...string) {
	t.Helper()
	if got := r.exitCode(); got != code {
		t.Errorf("exit code = %d, want %d; findings %q, not run %q", got, code, r.findings,
			r.notRun)
	}
	all := strings.Join(append(slices.Clone(r.findings), r.notRun...), "\n")
	for _, text := range want {
		if !strings.Contains(all, text) {
			t.Errorf("no finding contains %q; findings:\n%s", text, all)
		}
	}
}

// listThings is the triage of list_things in testTriage.
const listThings = "list_things: {status: equivalent, surface: [permitio_thing], " +
	"reason: list-variant}"

// blueSpec is the test spec with a color the SDK's model rejects.
var blueSpec = strings.Replace(testSpec, `["red", "green"]`, `["red", "green", "blue"]`, 1)

// knownBlue is the known decode failure of blueSpec.
const knownBlue = "{variant: Color=blue, models: ['*main.testThing'], " +
	"error: blue is not a valid Color, note: Blue is new.}"

// knownFailures returns the test triage with these known decode failures.
func knownFailures(entries ...string) string {
	return testTriage + "known_decode_failures:\n  - " + strings.Join(entries, "\n  - ") + "\n"
}

// addOperation returns the test spec with one more operation.
func addOperation(operation string) string {
	return strings.Replace(testSpec, `"/v2/beta":`, operation+`, "/v2/beta":`, 1)
}

// newOperation is PUT /v2/new, put_new, with a tag.
func newOperation(tag string) string {
	return fmt.Sprintf(`"/v2/new": {"put": {"operationId": "put_new", "tags": [%q]}}`, tag)
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		triage string
		facts  func(f *facts)
		code   int
		want   []string
	}{
		{name: "clean", code: exitClean},
		{
			name: "a new GA operation is untriaged",
			spec: addOperation(newOperation("Things")),
			code: exitFindings, want: []string{"untriaged: put_new (PUT /v2/new)"},
		},
		{
			name: "a new operation that is not GA is untriaged",
			spec: addOperation(newOperation("New (EAP)")),
			code: exitFindings, want: []string{"untriaged: put_new (PUT /v2/new), not GA"},
		},
		{
			name:  "a covered operation lost its call site",
			facts: func(f *facts) { f.sites = f.sites[1:] },
			code:  exitFindings,
			want:  []string{"stale: create_thing is triaged covered, but no call site sends it"},
		},
		{
			name: "a call sends a route the spec does not have",
			facts: func(f *facts) {
				f.sites[0].routes = append(f.sites[0].routes, route{"PUT", "/v2/things"})
			},
			code: exitFindings,
			want: []string{"things/client.go:10:2: Things.Create sends PUT /v2/things, " +
				"which is not in the spec"},
		},
		{
			name:  "an operation that is not triaged covered is sent",
			facts: func(f *facts) { f.sites[0].routes = []route{{"GET", "/v2/things"}} },
			code:  exitFindings,
			want: []string{"list_things is triaged equivalent, but Things.Create sends it",
				"stale: create_thing is triaged covered"},
		},
		{
			name:   "a covered operation lists a call that does not send it",
			triage: strings.Replace(testTriage, "calls: [Things.Get]", "calls: [Things.Read]", 1),
			code:   exitFindings,
			want: []string{"get_thing lists the call Things.Read, which does not send it",
				"get_thing is sent by Things.Get; add the call to its calls"},
		},
		{
			name:   "an entry for an operation the spec does not have",
			triage: testTriage + "  gone_op: {status: excluded, reason: imperative}\n",
			code:   exitFindings,
			want:   []string{"stale: operations.yaml triages gone_op"},
		},
		{
			name: "an entry with a reason for another status",
			triage: strings.Replace(testTriage, "reason: list-variant", "reason: imperative",
				1),
			code: exitFindings,
			want: []string{"list_things: reason imperative does not explain a equivalent"},
		},
		{
			name: "an operation excluded as not-planned",
			triage: strings.Replace(testTriage, listThings,
				"list_things: {status: excluded, reason: not-planned}", 1),
			code: exitFindings,
			want: []string{`list_things: reason "not-planned" is not in the vocabulary`},
		},
		{
			name: "a deferred operation without a note",
			triage: strings.Replace(testTriage, listThings,
				"list_things: {status: excluded, reason: deferred}", 1),
			code: exitFindings,
			want: []string{"list_things: a deferred operation needs a note that names what " +
				"would bring it in"},
		},
		{
			name: "a deferred operation with a note",
			triage: strings.Replace(testTriage, listThings,
				"list_things: {status: excluded, reason: deferred, note: A user asks for it.}", 1),
			code: exitClean,
		},
		{
			name: "an operation excluded as not-ga is GA",
			spec: strings.Replace(testSpec, `"Beta (EAP)"`, `"Beta"`, 1),
			code: exitFindings,
			want: []string{"stale: beta_op is excluded as not-ga, but the spec has it GA"},
		},
		{
			name: "an operation excluded as deprecated is not deprecated",
			spec: strings.Replace(testSpec, `"deprecated": true`, `"deprecated": false`, 1),
			code: exitFindings,
			want: []string{"stale: old_op is excluded as deprecated, but the spec does not " +
				"deprecate it"},
		},
		{
			name: "a deprecated operation excluded for another reason",
			triage: strings.Replace(testTriage, "old_op: {status: excluded, reason: deprecated}",
				"old_op: {status: excluded, reason: imperative}", 1),
			code: exitFindings,
			want: []string{"old_op is deprecated in the spec; exclude it as deprecated"},
		},
		{
			name: "an operation that is not GA excluded for another reason",
			triage: strings.Replace(testTriage, "beta_op: {status: excluded, reason: not-ga}",
				"beta_op: {status: excluded, reason: imperative}", 1),
			code: exitFindings,
			want: []string{"beta_op is not GA in the spec; exclude it as not-ga"},
		},
		{
			name: "a covered operation the spec deprecates",
			spec: strings.Replace(testSpec, `"summary": "Get a thing"`, `"deprecated": true`, 1),
			code: exitFindings,
			want: []string{"get_thing is covered, but the spec has it deprecated"},
		},
		{
			name: "a covered operation the spec deprecates, with a note",
			spec: strings.Replace(testSpec, `"summary": "Get a thing"`, `"deprecated": true`, 1),
			triage: strings.Replace(testTriage, "calls: [Things.Get]",
				"calls: [Things.Get], note: The provider moves to get_thing_v2.", 1),
			code: exitClean,
		},
		{
			name: "a covered operation the spec deprecates, with a blank note",
			spec: strings.Replace(testSpec, `"summary": "Get a thing"`, `"deprecated": true`, 1),
			triage: strings.Replace(testTriage, "calls: [Things.Get]",
				`calls: [Things.Get], note: " "`, 1),
			code: exitFindings,
			want: []string{"get_thing is covered, but the spec has it deprecated; move the " +
				"provider off it, or give its entry a note on how it will move off it"},
		},
		{
			name: "a ticket instead of a note did not run",
			triage: testTriage +
				"  put_new: {status: planned, reason: new-resource, ticket: X-1}\n",
			code: exitDidNotRun, want: []string{"field ticket not found"},
		},
		{
			name: "a covered operation the spec moves to early access",
			spec: strings.Replace(testSpec, `["Things"], "responses": {"204"`,
				`["Things (EAP)"], "responses": {"204"`, 1),
			code: exitFindings,
			want: []string{"delete_thing is covered, but the spec has it not GA"},
		},
		{
			name: "a surface the provider does not have",
			triage: strings.Replace(testTriage, "surface: [permitio_thing], reason",
				"surface: [permitio_other], reason", 1),
			code: exitFindings,
			want: []string{"list_things: surface permitio_other is not a resource or data source"},
		},
		{
			name: "inline operations managed as attributes",
			triage: strings.Replace(testTriage,
				listThings,
				"list_things: {status: inline, surface: [permitio_thing.color, "+
					"data.permitio_thing.key, provider.api_key]}", 1),
			code: exitClean,
		},
		{
			name: "an inline operation's attribute the surface does not have",
			triage: strings.Replace(testTriage,
				listThings,
				"list_things: {status: inline, surface: [permitio_thing.colors, "+
					"data.permitio_thing.color, provider.api_url]}", 1),
			code: exitFindings,
			want: []string{
				"list_things: surface permitio_thing.colors names an attribute permitio_thing " +
					"does not have",
				"list_things: surface data.permitio_thing.color names an attribute " +
					"data.permitio_thing does not have",
				"list_things: surface provider.api_url names an attribute provider does not have",
			},
		},
		{
			name: "a covered operation's surface is not where it is sent",
			facts: func(f *facts) {
				f.surfaces["other"] = []string{"permitio_other"}
			},
			triage: strings.Replace(testTriage,
				"create_thing: {status: covered, surface: [permitio_thing]",
				"create_thing: {status: covered, surface: [permitio_other]", 1),
			code: exitFindings,
			want: []string{"create_thing: none of its surfaces permitio_other is in a package " +
				"that sends it"},
		},
		{
			name: "the SDK rejects an enum value the spec gained",
			spec: strings.Replace(testSpec, `["red", "green"]`, `["red", "green", "blue"]`, 1),
			code: exitFindings,
			want: []string{
				"decode: *main.testThing Color=blue (at color): blue is not a valid Color",
			},
		},
		{
			name:   "a known decode failure",
			spec:   blueSpec,
			triage: knownFailures(knownBlue),
			code:   exitClean,
		},
		{
			// A request the provider builds itself has its answer decoded too, into
			// the model of its route.
			name: "a response of a request the provider builds itself is decoded",
			spec: blueSpec,
			triage: strings.Replace(testTriage, "calls: [Things.Get]",
				`calls: ["things.get (HTTP)"]`, 1),
			facts: func(f *facts) {
				f.sites[1].call, f.sites[1].sdk = "things.get (HTTP)", false
				delete(f.models, route{"POST", "/v2/things"}.key())
			},
			code: exitFindings,
			want: []string{
				"decode: *main.testThing Color=blue (at color): blue is not a valid Color",
			},
		},
		{
			name: "a response decoded into a provider type that takes every color",
			spec: blueSpec,
			facts: func(f *facts) {
				for _, r := range []route{{"POST", "/v2/things"}, {"GET", "/v2/things/{x}"}} {
					f.models[r.key()] = []reflect.Type{reflect.TypeFor[*testOpenThing]()}
				}
			},
			code: exitClean,
		},
		{
			// A call that decodes into a type that takes every color must not hide that
			// another call of the same route decodes into one that does not.
			name: "a route that two calls decode into different types is checked for each",
			spec: blueSpec,
			facts: func(f *facts) {
				for _, r := range []route{{"POST", "/v2/things"}, {"GET", "/v2/things/{x}"}} {
					f.models[r.key()] = append(f.models[r.key()], reflect.TypeFor[*testOpenThing]())
				}
			},
			code: exitFindings,
			want: []string{
				"decode: *main.testThing Color=blue (at color): blue is not a valid Color",
			},
		},
		{
			name:   "a known decode failure that no longer fails",
			triage: knownFailures(knownBlue),
			code:   exitFindings,
			want: []string{"stale: the known decode failure Color=blue of *main.testThing " +
				`no longer fails with an error containing "blue is not a valid Color"`},
		},
		{
			name: "a known decode failure of another model",
			spec: blueSpec,
			triage: knownFailures(strings.Replace(knownBlue, "*main.testThing",
				"*main.otherThing", 1)),
			code: exitFindings,
			want: []string{
				"decode: *main.testThing Color=blue (at color): blue is not a valid Color",
				"stale: the known decode failure Color=blue of *main.otherThing no longer fails",
			},
		},
		{
			name: "a known decode failure with another error",
			spec: blueSpec,
			triage: knownFailures(strings.Replace(knownBlue, "error: blue is not a valid Color",
				"error: blue is not a known Color", 1)),
			code: exitFindings,
			want: []string{
				"decode: *main.testThing Color=blue (at color): blue is not a valid Color",
				"stale: the known decode failure Color=blue of *main.testThing no longer fails " +
					`with an error containing "blue is not a known Color"`,
			},
		},
		{
			name: "a known decode failure without a variant did not run",
			spec: blueSpec,
			triage: knownFailures("{models: ['*main.testThing'], error: blue, " +
				"note: A failure of the base fixture.}"),
			code: exitDidNotRun,
			want: []string{"known decode failure 1 () needs a variant, models, an error and " +
				"a note"},
		},
		{
			name:   "a known decode failure without a note did not run",
			spec:   blueSpec,
			triage: knownFailures(strings.Replace(knownBlue, ", note: Blue is new.", "", 1)),
			code:   exitDidNotRun,
			want: []string{"known decode failure 1 (Color=blue) needs a variant, models, an " +
				"error and a note"},
		},
		{
			name:   "a known decode failure with a blank note did not run",
			spec:   blueSpec,
			triage: knownFailures(strings.Replace(knownBlue, "note: Blue is new.", `note: " "`, 1)),
			code:   exitDidNotRun,
			want:   []string{"known decode failure 1 (Color=blue) needs a variant"},
		},
		{
			name: "a known decode failure without models did not run",
			spec: blueSpec,
			triage: knownFailures(strings.Replace(knownBlue, "models: ['*main.testThing'], ",
				"", 1)),
			code: exitDidNotRun,
			want: []string{"known decode failure 1 (Color=blue) needs a variant"},
		},
		{
			name: "a known decode failure with a blank model did not run",
			spec: blueSpec,
			triage: knownFailures(strings.Replace(knownBlue, "'*main.testThing'",
				"'*main.testThing', ''", 1)),
			code: exitDidNotRun,
			want: []string{"known decode failure 1 (Color=blue) needs a variant"},
		},
		{
			name: "a known decode failure without an error did not run",
			spec: blueSpec,
			triage: knownFailures(strings.Replace(knownBlue, "error: blue is not a valid Color, ",
				"", 1)),
			code: exitDidNotRun,
			want: []string{"known decode failure 1 (Color=blue) needs a variant"},
		},
		{
			name:   "a known decode failure listed twice did not run",
			spec:   blueSpec,
			triage: knownFailures(knownBlue, knownBlue),
			code:   exitDidNotRun,
			want: []string{"the known decode failure Color=blue of *main.testThing is " +
				"listed twice"},
		},
		{
			name: "a model listed twice in a known decode failure did not run",
			spec: blueSpec,
			triage: knownFailures(strings.Replace(knownBlue, "'*main.testThing'",
				"'*main.testThing', '*main.testThing'", 1)),
			code: exitDidNotRun,
			want: []string{"the known decode failure Color=blue of *main.testThing is " +
				"listed twice"},
		},
		{
			name: "the problems of the walk are findings",
			facts: func(f *facts) {
				f.problems = []string{"x.go:1:1: mockpermit has no route for x.y (HTTP)"}
			},
			code: exitFindings, want: []string{"mockpermit has no route for x.y (HTTP)"},
		},
		{
			name: "a truncated spec did not run",
			spec: testSpec[:len(testSpec)/2],
			code: exitDidNotRun, want: []string{"the spec is not JSON"},
		},
		{
			name: "a spec with too few operations did not run",
			code: exitDidNotRun, want: []string{"the spec has 6 operations, expected at least 7"},
		},
		{
			name:   "an unknown key in the triage file did not run",
			triage: testTriage + "  old_op2: {status: excluded, reasons: deprecated}\n",
			code:   exitDidNotRun, want: []string{"field reasons not found"},
		},
		{
			name:   "an operation triaged twice did not run",
			triage: testTriage + "  old_op: {status: excluded, reason: deprecated}\n",
			code:   exitDidNotRun, want: []string{`mapping key "old_op" already defined`},
		},
		{
			name:  "too few resources did not run",
			facts: func(f *facts) { f.resources = 0 },
			code:  exitDidNotRun, want: []string{"found 0 resources, expected at least 1"},
		},
		{
			name:  "too few data sources did not run",
			facts: func(f *facts) { f.dataSources = 0 },
			code:  exitDidNotRun, want: []string{"found 0 data sources, expected at least 1"},
		},
		{
			name:  "too few SDK call sites did not run",
			facts: func(f *facts) { f.sites = f.sites[2:] },
			code:  exitDidNotRun,
			want:  []string{"found 0 SDK call sites in the provider, expected at least 1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, triage := tt.spec, tt.triage
			if spec == "" {
				spec = testSpec
			}
			if triage == "" {
				triage = testTriage
			}
			f := testFacts()
			if tt.facts != nil {
				tt.facts(&f)
			}
			least := testMinimums
			if strings.HasPrefix(tt.name, "a spec with too few operations") {
				least.operations = 7
			}
			gather := func() (facts, error) { return f, nil }
			r := check(options{dir: writeCoverage(t, spec, triage)}, gather, least)
			wantResult(t, r, tt.code, tt.want...)
		})
	}
}

// arrayAnyOfSpec has one covered operation whose response is an anyOf of two arrays
// of different item types and a paginated object, as list_role_assignments is.
// Neither array decodes into the single item model, so each is a decode failure of
// its own.
const arrayAnyOfSpec = `{
  "openapi": "3.1.0",
  "info": {"title": "Test API", "version": "1"},
  "paths": {"/v2/items": {"get": {"operationId": "list_items", "tags": ["Items"],
    "responses": {"200": {"content": {"application/json": {"schema": {"anyOf": [
      {"type": "array", "items": {"$ref": "#/components/schemas/ItemRead"}},
      {"$ref": "#/components/schemas/ItemPage"},
      {"type": "array", "items": {"$ref": "#/components/schemas/ItemDetailedRead"}}
    ]}}}}}}}},
  "components": {"schemas": {
    "ItemRead": {"type": "object", "properties": {"key": {"type": "string"}}},
    "ItemDetailedRead": {"type": "object", "properties": {"name": {"type": "string"}}},
    "ItemPage": {"type": "object", "properties": {"count": {"type": "integer"}}}
  }}
}`

// listItem is a single item; an array of items does not decode into it, as a bare
// array does not decode into the SDK's item model.
type listItem struct {
	Key string `json:"key"`
}

// TestCheckDecodingKnownArrayFailures proves that two array alternatives of one anyOf
// get labels of their own by item type, so each real failure has its own entry, and
// that a known entry that no longer matches a failure is reported stale with its
// array label.
func TestCheckDecodingKnownArrayFailures(t *testing.T) {
	s, err := parseSpec([]byte(arrayAnyOfSpec))
	if err != nil {
		t.Fatal(err)
	}
	itemsRoute := route{"GET", "/v2/items"}.key()
	models := map[string][]reflect.Type{itemsRoute: {reflect.TypeFor[*listItem]()}}
	const cannotArray = "cannot unmarshal array"
	plain := knownFailure{Variant: "listItem as array of ItemRead",
		Models: []string{"*main.listItem"}, Error: cannotArray, Note: "List reads the array."}
	detailed := knownFailure{Variant: "listItem as array of ItemDetailedRead",
		Models: []string{"*main.listItem"}, Error: cannotArray,
		Note: "ListDetailed reads the detailed array."}

	t.Run("each array alternative is a failure its own entry allows", func(t *testing.T) {
		check := checkDecoding(s, []string{"list_items"}, models, []knownFailure{plain, detailed})
		var labels []string
		for _, failure := range check.failures {
			labels = append(labels, failure.result.label)
		}
		slices.Sort(labels)
		want := []string{"listItem as array of ItemDetailedRead", "listItem as array of ItemRead"}
		if !slices.Equal(labels, want) {
			t.Errorf("failure labels = %q, want one per item type %q", labels, want)
		}
		if len(check.findings) > 0 {
			t.Errorf("findings = %q, want none; both array failures are allowed", check.findings)
		}
	})

	t.Run("an allowed array entry that no longer fails is stale", func(t *testing.T) {
		gone := knownFailure{Variant: "listItem as array of ItemGoneRead",
			Models: []string{"*main.listItem"}, Error: cannotArray, Note: "No longer in the spec."}
		check := checkDecoding(s, []string{"list_items"}, models,
			[]knownFailure{plain, detailed, gone})
		want := "stale: the known decode failure listItem as array of ItemGoneRead of " +
			"*main.listItem no longer fails"
		if !slices.ContainsFunc(check.findings, func(f string) bool {
			return strings.Contains(f, want)
		}) {
			t.Errorf("findings = %q, want a stale one containing %q", check.findings, want)
		}
	})
}

func TestCheckDidNotRunOnItsInputs(t *testing.T) {
	t.Run("the spec is not the one the lock pins", func(t *testing.T) {
		dir := writeCoverage(t, testSpec, testTriage)
		changed := []byte(testSpec + " ")
		if err := os.WriteFile(filepath.Join(dir, specFile), changed, 0o600); err != nil {
			t.Fatal(err)
		}
		wantResult(t, runCheck(t, dir, testFacts(), ""), exitDidNotRun,
			"but the lock file pins", "apicoverage -update-lock")
	})
	t.Run("the spec is pinned but not in the vendored form", func(t *testing.T) {
		dir := writeCoverage(t, testSpec, testTriage)
		lock := fmt.Sprintf(`{"url": "https://example.com/openapi.json", "sha256": %q, `+
			`"fetched_at": "2026-01-01T00:00:00Z"}`, sha256Hex([]byte(testSpec)))
		for name, content := range map[string]string{specFile: testSpec, lockName: lock} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		wantResult(t, runCheck(t, dir, testFacts(), ""), exitDidNotRun,
			"is not in the form apicoverage -update-lock vendors")
	})
	for field, lock := range map[string]string{
		"url":        `{"sha256": %q, "fetched_at": "2026-01-01T00:00:00Z"}`,
		"fetched_at": `{"url": "https://example.com/openapi.json", "sha256": %q}`,
	} {
		t.Run("the lock has no "+field, func(t *testing.T) {
			dir := writeCoverage(t, testSpec, testTriage)
			data := fmt.Sprintf(lock, sha256Hex([]byte(testSpec)))
			if err := os.WriteFile(filepath.Join(dir, lockName), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			wantResult(t, runCheck(t, dir, testFacts(), ""), exitDidNotRun,
				"the lock file needs url, sha256 and fetched_at")
		})
	}
	t.Run("the walk failed", func(t *testing.T) {
		gather := func() (facts, error) { return facts{}, errors.New("loading failed") }
		r := check(options{dir: writeCoverage(t, testSpec, testTriage)}, gather,
			testMinimums)
		wantResult(t, r, exitDidNotRun, "loading failed")
	})
	t.Run("a live spec that is truncated", func(t *testing.T) {
		live := filepath.Join(t.TempDir(), "live.json")
		if err := os.WriteFile(live, []byte(testSpec[:100]), 0o600); err != nil {
			t.Fatal(err)
		}
		wantResult(t, runCheck(t, writeCoverage(t, testSpec, testTriage), testFacts(), live),
			exitDidNotRun, "the live spec: the spec is not JSON")
	})
}

func TestCheckLive(t *testing.T) {
	writeLive := func(t *testing.T, spec string) string {
		t.Helper()
		live := filepath.Join(t.TempDir(), "live.json")
		if err := os.WriteFile(live, []byte(spec), 0o600); err != nil {
			t.Fatal(err)
		}
		return live
	}
	dir := writeCoverage(t, testSpec, testTriage)

	t.Run("documentation changed only", func(t *testing.T) {
		live := strings.ReplaceAll(testSpec, `"a-key"`, `"another-key"`)
		live = strings.ReplaceAll(live, `"Get a thing"`, `"Read a thing"`)
		r := runCheck(t, dir, testFacts(), writeLive(t, live))
		wantResult(t, r, exitClean)
		if r.drift == nil || !r.drift.empty() {
			t.Errorf("drift = %+v, want none", r.drift)
		}
	})
	t.Run("an operation added, one changed and a schema changed", func(t *testing.T) {
		live := addOperation(newOperation("Things"))
		live = strings.Replace(live, `"deprecated": true`, `"deprecated": false`, 1)
		live = strings.Replace(live, `["red", "green"]`, `["red", "green", "blue"]`, 1)
		r := runCheck(t, dir, testFacts(), writeLive(t, live))
		wantResult(t, r, exitFindings, "drift: the live spec differs", "untriaged: put_new",
			"Color=blue")
		want := drift{
			added:          []string{"put_new (PUT /v2/new)"},
			changed:        []string{"old_op (GET /v2/old)"},
			schemasChanged: []string{"Color"},
		}
		if r.drift == nil || !reflect.DeepEqual(*r.drift, want) {
			t.Errorf("drift = %+v, want %+v", r.drift, want)
		}
	})
	t.Run("only a part other than operations and schemas changed", func(t *testing.T) {
		live := strings.Replace(testSpec, `"components": {`,
			`"components": {"securitySchemes": {"key": {"type": "http", "scheme": "bearer"}}, `, 1)
		r := runCheck(t, dir, testFacts(), writeLive(t, live))
		wantResult(t, r, exitFindings, "drift: the live spec differs")
		if r.drift == nil || !reflect.DeepEqual(*r.drift, drift{other: true}) {
			t.Errorf("drift = %+v, want other parts changed only", r.drift)
		}
	})
}

func TestTriageEntryValidate(t *testing.T) {
	tests := []struct {
		entry triageEntry
		want  []string
	}{
		{entry: triageEntry{
			Status: "covered", Surface: []string{"permitio_x"}, Calls: []string{"X.Get"},
		}},
		{entry: triageEntry{Status: "done"}, want: []string{`status "done" is not one of`}},
		{
			entry: triageEntry{Status: "covered", Reason: "not-ga"},
			want: []string{"a covered operation needs a surface",
				"calls are listed for covered operations, and only for them",
				"a covered operation takes no reason"},
		},
		{
			entry: triageEntry{Status: "excluded", Reason: "not-ga", Calls: []string{"X.Get"}},
			want:  []string{"calls are listed for covered operations, and only for them"},
		},
		{
			entry: triageEntry{Status: "inline", Surface: []string{"permitio_resource"}},
			want:  []string{"an inline operation's surface names an attribute"},
		},
		{entry: triageEntry{Status: "inline", Surface: []string{"permitio_resource.actions"}}},
		{
			entry: triageEntry{Status: "planned", Reason: "new-resource"},
			want:  []string{"a planned operation needs a note that says what is planned"},
		},
		{
			entry: triageEntry{Status: "planned", Reason: "new-resource", Note: " \n"},
			want:  []string{"a planned operation needs a note that says what is planned"},
		},
		{entry: triageEntry{Status: "planned", Reason: "new-resource", Note: "A thing resource."}},
		{
			entry: triageEntry{Status: "excluded", Reason: "because"},
			want:  []string{`reason "because" is not in the vocabulary`},
		},
		{
			entry: triageEntry{Status: "excluded", Reason: "not-planned", Note: "Later."},
			want:  []string{`reason "not-planned" is not in the vocabulary`},
		},
		{
			entry: triageEntry{Status: "excluded", Reason: "deferred"},
			want:  []string{"a deferred operation needs a note that names what would bring it in"},
		},
		{
			entry: triageEntry{Status: "excluded", Reason: "deferred", Note: " \n"},
			want:  []string{"a deferred operation needs a note that names what would bring it in"},
		},
		{entry: triageEntry{Status: "excluded", Reason: "deferred", Note: "A user asks for it."}},
		{
			entry: triageEntry{Status: "equivalent", Surface: []string{"permitio_x"},
				Reason: "deferred", Note: "A user asks for it."},
			want: []string{"reason deferred does not explain a equivalent"},
		},
	}
	for _, tt := range tests {
		got := tt.entry.validate()
		if len(got) != len(tt.want) {
			t.Errorf("%+v: problems %q, want %d matching %q", tt.entry, got, len(tt.want), tt.want)
			continue
		}
		for i, want := range tt.want {
			if !strings.Contains(got[i], want) {
				t.Errorf("%+v: problem %q does not contain %q", tt.entry, got[i], want)
			}
		}
	}
}

func TestParseTriage(t *testing.T) {
	if _, err := parseTriage([]byte(testTriage)); err != nil {
		t.Fatalf("the test triage: %v", err)
	}
	for _, tt := range []struct {
		name, triage, want string
	}{
		{name: "empty", triage: "", want: "the triage file is empty"},
		{name: "comments only", triage: "# nothing\n", want: "the triage file is empty"},
		{
			name:   "no operations",
			triage: "operations: {}\n",
			want:   "the triage file has no operations",
		},
		{
			name:   "known failures only",
			triage: "known_decode_failures: []\n",
			want:   "the triage file has no operations",
		},
		{name: "not YAML", triage: "operations: [\n", want: "reading the triage file: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseTriage([]byte(tt.triage))
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("error = %v, want one starting with %q", err, tt.want)
			}
		})
	}
}

func TestParseSpec(t *testing.T) {
	s, err := parseSpec([]byte(testSpec))
	if err != nil {
		t.Fatal(err)
	}
	var ga, active []string
	for _, op := range s.operations {
		if op.ga() {
			ga = append(ga, op.id)
		}
		if op.active() {
			active = append(active, op.id)
		}
	}
	slices.Sort(ga)
	slices.Sort(active)
	wantGA := []string{"create_thing", "delete_thing", "get_thing", "list_things", "old_op"}
	if !slices.Equal(ga, wantGA) {
		t.Errorf("GA operations = %q, want %q", ga, wantGA)
	}
	if want := slices.DeleteFunc(slices.Clone(wantGA), func(id string) bool {
		return id == "old_op"
	}); !slices.Equal(active, want) {
		t.Errorf("active operations = %q, want %q", active, want)
	}
	if got := s.byRoute[route{"GET", "/v2/things/{other_name}"}.key()]; got == nil ||
		got.id != "get_thing" {
		t.Errorf("the route with another parameter name found %v, want get_thing", got)
	}
	if want := []string{"Beta (EAP)", "Things"}; !slices.Equal(s.tags, want) {
		t.Errorf("tags = %q, want %q", s.tags, want)
	}

	for name, bad := range map[string]string{
		"not JSON":        `{"openapi": "3.1.0", "paths": {`,
		"not OpenAPI 3":   `{"swagger": "2.0", "paths": {}}`,
		"no operation ID": `{"openapi": "3.1.0", "paths": {"/a": {"get": {}}}}`,
		"an ID used twice": `{"openapi": "3.1.0", "paths": {"/a": {
			"get": {"operationId": "x"}, "put": {"operationId": "x"}}}}`,
		"one route twice": `{"openapi": "3.1.0", "paths": {
			"/a/{x}": {"get": {"operationId": "x"}}, "/a/{y}": {"get": {"operationId": "y"}}}}`,
		"a path not object": `{"openapi": "3.1.0", "paths": {"/a": []}}`,
	} {
		if _, err := parseSpec([]byte(bad)); err == nil {
			t.Errorf("%s: parseSpec succeeded, want an error", name)
		}
	}
}
