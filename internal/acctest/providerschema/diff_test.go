package providerschema

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The plan modifier entries a snapshot records for the framework's
// stringplanmodifier.RequiresReplace and UseStateForUnknown and
// objectplanmodifier.UseNonNullStateForUnknown.
const (
	requiresReplace = "stringplanmodifier.requiresReplaceIfModifier: If the value of this " +
		"attribute changes, Terraform will destroy and recreate the resource."
	useStateForUnknown = "stringplanmodifier.useStateForUnknownModifier: Once set, the value " +
		"of this attribute in state will not change."
	useNonNullStateForUnknown = "objectplanmodifier.useNonNullStateForUnknown: Once set to a " +
		"non-null value, the value of this attribute in state will not change."
)

// keepsNullFlag is the entry of a custom plan modifier that forces replacement and
// says it keeps the null of a state without the attribute.
const keepsNullFlag = "things.flagPlan: Defaults to false. Changing the value forces " +
	"replacement. " + KeepsNullForStateWithout

// baseFixture is the base snapshot every diff case starts from.
func baseFixture() Snapshot {
	return Snapshot{
		Provider: Schema{Attributes: map[string]Attribute{
			"api_key": {Type: "string", Optional: true, Sensitive: true},
		}},
		Resources: map[string]Schema{
			"example_thing": {
				Version:        1,
				Description:    "A thing.",
				StateUpgraders: []int64{0},
				Attributes: map[string]Attribute{
					"id": {Type: "string", Computed: true,
						PlanModifiers: []string{useStateForUnknown}},
					"key": {Type: "string", Required: true,
						PlanModifiers: []string{requiresReplace}},
					"name": {Type: "string", Optional: true, Description: "The name.",
						Validators: []string{"string length must be at least 1"}},
					"tags":  {Type: "set(string)", Optional: true, Computed: true},
					"level": {Type: "number", Optional: true, Default: "value defaults to 1"},
					"mode": {Type: "string", Optional: true, Computed: true,
						Default: `value defaults to "a"`, PlanModifiers: []string{requiresReplace},
						Validators: []string{`value must be one of: ["a" "b"]`}},
					"rules":     {Type: "list_nested", Optional: true},
					"rules.url": {Type: "string", Required: true},
					"steps.run": {Type: "string", Optional: true},
				},
				Blocks: map[string]Block{
					"steps": {Nesting: "list", MaxItems: 5},
					"hooks": {Nesting: "set", MinItems: 1},
				},
			},
			"example_other": {Attributes: map[string]Attribute{
				"id": {Type: "string", Computed: true},
			}},
		},
		DataSources: map[string]Schema{
			"example_thing": {Attributes: map[string]Attribute{
				"key": {Type: "string", Required: true},
			}},
		},
	}
}

