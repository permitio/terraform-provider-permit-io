package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/providerschema"
)

const (
	baseFixture        = "testdata/base.json"
	breakingFixture    = "testdata/head-breaking.json"
	nonBreakingFixture = "testdata/head-nonbreaking.json"
	providerGolden     = "../../provider/testdata/provider-schema.json"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	empty := write("empty.json", "")
	truncated := write("truncated.json", `{"resources": {"example_role": {`)
	noResources := write("no-resources.json", `{"provider": {"version": 0}, "resources": {}}`)

	// A case checks the whole output when wantOutput is set, else that it contains
	// wantContains.
	tests := []struct {
		name         string
		args         []string
		wantExit     int
		wantOutput   string
		wantContains string
	}{
		{
			name:     "breaking changes",
			args:     []string{baseFixture, breakingFixture},
			wantExit: exitBreaking,
			wantOutput: `non-breaking  resource example_role: attribute "description" added (optional)
BREAKING      resource example_role: attribute "name" changed from optional to required: ` +
				`configurations that leave it unset now fail
BREAKING      resource example_role: attribute "permissions" removed
BREAKING      resource example_role: attribute "resource" now forces replacement: ` +
				`stringplanmodifier.requiresReplaceIfModifier: If the value of this attribute ` +
				`changes, Terraform will destroy and recreate the resource.
schemadiff: 4 changes, 3 breaking
`,
		},
		{
			name:     "only non-breaking changes",
			args:     []string{baseFixture, nonBreakingFixture},
			wantExit: exitNoBreaking,
			wantOutput: `non-breaking  resource example_role: attribute "description" added (optional)
non-breaking  resource example_role: attribute "name" deprecated: Use description.
schemadiff: 2 changes, 0 breaking
`,
		},
		{
			name:       "no changes",
			args:       []string{baseFixture, baseFixture},
			wantExit:   exitNoBreaking,
			wantOutput: "schemadiff: 0 changes, 0 breaking\n",
		},
		{
			name:         "no arguments",
			args:         nil,
			wantExit:     exitDidNotRun,
			wantContains: "schemadiff: DID NOT RUN: want two arguments",
		},
		{
			name:         "one argument",
			args:         []string{baseFixture},
			wantExit:     exitDidNotRun,
			wantContains: "schemadiff: DID NOT RUN: want two arguments",
		},
		{
			name:         "missing base",
			args:         []string{filepath.Join(dir, "missing.json"), baseFixture},
			wantExit:     exitDidNotRun,
			wantContains: "schemadiff: DID NOT RUN: base: open ",
		},
		{
			name:         "empty head",
			args:         []string{baseFixture, empty},
			wantExit:     exitDidNotRun,
			wantContains: "schemadiff: DID NOT RUN: head: " + empty + ": the input is empty",
		},
		{
			name:         "empty base",
			args:         []string{empty, baseFixture},
			wantExit:     exitDidNotRun,
			wantContains: "schemadiff: DID NOT RUN: base: " + empty + ": the input is empty",
		},
		{
			name:         "truncated head",
			args:         []string{baseFixture, truncated},
			wantExit:     exitDidNotRun,
			wantContains: "schemadiff: DID NOT RUN: head: " + truncated + ": not a provider schema snapshot",
		},
		{
			name:     "head without resources",
			args:     []string{baseFixture, noResources},
			wantExit: exitDidNotRun,
			wantContains: "schemadiff: DID NOT RUN: head: " + noResources +
				": the snapshot has no resources and no data sources",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output strings.Builder
			exit := run(tt.args, &output)
			if exit != tt.wantExit {
				t.Errorf("exit = %d, want %d", exit, tt.wantExit)
			}
			switch {
			case tt.wantOutput != "" && output.String() != tt.wantOutput:
				t.Errorf("output:\n%s\nwant:\n%s", output.String(), tt.wantOutput)
			case tt.wantOutput == "" && !strings.Contains(output.String(), tt.wantContains):
				t.Errorf("output:\n%s\nwant it to contain:\n%s", output.String(), tt.wantContains)
			}
		})
	}
}