// clone deep-copies a snapshot through its JSON form.
func clone(t *testing.T, snapshot Snapshot) Snapshot {
	t.Helper()
	data, err := Encode(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	return copied
}

func TestDiff(t *testing.T) {
	thing := func(s *Snapshot) Schema { return s.Resources["example_thing"] }
	setAttribute := func(s *Snapshot, path string, change func(*Attribute)) {
		a := thing(s).Attributes[path]
		change(&a)
		thing(s).Attributes[path] = a
	}
	setBlock := func(s *Snapshot, path string, change func(*Block)) {
		b := thing(s).Blocks[path]
		change(&b)
		thing(s).Blocks[path] = b
	}
	const subject = "resource example_thing: "

	tests := []struct {
		name   string
		change func(*Snapshot)
		want   []string
	}{
		{
			name:   "no change",
			change: func(*Snapshot) {},
		},
		{
			name:   "attribute removed",
			change: func(s *Snapshot) { delete(thing(s).Attributes, "name") },
			want:   []string{"BREAKING      " + subject + `attribute "name" removed`},
		},
		{
			name: "optional to required",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) { a.Optional, a.Required = false, true })
			},
			want: []string{"BREAKING      " + subject + `attribute "name" changed from ` +
				"optional to required: configurations that leave it unset now fail"},
		},
		{
			name: "RequiresReplace added",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) {
					a.PlanModifiers = []string{requiresReplace}
				})
			},
			want: []string{"BREAKING      " + subject + `attribute "name" now forces ` +
				"replacement: " + requiresReplace},
		},
		{
			name: "RequiresReplaceIf added with a description that does not say so",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) {
					a.PlanModifiers = []string{"stringplanmodifier.requiresReplaceIfModifier: " +
						"Changing it makes a new object."}
				})
			},
			want: []string{"BREAKING      " + subject + `attribute "name" now forces ` +
				"replacement: stringplanmodifier.requiresReplaceIfModifier: Changing it makes " +
				"a new object."},
		},
		{
			name: "custom plan modifier that says it replaces",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) {
					a.PlanModifiers = []string{"example.regionModifier: Terraform will " +
						"replace the resource when the region changes."}
				})
			},
			want: []string{"BREAKING      " + subject + `attribute "name" now forces ` +
				"replacement: example.regionModifier: Terraform will replace the resource " +
				"when the region changes."},
		},
		{
			name: "custom plan modifier that says it recreates",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) {
					a.PlanModifiers = []string{"example.rebuildModifier: Terraform will " +
						"destroy and recreate the resource."}
				})
			},
			want: []string{"BREAKING      " + subject + `attribute "name" now forces ` +
				"replacement: example.rebuildModifier: Terraform will destroy and recreate " +
				"the resource."},
		},
		{
			name: "custom plan modifier that does not say it replaces",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) {
					a.PlanModifiers = []string{"example.keepModifier: Keeps the prior value."}
				})
			},
			want: []string{"BREAKING      " + subject + `attribute "name" custom plan modifier ` +
				"added: example.keepModifier: Keeps the prior value."},
		},
		{
			name: "custom plan modifier without a description added to a nested object",
			change: func(s *Snapshot) {
				setAttribute(s, "rules", func(a *Attribute) {
					a.PlanModifiers = []string{"nested object: example.refuseEmpty"}
				})
			},
			want: []string{"BREAKING      " + subject + `attribute "rules" custom plan modifier ` +
				"added: nested object: example.refuseEmpty"},
		},
		{
			name: "UseStateForUnknown and UseNonNullStateForUnknown added",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) {
					a.PlanModifiers = []string{useStateForUnknown}
				})
				setAttribute(s, "rules", func(a *Attribute) {
					a.PlanModifiers = []string{"nested object: " + useNonNullStateForUnknown}
				})
			},
			want: []string{
				"non-breaking  " + subject + `attribute "name" plan modifier added: ` +
					useStateForUnknown,
				"non-breaking  " + subject + `attribute "rules" plan modifier added: ` +
					"nested object: " + useNonNullStateForUnknown,
			},
		},
		{
			name: "custom plan modifier named like a framework one",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) {
					a.PlanModifiers = []string{"example.useStateForUnknownModifier",
						"stringplanmodifier.keepModifier"}
				})
			},
			want: []string{
				"BREAKING      " + subject + `attribute "name" custom plan modifier added: ` +
					"example.useStateForUnknownModifier",
				"BREAKING      " + subject + `attribute "name" custom plan modifier added: ` +
					"stringplanmodifier.keepModifier",
			},
		},
		{
			name: "block RequiresReplace added",
			change: func(s *Snapshot) {
				setBlock(s, "steps", func(b *Block) { b.PlanModifiers = []string{requiresReplace} })
			},
			want: []string{"BREAKING      " + subject + `block "steps" now forces ` +
				"replacement: " + requiresReplace},
		},
		{
			name: "optional attribute added",
			change: func(s *Snapshot) {
				thing(s).Attributes["color"] = Attribute{Type: "string", Optional: true}
			},
			want: []string{"non-breaking  " + subject + `attribute "color" added (optional)`},
		},
		{
			name: "optional attribute added with a default",
			change: func(s *Snapshot) {
				thing(s).Attributes["color"] = Attribute{Type: "string", Optional: true,
					Computed: true, Default: `value defaults to "red"`}
			},
			want: []string{"non-breaking  " + subject + `attribute "color" added ` +
				"(optional+computed)"},
		},
		{
			name: "optional attribute added with a default and a replacement trigger",
			change: func(s *Snapshot) {
				thing(s).Attributes["color"] = Attribute{Type: "string", Optional: true,
					Computed: true, Default: `value defaults to "red"`,
					PlanModifiers: []string{requiresReplace}}
			},
			want: []string{"BREAKING      " + subject + `attribute "color" added ` +
				"(optional+computed) with a default and a replacement trigger: existing " +
				"objects are replaced"},
		},
		{
			name: "optional attribute added with a replacement trigger and no default",
			change: func(s *Snapshot) {
				thing(s).Attributes["color"] = Attribute{Type: "string", Optional: true,
					PlanModifiers: []string{requiresReplace}}
			},
			want: []string{"non-breaking  " + subject + `attribute "color" added (optional)`},
		},
		{
			name: "computed attribute added with a replacement trigger",
			change: func(s *Snapshot) {
				thing(s).Attributes["region"] = Attribute{Type: "string", Computed: true,
					PlanModifiers: []string{requiresReplace}}
			},
			want: []string{"BREAKING      " + subject + `attribute "region" added ` +
				"(computed) with a replacement trigger: existing objects, whose state " +
				"lacks it, are replaced when it plans anything but null"},
		},
		{
			name: "optional+computed attribute added with a custom modifier that replaces",
			change: func(s *Snapshot) {
				thing(s).Attributes["flag"] = Attribute{Type: "bool", Optional: true,
					Computed: true, PlanModifiers: []string{"things.flagPlan: Defaults to " +
						"false. Changing the value forces replacement."}}
			},
			want: []string{"BREAKING      " + subject + `attribute "flag" added ` +
				"(optional+computed) with a replacement trigger: existing objects, whose " +
				"state lacks it, are replaced when it plans anything but null"},
		},
		{
			name: "optional+computed attribute added whose modifier keeps a state's null",
			change: func(s *Snapshot) {
				thing(s).Attributes["flag"] = Attribute{Type: "bool", Optional: true,
					Computed: true, PlanModifiers: []string{keepsNullFlag}}
			},
			want: []string{"non-breaking  " + subject + `attribute "flag" added ` +
				"(optional+computed); a state without it plans no change while the " +
				"configuration leaves it out"},
		},
		{
			name: "computed attribute added whose modifier keeps a state's null, with RequiresReplace",
			change: func(s *Snapshot) {
				thing(s).Attributes["flag"] = Attribute{Type: "bool", Optional: true,
					Computed: true, PlanModifiers: []string{keepsNullFlag, requiresReplace}}
			},
			want: []string{"BREAKING      " + subject + `attribute "flag" added ` +
				"(optional+computed) with a replacement trigger: existing objects, whose " +
				"state lacks it, are replaced when it plans anything but null"},
		},
		{
			name: "attribute added whose modifier keeps a state's null, with a default",
			change: func(s *Snapshot) {
				thing(s).Attributes["flag"] = Attribute{Type: "bool", Optional: true,
					Computed: true, Default: "value defaults to false",
					PlanModifiers: []string{keepsNullFlag}}
			},
			want: []string{"BREAKING      " + subject + `attribute "flag" added ` +
				"(optional+computed) with a default and a replacement trigger: existing " +
				"objects are replaced"},
		},
		{
			name: "computed attribute added with UseStateForUnknown",
			change: func(s *Snapshot) {
				thing(s).Attributes["created_at"] = Attribute{Type: "string", Computed: true,
					PlanModifiers: []string{useStateForUnknown}}
			},
			want: []string{"non-breaking  " + subject + `attribute "created_at" added (computed)`},
		},
		{
			name: "optional attribute added with a custom plan modifier",
			change: func(s *Snapshot) {
				thing(s).Attributes["color"] = Attribute{Type: "string", Optional: true,
					PlanModifiers: []string{requiresReplace,
						"things.lowerCase: Plans the value in lower case."}}
			},
			want: []string{"BREAKING      " + subject + `attribute "color" added ` +
				"(optional) with a custom plan modifier, which may fail the plan or replace " +
				"existing objects: things.lowerCase: Plans the value in lower case."},
		},
		{
			name: "optional attribute added with a custom modifier that says it replaces",
			change: func(s *Snapshot) {
				thing(s).Attributes["color"] = Attribute{Type: "string", Optional: true,
					PlanModifiers: []string{"things.replaceOnChange: Replaces the object."}}
			},
			want: []string{"BREAKING      " + subject + `attribute "color" added ` +
				"(optional) with a custom plan modifier, which may fail the plan or replace " +
				"existing objects: things.replaceOnChange: Replaces the object."},
		},
		{
			name: "computed attribute added",
			change: func(s *Snapshot) {
				thing(s).Attributes["created_at"] = Attribute{Type: "string", Computed: true}
			},
			want: []string{"non-breaking  " + subject + `attribute "created_at" added (computed)`},
		},
		{
			name: "required attribute added",
			change: func(s *Snapshot) {
				thing(s).Attributes["owner"] = Attribute{Type: "string", Required: true}
			},
			want: []string{"BREAKING      " + subject + `new required attribute "owner"`},
		},
		{
			name: "required attribute added inside an existing nested attribute",
			change: func(s *Snapshot) {
				thing(s).Attributes["rules.method"] = Attribute{Type: "string", Required: true}
			},
			want: []string{"BREAKING      " + subject + `new required attribute "rules.method"`},
		},
		{
			name: "nested attribute removed with its children",
			change: func(s *Snapshot) {
				delete(thing(s).Attributes, "rules")
				delete(thing(s).Attributes, "rules.url")
			},
			want: []string{"BREAKING      " + subject + `attribute "rules" removed`},
		},
		{
			name: "optional nested attribute added with a required child",
			change: func(s *Snapshot) {
				thing(s).Attributes["auth"] = Attribute{Type: "single_nested", Optional: true}
				thing(s).Attributes["auth.token"] = Attribute{Type: "string", Required: true}
			},
			want: []string{"non-breaking  " + subject + `attribute "auth" added (optional)`},
		},
		{
			name: "type changed",
			change: func(s *Snapshot) {
				setAttribute(s, "tags", func(a *Attribute) { a.Type = "list(string)" })
			},
			want: []string{"BREAKING      " + subject + `attribute "tags" type changed from ` +
				"set(string) to list(string)"},
		},
		{
			name: "computed lost",
			change: func(s *Snapshot) {
				setAttribute(s, "tags", func(a *Attribute) { a.Computed = false })
			},
			want: []string{"BREAKING      " + subject + `attribute "tags" changed from ` +
				"optional+computed to optional: it is no longer computed, so configurations " +
				"that leave it unset get null"},
		},
		{
			name: "no longer settable",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) { a.Optional, a.Computed = false, true })
			},
			want: []string{"BREAKING      " + subject + `attribute "name" changed from ` +
				"optional to computed: configurations that set it now fail"},
		},
		{
			name: "required made computed",
			change: func(s *Snapshot) {
				setAttribute(s, "key", func(a *Attribute) { a.Required, a.Computed = false, true })
			},
			want: []string{"BREAKING      " + subject + `attribute "key" changed from ` +
				"required to computed: configurations that set it now fail"},
		},
		{
			name: "computed made settable",
			change: func(s *Snapshot) {
				setAttribute(s, "id", func(a *Attribute) { a.Optional = true })
			},
			want: []string{"non-breaking  " + subject + `attribute "id" changed from ` +
				"computed to optional+computed"},
		},
		{
			name: "required made optional",
			change: func(s *Snapshot) {
				setAttribute(s, "key", func(a *Attribute) { a.Required, a.Optional = false, true })
			},
			want: []string{"non-breaking  " + subject + `attribute "key" changed from ` +
				"required to optional"},
		},
		{
			name: "sensitive flipped",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) { a.Sensitive = true })
			},
			want: []string{"BREAKING      " + subject + `attribute "name" sensitive changed ` +
				"from false to true"},
		},
		{
			name: "write-only flipped",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) { a.WriteOnly = true })
			},
			want: []string{"BREAKING      " + subject + `attribute "name" write-only changed ` +
				"from false to true"},
		},
		{
			name: "attribute deprecated",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) { a.DeprecationMessage = "Use key." })
			},
			want: []string{"non-breaking  " + subject + `attribute "name" deprecated: Use key.`},
		},
		{
			name: "description and default changed",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) { a.Description = "The display name." })
				setAttribute(s, "level", func(a *Attribute) { a.Default = "" })
			},
			want: []string{
				"non-breaking  " + subject + `attribute "level" default changed from ` +
					`"value defaults to 1" to none`,
				"non-breaking  " + subject + `attribute "name" description changed`,
			},
		},
		{
			name: "default changed on an attribute that forces replacement",
			change: func(s *Snapshot) {
				setAttribute(s, "mode", func(a *Attribute) { a.Default = `value defaults to "b"` })
			},
			want: []string{"BREAKING      " + subject + `attribute "mode" default changed ` +
				`from "value defaults to \"a\"" to "value defaults to \"b\"": it forces ` +
				"replacement, so existing objects that leave it unset are replaced"},
		},
		{
			name: "default removed with the replacement trigger",
			change: func(s *Snapshot) {
				setAttribute(s, "mode", func(a *Attribute) { a.Default, a.PlanModifiers = "", nil })
			},
			want: []string{
				"non-breaking  " + subject + `attribute "mode" default changed from ` +
					`"value defaults to \"a\"" to none`,
				"non-breaking  " + subject + `attribute "mode" plan modifier removed: ` +
					requiresReplace,
			},
		},
		{
			name: "RequiresReplace replaced by UseStateForUnknown",
			change: func(s *Snapshot) {
				setAttribute(s, "key", func(a *Attribute) {
					a.PlanModifiers = []string{useStateForUnknown}
				})
			},
			want: []string{
				"non-breaking  " + subject + `attribute "key" plan modifier added: ` +
					useStateForUnknown,
				"non-breaking  " + subject + `attribute "key" plan modifier removed: ` +
					requiresReplace,
			},
		},
		{
			name: "validator added",
			change: func(s *Snapshot) {
				setAttribute(s, "key", func(a *Attribute) {
					a.Validators = []string{"value must be the key of a thing, not its ID"}
				})
			},
			want: []string{"BREAKING      " + subject + `attribute "key" validator added: value ` +
				"must be the key of a thing, not its ID"},
		},
		{
			name: "validator replaced",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) {
					a.Validators = []string{"string length must be at most 10"}
				})
			},
			want: []string{
				"BREAKING      " + subject + `attribute "name" validator added: string ` +
					"length must be at most 10",
				"non-breaking  " + subject + `attribute "name" validator removed: string ` +
					"length must be at least 1",
			},
		},
		{
			name: "one-of validator widened",
			change: func(s *Snapshot) {
				setAttribute(s, "mode", func(a *Attribute) {
					a.Validators = []string{`value must be one of: ["a" "b" "c"]`}
				})
			},
			want: []string{"non-breaking  " + subject + `attribute "mode" validator widened ` +
				`from: value must be one of: ["a" "b"] to: value must be one of: ["a" "b" "c"]`},
		},
		{
			name: "one-of validator narrowed",
			change: func(s *Snapshot) {
				setAttribute(s, "mode", func(a *Attribute) {
					a.Validators = []string{`value must be one of: ["a"]`}
				})
			},
			want: []string{
				"BREAKING      " + subject + `attribute "mode" validator added: value must ` +
					`be one of: ["a"]`,
				"non-breaking  " + subject + `attribute "mode" validator removed: value ` +
					`must be one of: ["a" "b"]`,
			},
		},
		{
			name: "one-of validator replaced by one that says something else",
			change: func(s *Snapshot) {
				setAttribute(s, "mode", func(a *Attribute) {
					a.Validators = []string{`value must not be one of: ["a" "b" "c"]`}
				})
			},
			want: []string{
				"BREAKING      " + subject + `attribute "mode" validator added: value must ` +
					`not be one of: ["a" "b" "c"]`,
				"non-breaking  " + subject + `attribute "mode" validator removed: value ` +
					`must be one of: ["a" "b"]`,
			},
		},
		{
			name: "block validator added",
			change: func(s *Snapshot) {
				setBlock(s, "steps", func(b *Block) {
					b.Validators = []string{"list must contain at least 1 elements"}
				})
			},
			want: []string{"BREAKING      " + subject + `block "steps" validator added: list ` +
				"must contain at least 1 elements"},
		},
		{
			name: "custom types added, changed and removed",
			change: func(s *Snapshot) {
				setAttribute(s, "name", func(a *Attribute) { a.CustomType = "jsontypes.NormalizedType" })
				setAttribute(s, "rules", func(a *Attribute) {
					a.CustomType = "nested object: example.ruleType"
				})
				setBlock(s, "steps", func(b *Block) { b.CustomType = "example.stepsType" })
			},
			want: []string{
				"BREAKING      " + subject + `attribute "name" custom type changed from none ` +
					`to "jsontypes.NormalizedType"`,
				"BREAKING      " + subject + `attribute "rules" custom type changed from none ` +
					`to "nested object: example.ruleType"`,
				"BREAKING      " + subject + `block "steps" custom type changed from none to ` +
					`"example.stepsType"`,
			},
		},
		{
			name: "block removed with its attributes",
			change: func(s *Snapshot) {
				delete(thing(s).Blocks, "steps")
				delete(thing(s).Attributes, "steps.run")
			},
			want: []string{"BREAKING      " + subject + `block "steps" removed`},
		},
		{
			name: "blocks added",
			change: func(s *Snapshot) {
				thing(s).Blocks["timeouts"] = Block{Nesting: "single"}
				thing(s).Blocks["target"] = Block{Nesting: "list", MinItems: 1}
				thing(s).Attributes["target.url"] = Attribute{Type: "string", Required: true}
			},
			want: []string{
				"BREAKING      " + subject + `new required block "target" (min_items 1)`,
				"non-breaking  " + subject + `block "timeouts" added`,
			},
		},
		{
			name: "block nesting changed and max_items tightened",
			change: func(s *Snapshot) {
				setBlock(s, "steps", func(b *Block) { b.Nesting, b.MaxItems = "set", 2 })
			},
			want: []string{
				"BREAKING      " + subject + `block "steps" nesting changed from list to set`,
				"BREAKING      " + subject + `block "steps" max_items changed from 5 to 2`,
			},
		},
		{
			name: "block limits relaxed",
			change: func(s *Snapshot) {
				setBlock(s, "steps", func(b *Block) { b.MaxItems = 0 })
			},
			want: []string{"non-breaking  " + subject + `block "steps" max_items changed ` +
				"from 5 to unlimited"},
		},
		{
			name: "block min_items raised",
			change: func(s *Snapshot) {
				setBlock(s, "steps", func(b *Block) { b.MinItems = 1 })
			},
			want: []string{"BREAKING      " + subject + `block "steps" min_items changed ` +
				"from 0 to 1"},
		},
		{
			name: "block min_items lowered",
			change: func(s *Snapshot) {
				setBlock(s, "hooks", func(b *Block) { b.MinItems = 0 })
			},
			want: []string{"non-breaking  " + subject + `block "hooks" min_items changed ` +
				"from 1 to 0"},
		},
		{
			name: "block max_items limited",
			change: func(s *Snapshot) {
				setBlock(s, "hooks", func(b *Block) { b.MaxItems = 3 })
			},
			want: []string{"BREAKING      " + subject + `block "hooks" max_items changed ` +
				"from unlimited to 3"},
		},
		{
			name: "resource removed, data source added, provider attribute added",
			change: func(s *Snapshot) {
				delete(s.Resources, "example_other")
				s.DataSources["example_other"] = Schema{Attributes: map[string]Attribute{
					"id": {Type: "string", Required: true},
				}}
				s.Provider.Attributes["timeout"] = Attribute{Type: "number", Optional: true}
			},
			want: []string{
				`non-breaking  provider: attribute "timeout" added (optional)`,
				"BREAKING      resource example_other: removed",
				"non-breaking  data source example_other: added",
			},
		},
		{
			name: "resource deprecated and versioned",
			change: func(s *Snapshot) {
				other := s.Resources["example_other"]
				other.DeprecationMessage = "Use example_thing."
				other.Version = 1
				s.Resources["example_other"] = other
			},
			want: []string{
				"BREAKING      resource example_other: schema version changed from 0 to 1 " +
					"with no state upgrader from version 0: existing state fails to upgrade",
				"non-breaking  resource example_other: deprecated: Use example_thing.",
			},
		},
		{
			name: "schema version raised with a state upgrader from the base version",
			change: func(s *Snapshot) {
				other := s.Resources["example_other"]
				other.Version = 1
				other.StateUpgraders = []int64{0}
				s.Resources["example_other"] = other
			},
			want: []string{
				"non-breaking  resource example_other: schema version changed from 0 to 1, " +
					"with a state upgrader from version 0",
				"non-breaking  resource example_other: state upgrader from version 0 added",
			},
		},
		{
			name: "schema version raised with a state upgrader from another version only",
			change: func(s *Snapshot) {
				thing := s.Resources["example_thing"]
				thing.Version = 2
				s.Resources["example_thing"] = thing
			},
			want: []string{"BREAKING      " + subject + "schema version changed from 1 to 2 " +
				"with no state upgrader from version 1: existing state fails to upgrade"},
		},
		{
			name: "schema version lowered",
			change: func(s *Snapshot) {
				thing := s.Resources["example_thing"]
				thing.Version = 0
				s.Resources["example_thing"] = thing
			},
			want: []string{"BREAKING      " + subject + "schema version changed from 1 to 0: " +
				"Terraform refuses state written at a higher version"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := baseFixture()
			head := clone(t, base)
			tt.change(&head)
			var got []string
			for _, change := range Diff(base, head) {
				got = append(got, change.String())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Diff() =\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"),
					strings.Join(tt.want, "\n\t"))
			}
		})
	}
}

// TestDiffReportsEveryField changes each field of an attribute, a block and a
// schema in turn and checks that Diff reports it, so that a field added to the
// snapshot format cannot change without showing up in the diff.
func TestDiffReportsEveryField(t *testing.T) {
	base := baseFixture()
	checked := 0
	name := base.Resources["example_thing"].Attributes["name"]
	for field, attribute := range oneFieldChanged(t, name) {
		head := clone(t, base)
		head.Resources["example_thing"].Attributes["name"] = attribute
		if len(Diff(base, head)) == 0 {
			t.Errorf("a change to Attribute.%s is not reported", field)
		}
		checked++
	}
	for field, block := range oneFieldChanged(t, base.Resources["example_thing"].Blocks["steps"]) {
		head := clone(t, base)
		head.Resources["example_thing"].Blocks["steps"] = block
		if len(Diff(base, head)) == 0 {
			t.Errorf("a change to Block.%s is not reported", field)
		}
		checked++
	}
	for field, schema := range oneFieldChanged(t, base.Resources["example_other"]) {
		head := clone(t, base)
		head.Resources["example_other"] = schema
		if len(Diff(base, head)) == 0 {
			t.Errorf("a change to Schema.%s is not reported", field)
		}
		checked++
	}
	if want := 12 + 8 + 9; checked != want {
		t.Fatalf("checked %d fields, want %d; update the count when the format changes",
			checked, want)
	}
}