// TestRunOnProviderGolden runs the comparison on the provider's committed golden
// file, unchanged and with one attribute removed.
func TestRunOnProviderGolden(t *testing.T) {
	var output strings.Builder
	if exit := run([]string{providerGolden, providerGolden}, &output); exit != exitNoBreaking {
		t.Fatalf("golden file against itself: exit = %d, want %d; output:\n%s", exit,
			exitNoBreaking, output.String())
	}
	if output.String() != "schemadiff: 0 changes, 0 breaking\n" {
		t.Errorf("golden file against itself: output:\n%s", output.String())
	}

	data, err := os.ReadFile(providerGolden)
	if err != nil {
		t.Fatal(err)
	}
	head, err := providerschema.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := head.Resources["permitio_role"].Attributes["key"]; !ok {
		t.Fatal("the golden file has no permitio_role attribute key to remove")
	}
	delete(head.Resources["permitio_role"].Attributes, "key")
	planted, err := providerschema.Encode(head)
	if err != nil {
		t.Fatal(err)
	}
	headPath := filepath.Join(t.TempDir(), "head.json")
	if err := os.WriteFile(headPath, planted, 0o600); err != nil {
		t.Fatal(err)
	}

	output.Reset()
	if exit := run([]string{providerGolden, headPath}, &output); exit != exitBreaking {
		t.Fatalf("attribute removed: exit = %d, want %d; output:\n%s", exit, exitBreaking,
			output.String())
	}
	want := `BREAKING      resource permitio_role: attribute "key" removed
schemadiff: 1 changes, 1 breaking
`
	if output.String() != want {
		t.Errorf("attribute removed: output:\n%s\nwant:\n%s", output.String(), want)
	}
}

// TestRunOnNewFlagsOfConditionSetRules compares the provider's golden file with a
// base without is_role and is_resource of permitio_condition_set_rule, at schema
// version 0 with no state upgrader, as 1.0.x had. The state upgrader from version 0
// writes the flags, so they are not breaking; without that upgrader, they are.
func TestRunOnNewFlagsOfConditionSetRules(t *testing.T) {
	data, err := os.ReadFile(providerGolden)
	if err != nil {
		t.Fatal(err)
	}
	const typeName = "permitio_condition_set_rule"
	write := func(name string, change func(*providerschema.Schema)) string {
		snapshot, err := providerschema.Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		rule := snapshot.Resources[typeName]
		change(&rule)
		snapshot.Resources[typeName] = rule
		encoded, err := providerschema.Encode(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	base := write("base.json", func(rule *providerschema.Schema) {
		if rule.Version != 1 || !slices.Equal(rule.StateUpgraders, []int64{0}) {
			t.Fatalf("the golden file has %s at version %d with state upgraders %v, "+
				"want version 1 with an upgrader from 0", typeName, rule.Version,
				rule.StateUpgraders)
		}
		rule.Version = 0
		rule.StateUpgraders = nil
		delete(rule.Attributes, "is_resource")
		delete(rule.Attributes, "is_role")
	})
	withoutUpgrader := write("head.json", func(rule *providerschema.Schema) {
		rule.Version = 0
		rule.StateUpgraders = nil
	})

	tests := []struct {
		name     string
		head     string
		wantExit int
		want     string
	}{
		{
			name:     "state upgrader writes the flags",
			head:     providerGolden,
			wantExit: exitNoBreaking,
			want: `non-breaking  resource permitio_condition_set_rule: schema version changed ` +
				`from 0 to 1, with a state upgrader from version 0
non-breaking  resource permitio_condition_set_rule: state upgrader from version 0 added
non-breaking  resource permitio_condition_set_rule: attribute "is_resource" ` +
				`added (optional+computed) with a replacement trigger; the state upgrader ` +
				`from version 0 writes it into existing state
non-breaking  resource permitio_condition_set_rule: attribute "is_role" ` +
				`added (optional+computed) with a replacement trigger; the state upgrader ` +
				`from version 0 writes it into existing state
schemadiff: 4 changes, 0 breaking
`,
		},
		{
			name:     "no state upgrader",
			head:     withoutUpgrader,
			wantExit: exitBreaking,
			want: `BREAKING      resource permitio_condition_set_rule: attribute "is_resource" ` +
				`added (optional+computed) with a replacement trigger: existing objects, ` +
				`whose state lacks it, are replaced when it plans anything but null
BREAKING      resource permitio_condition_set_rule: attribute "is_role" ` +
				`added (optional+computed) with a replacement trigger: existing objects, ` +
				`whose state lacks it, are replaced when it plans anything but null
schemadiff: 2 changes, 2 breaking
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output strings.Builder
			if exit := run([]string{base, tt.head}, &output); exit != tt.wantExit {
				t.Errorf("exit = %d, want %d", exit, tt.wantExit)
			}
			if output.String() != tt.want {
				t.Errorf("output:\n%s\nwant:\n%s", output.String(), tt.want)
			}
		})
	}
}