// oneFieldChanged returns copies of value keyed by field name, each with that one
// field changed. Map fields, which hold nested attributes and blocks, are left to
// the add and remove cases of TestDiff.
func oneFieldChanged[T any](t *testing.T, value T) map[string]T {
	t.Helper()
	variants := map[string]T{}
	fields := reflect.TypeFor[T]()
	for i := range fields.NumField() {
		changed := value
		field := reflect.ValueOf(&changed).Elem().Field(i)
		switch field.Kind() {
		case reflect.Map:
			continue
		case reflect.String:
			field.SetString(field.String() + " changed")
		case reflect.Bool:
			field.SetBool(!field.Bool())
		case reflect.Int64:
			field.SetInt(field.Int() + 1)
		case reflect.Slice:
			element := reflect.New(field.Type().Elem()).Elem()
			switch element.Kind() {
			case reflect.String:
				element.SetString("changed")
			case reflect.Int64:
				element.SetInt(7)
			default:
				t.Fatalf("%s.%s is a slice of %s, which this test cannot change",
					fields.Name(), fields.Field(i).Name, element.Kind())
			}
			field.Set(reflect.Append(field, element))
		default:
			t.Fatalf("%s.%s has kind %s, which this test cannot change", fields.Name(),
				fields.Field(i).Name, field.Kind())
		}
		variants[fields.Field(i).Name] = changed
	}
	return variants
}

// TestDiffNoneOfValidatorGrown checks that a none-of validator that lists one
// more value, and so rejects more configurations, is reported as BREAKING rather
// than as a widened validator.
func TestDiffNoneOfValidatorGrown(t *testing.T) {
	base := baseFixture()
	thing := base.Resources["example_thing"]
	thing.Attributes["path"] = Attribute{Type: "string", Optional: true,
		Validators: []string{`value must be none of: ["." ".."]`}}
	head := clone(t, base)
	head.Resources["example_thing"].Attributes["path"] = Attribute{Type: "string",
		Optional: true, Validators: []string{`value must be none of: ["." ".." "/"]`}}

	var got []string
	for _, change := range Diff(base, head) {
		got = append(got, change.String())
	}
	const subject = "resource example_thing: "
	want := []string{
		"BREAKING      " + subject + `attribute "path" validator added: value must ` +
			`be none of: ["." ".." "/"]`,
		"non-breaking  " + subject + `attribute "path" validator removed: value ` +
			`must be none of: ["." ".."]`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("Diff() =\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"),
			strings.Join(want, "\n\t"))
	}
}

// TestWidens checks which validator descriptions widens takes for a one-of
// validator that accepts every value of the base's: only the same text before the
// list, and a list that holds every value of the base's list.
func TestWidens(t *testing.T) {
	const base = `value must be one of: ["a" "b"]`
	tests := []struct {
		name, base, head string
		want             bool
	}{
		{"a value added", base, `value must be one of: ["a" "b" "c"]`, true},
		{"the same values in another order", base, `value must be one of: ["b" "a"]`, true},
		{"a value removed", base, `value must be one of: ["a" "c"]`, false},
		{"other text before the list", base, `name must be one of: ["a" "b" "c"]`, false},
		{"the base lists nothing", "value must not be empty", `value must be one of: ["a"]`,
			false},
		{"the head lists nothing", base, "value must not be empty", false},
		{"a base list without brackets", `value must be one of: "a"`,
			`value must be one of: ["a"]`, false},
		{"a head list without its end", base, `value must be one of: ["a" "b" "c"`, false},
		{"a head list with an unquoted value", base, `value must be one of: ["a" "b" c]`,
			false},
		{"empty lists", `value must be one of: []`, `value must be one of: []`, true},
		{"a value added to a none-of list", `value must be none of: ["a" "b"]`,
			`value must be none of: ["a" "b" "c"]`, false},
		{"a value added to a must-not-be-one-of list", `value must not be one of: ["a" "b"]`,
			`value must not be one of: ["a" "b" "c"]`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := widens(tt.base, tt.head); got != tt.want {
				t.Errorf("widens(%q, %q) = %v, want %v", tt.base, tt.head, got, tt.want)
			}
		})
	}
}

// TestDiffValidatorsWithoutGoTypes compares head validators, recorded with their Go
// type, with a base snapshot written before validators had one, as the snapshot
// of the base branch is when the recording changes. baseFixture's validators have
// no Go type.
func TestDiffValidatorsWithoutGoTypes(t *testing.T) {
	const subject = "resource example_thing: "
	tests := []struct {
		name       string
		path       string
		base, head []string
		want       []string
	}{
		{
			name: "the same validator",
			path: "name",
			base: []string{"string length must be at least 1"},
			head: []string{"stringvalidator.lengthAtLeastValidator: string length must be " +
				"at least 1"},
		},
		{
			name: "the same validator, with dots in its description",
			path: "name",
			base: []string{"must be an SSH URL, such as git@github.com:acme/policies.git"},
			head: []string{"common.sshURL: must be an SSH URL, such as " +
				"git@github.com:acme/policies.git"},
		},
		{
			name: "the same validator, with a word and a colon before its description",
			path: "name",
			base: []string{"Note: names must be unique"},
			head: []string{"common.unique: Note: names must be unique"},
		},
		{
			name: "the same nested object validator",
			path: "rules",
			base: []string{"nested object: value must be a JSON object"},
			head: []string{"nested object: common.jsonObject: value must be a JSON object"},
		},
		{
			name: "a one-of validator widened",
			path: "mode",
			base: []string{`value must be one of: ["a" "b"]`},
			head: []string{`stringvalidator.oneOfValidator: value must be one of: ["a" "b" "c"]`},
			want: []string{"non-breaking  " + subject + `attribute "mode" validator widened ` +
				`from: value must be one of: ["a" "b"] to: value must be one of: ["a" "b" "c"]`},
		},
		{
			name: "a one-of validator narrowed",
			path: "mode",
			base: []string{`value must be one of: ["a" "b"]`},
			head: []string{`stringvalidator.oneOfValidator: value must be one of: ["a"]`},
			want: []string{
				"BREAKING      " + subject + `attribute "mode" validator added: value must ` +
					`be one of: ["a"]`,
				"non-breaking  " + subject + `attribute "mode" validator removed: value ` +
					`must be one of: ["a" "b"]`,
			},
		},
		{
			name: "a validator added where the base has none",
			path: "tags",
			head: []string{"setvalidator.sizeAtLeastValidator: set must contain at least 1 " +
				"elements"},
			want: []string{"BREAKING      " + subject + `attribute "tags" validator added: ` +
				"setvalidator.sizeAtLeastValidator: set must contain at least 1 elements"},
		},
		{
			name: "a base validator recorded as its Go type alone",
			path: "name",
			base: []string{"common.undescribed"},
			head: []string{"common.undescribed", "stringvalidator.lengthAtLeastValidator: " +
				"string length must be at least 1"},
			want: []string{"BREAKING      " + subject + `attribute "name" validator added: ` +
				"stringvalidator.lengthAtLeastValidator: string length must be at least 1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := baseFixture()
			attribute := base.Resources["example_thing"].Attributes[tt.path]
			attribute.Validators = tt.base
			base.Resources["example_thing"].Attributes[tt.path] = attribute
			head := clone(t, base)
			attribute.Validators = tt.head
			head.Resources["example_thing"].Attributes[tt.path] = attribute
			var got []string
			for _, change := range Diff(base, head) {
				got = append(got, change.String())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Diff() =\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"),
					strings.Join(tt.want, "\n\t"))
			}
		})
	}
}
