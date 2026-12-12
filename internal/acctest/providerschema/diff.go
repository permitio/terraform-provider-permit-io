package providerschema

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Change is one difference between a base and a head snapshot.
type Change struct {
	// Breaking is true when a configuration or state written for the base can
	// fail, lose a value or be replaced under the head.
	Breaking bool
	// Subject is "provider", "resource <name>" or "data source <name>".
	Subject string
	Detail  string
}

func (c Change) String() string {
	label := "non-breaking"
	if c.Breaking {
		label = "BREAKING"
	}
	return fmt.Sprintf("%-12s  %s: %s", label, c.Subject, c.Detail)
}

// Diff lists every difference from base to head, grouped by the provider, the
// resources and the data sources, each in name order. Within one schema it lists
// the schema's own changes, then its attributes' and then its blocks', each in
// path order.
//
// A change is breaking when it removes a resource, data source, attribute or
// block; adds a required attribute or a block with min_items; changes a type,
// custom type or block nesting; makes an attribute required, no longer settable
// or no longer computed; flips sensitive or write-only; tightens min_items or
// max_items; adds a validator or config validator, or a ValidateConfig method,
// which may reject configurations the base accepted, except one that only adds
// values to the list of a validator of the same Go type that it replaces; adds a
// ModifyPlan method, a plan modifier that forces replacement, or one other than the
// framework's UseStateForUnknown and UseNonNullStateForUnknown, which may fail a
// plan; changes the default of an attribute that forces replacement, or adds an
// attribute with both, which replaces existing objects that leave it unset; adds a
// computed attribute that forces replacement, which replaces existing objects,
// whose state lacks it, when it plans anything but null; adds an attribute with a
// plan modifier other than those two framework ones and the framework's
// RequiresReplace family, which may fail a plan or replace existing objects,
// unless the attribute has no default and every one of its plan modifiers says,
// with KeepsNullForStateWithout, that it plans the null of a state without the
// attribute while the configuration leaves it out;
// removes an ImportState or MoveState method or a state upgrader, which imports,
// moved blocks or existing state rely on; or lowers the schema version, or raises
// it with no state upgrader from the base's version, so existing state cannot be
// read. A custom type is breaking because it validates values and decides when
// two values are equal. Any other difference, such as an added optional
// attribute, a deprecation, a changed description, a removed or widened validator
// or plan modifier, or another changed default, is listed as non-breaking. Attributes and
// blocks under a removed or added parent are covered by the parent's change and
// not listed again.
//
// Diff compares schemas, not code: a check added inside an existing ValidateConfig
// or ModifyPlan method, or a validator or plan modifier that changes what it does
// while its Go type and description stay the same, is not reported. Review those by
// hand.
func Diff(base, head Snapshot) []Change {
	d := differ{}
	d.subject = "provider"
	d.schema(base.Provider, head.Provider)
	d.schemas("resource", base.Resources, head.Resources)
	d.schemas("data source", base.DataSources, head.DataSources)
	return d.changes
}

type differ struct {
	subject string
	changes []Change
}

func (d *differ) add(breaking bool, format string, args ...any) {
	d.changes = append(d.changes, Change{
		Breaking: breaking,
		Subject:  d.subject,
		Detail:   fmt.Sprintf(format, args...),
	})
}

func (d *differ) schemas(kind string, base, head map[string]Schema) {
	for _, name := range unionKeys(base, head) {
		d.subject = kind + " " + name
		baseSchema, inBase := base[name]
		headSchema, inHead := head[name]
		switch {
		case !inHead:
			d.add(true, "removed")
		case !inBase:
			d.add(false, "added")
		default:
			d.schema(baseSchema, headSchema)
		}
	}
}

func (d *differ) schema(base, head Schema) {
	d.version(base, head)
	if base.Description != head.Description {
		d.add(false, "description changed")
	}
	d.deprecation("", base.DeprecationMessage, head.DeprecationMessage)
	d.validators("config", base.ConfigValidators, head.ConfigValidators)
	d.methods(base, head)
	d.stateUpgraders(base.StateUpgraders, head.StateUpgraders)

	inBase := func(path string) bool { return has(base, path) }
	inHead := func(path string) bool { return has(head, path) }
	for _, path := range unionKeys(base.Attributes, head.Attributes) {
		baseAttribute, wasThere := base.Attributes[path]
		headAttribute, isThere := head.Attributes[path]
		what := fmt.Sprintf("attribute %q", path)
		switch {
		case !isThere:
			if parentOnlyIn(path, inBase, inHead) {
				continue
			}
			d.add(true, "%s removed", what)
		case !wasThere:
			if parentOnlyIn(path, inHead, inBase) {
				continue
			}
			switch {
			case headAttribute.Required:
				d.add(true, "new required %s", what)
			case headAttribute.Default == "" &&
				keepsNullForStateWithout(headAttribute.PlanModifiers):
				d.add(false, "%s added (%s); a state without it plans no change while "+
					"the configuration leaves it out", what, mode(headAttribute))
			case headAttribute.Default != "" && replaces(headAttribute.PlanModifiers):
				d.add(true, "%s added (%s) with a default and a replacement trigger: "+
					"existing objects are replaced", what, mode(headAttribute))
			case headAttribute.Computed && replaces(headAttribute.PlanModifiers):
				d.add(true, "%s added (%s) with a replacement trigger: existing objects, "+
					"whose state lacks it, are replaced when it plans anything but null", what,
					mode(headAttribute))
			case customPlanModifier(headAttribute.PlanModifiers) != "":
				d.add(true, "%s added (%s) with a custom plan modifier, which may fail the "+
					"plan or replace existing objects: %s", what, mode(headAttribute),
					customPlanModifier(headAttribute.PlanModifiers))
			default:
				d.add(false, "%s added (%s)", what, mode(headAttribute))
			}
		default:
			d.attribute(what, baseAttribute, headAttribute)
		}
	}
	for _, path := range unionKeys(base.Blocks, head.Blocks) {
		baseBlock, wasThere := base.Blocks[path]
		headBlock, isThere := head.Blocks[path]
		what := fmt.Sprintf("block %q", path)
		switch {
		case !isThere:
			if parentOnlyIn(path, inBase, inHead) {
				continue
			}
			d.add(true, "%s removed", what)
		case !wasThere:
			if parentOnlyIn(path, inHead, inBase) {
				continue
			}
			if headBlock.MinItems > 0 {
				d.add(true, "new required %s (min_items %d)", what, headBlock.MinItems)
			} else {
				d.add(false, "%s added", what)
			}
		default:
			d.block(what, baseBlock, headBlock)
		}
	}
}

func (d *differ) attribute(what string, base, head Attribute) {
	if base.Type != head.Type {
		d.add(true, "%s type changed from %s to %s", what, base.Type, head.Type)
	}
	d.customType(what, base.CustomType, head.CustomType)
	if mode(base) != mode(head) {
		if reason := modeBreak(base, head); reason != "" {
			d.add(true, "%s changed from %s to %s: %s", what, mode(base), mode(head), reason)
		} else {
			d.add(false, "%s changed from %s to %s", what, mode(base), mode(head))
		}
	}
	if base.Sensitive != head.Sensitive {
		d.add(true, "%s sensitive changed from %t to %t", what, base.Sensitive, head.Sensitive)
	}
	if base.WriteOnly != head.WriteOnly {
		d.add(true, "%s write-only changed from %t to %t", what, base.WriteOnly, head.WriteOnly)
	}
	d.deprecation(what, base.DeprecationMessage, head.DeprecationMessage)
	if base.Description != head.Description {
		d.add(false, "%s description changed", what)
	}
	if base.Default != head.Default {
		if replaces(head.PlanModifiers) {
			d.add(true, "%s default changed from %s to %s: it forces replacement, so "+
				"existing objects that leave it unset are replaced", what,
				orNone(base.Default), orNone(head.Default))
		} else {
			d.add(false, "%s default changed from %s to %s", what, orNone(base.Default),
				orNone(head.Default))
		}
	}
	d.planModifiers(what, base.PlanModifiers, head.PlanModifiers)
	d.validators(what, base.Validators, head.Validators)
}

func (d *differ) block(what string, base, head Block) {
	if base.Nesting != head.Nesting {
		d.add(true, "%s nesting changed from %s to %s", what, base.Nesting, head.Nesting)
	}
	d.customType(what, base.CustomType, head.CustomType)
	if base.MinItems != head.MinItems {
		d.add(head.MinItems > base.MinItems, "%s min_items changed from %d to %d", what,
			base.MinItems, head.MinItems)
	}
	if base.MaxItems != head.MaxItems {
		tightened := head.MaxItems != 0 && (base.MaxItems == 0 || head.MaxItems < base.MaxItems)
		d.add(tightened, "%s max_items changed from %s to %s", what, maxItems(base.MaxItems),
			maxItems(head.MaxItems))
	}
	d.deprecation(what, base.DeprecationMessage, head.DeprecationMessage)
	if base.Description != head.Description {
		d.add(false, "%s description changed", what)
	}
	d.planModifiers(what, base.PlanModifiers, head.PlanModifiers)
	d.validators(what, base.Validators, head.Validators)
}

// version reports a schema version change. Terraform refuses state written at a
// higher version than the schema's, and the framework upgrades state from a lower
// one only with a state upgrader from that version.
func (d *differ) version(base, head Schema) {
	switch {
	case head.Version < base.Version:
		d.add(true, "schema version changed from %d to %d: Terraform refuses state "+
			"written at a higher version", base.Version, head.Version)
	case head.Version > base.Version && !slices.Contains(head.StateUpgraders, base.Version):
		d.add(true, "schema version changed from %d to %d with no state upgrader from "+
			"version %d: existing state fails to upgrade", base.Version, head.Version,
			base.Version)
	case head.Version > base.Version:
		d.add(false, "schema version changed from %d to %d, with a state upgrader from "+
			"version %d", base.Version, head.Version, base.Version)
	}
}

func (d *differ) customType(what, base, head string) {
	if base != head {
		d.add(true, "%s custom type changed from %s to %s", what, orNone(base), orNone(head))
	}
}

// methods reports each optional framework method a schema gains or loses.
func (d *differ) methods(base, head Schema) {
	for _, method := range []struct {
		name       string
		base, head bool
		// Why adding or removing the method is breaking, or "" when it is not.
		addBreaks, removeBreaks string
	}{
		{"ValidateConfig", base.ValidateConfig, head.ValidateConfig,
			"it may reject configurations the base accepted", ""},
		{"ModifyPlan", base.ModifyPlan, head.ModifyPlan,
			"it may fail plans or force replacement", ""},
		{"ImportState", base.ImportState, head.ImportState,
			"", "importing existing objects fails"},
		{"MoveState", base.MoveState, head.MoveState,
			"", "moved blocks from other resource types fail"},
	} {
		switch {
		case method.head && !method.base:
			d.addWithReason(method.addBreaks, "%s added", method.name)
		case method.base && !method.head:
			d.addWithReason(method.removeBreaks, "%s removed", method.name)
		}
	}
}

// addWithReason adds a change that is breaking, for the reason given, when reason
// is not empty.
func (d *differ) addWithReason(reason, format string, args ...any) {
	if reason == "" {
		d.add(false, format, args...)
		return
	}
	d.add(true, format+": %s", append(args, reason)...)
}

// stateUpgraders reports a state upgrader added or removed. Removing one fails
// state written at its version, which a user who skipped releases still has.
func (d *differ) stateUpgraders(base, head []int64) {
	for _, version := range base {
		if !slices.Contains(head, version) {
			d.add(true, "state upgrader from version %d removed: state at that version "+
				"fails to upgrade", version)
		}
	}
	for _, version := range head {
		if !slices.Contains(base, version) {
			d.add(false, "state upgrader from version %d added", version)
		}
	}
}

// deprecation reports a deprecation added, removed or reworded. None of these
// breaks a configuration; Terraform only warns.
func (d *differ) deprecation(what, base, head string) {
	prefix := ""
	if what != "" {
		prefix = what + " "
	}
	switch {
	case base == head:
	case base == "":
		d.add(false, "%sdeprecated: %s", prefix, head)
	case head == "":
		d.add(false, "%sno longer deprecated", prefix)
	default:
		d.add(false, "%sdeprecation message changed to: %s", prefix, head)
	}
}

func (d *differ) planModifiers(what string, base, head []string) {
	added, removed := listDiff(base, head)
	for _, modifier := range added {
		switch {
		case forcesReplacement(modifier):
			d.add(true, "%s now forces replacement: %s", what, modifier)
		case keepsPriorValue(modifier):
			d.add(false, "%s plan modifier added: %s", what, modifier)
		default:
			d.add(true, "%s custom plan modifier added: %s", what, modifier)
		}
	}
	for _, modifier := range removed {
		d.add(false, "%s plan modifier removed: %s", what, modifier)
	}
}

// validators reports validators added, which may reject configurations the base
// accepted, validators widened, which accept every value the base's did, and
// validators removed. what is "config" for config validators. A snapshot written
// before attribute and block validators were recorded with their Go type has only
// their descriptions, so head's are compared with such a base's by description.
func (d *differ) validators(what string, base, head []string) {
	if len(base) > 0 && !slices.ContainsFunc(base, hasGoType) {
		head = slices.Clone(head)
		for i, validator := range head {
			head[i] = withoutGoType(validator)
		}
	}
	added, removed := listDiff(base, head)
	var kept []string
	for _, validator := range added {
		i := slices.IndexFunc(removed, func(old string) bool { return widens(old, validator) })
		if i < 0 {
			kept = append(kept, validator)
			continue
		}
		d.add(false, "%s validator widened from: %s to: %s", what, removed[i], validator)
		removed = slices.Delete(removed, i, i+1)
	}
	for _, validator := range kept {
		d.add(true, "%s validator added: %s", what, validator)
	}
	for _, validator := range removed {
		d.add(false, "%s validator removed: %s", what, validator)
	}
}

// oneOfMarker starts the list of values in the description of a validator that
// accepts only the values it lists, such as stringvalidator.OneOf's
// `value must be one of: ["a" "b"]`. It does not match the description of a
// validator that rejects the values it lists, such as stringvalidator.NoneOf's
// `value must be none of: ["a" "b"]`, where a longer list rejects more values.
const oneOfMarker = "must be one of: "

// widens reports whether head is the entry of a validator that accepts every value
// that the validator base describes: both say the same before oneOfMarker, which
// includes their Go type, and every value base lists, head lists too.
func widens(base, head string) bool {
	basePrefix, baseList, ok := strings.Cut(base, oneOfMarker)
	if !ok {
		return false
	}
	headPrefix, headList, ok := strings.Cut(head, oneOfMarker)
	if !ok || headPrefix != basePrefix {
		return false
	}
	baseValues, ok := quotedList(baseList)
	if !ok {
		return false
	}
	headValues, ok := quotedList(headList)
	if !ok {
		return false
	}
	for _, value := range baseValues {
		if !slices.Contains(headValues, value) {
			return false
		}
	}
	return true
}

// nestedObjectPrefix starts the entry of a plan modifier or validator of the
// nested object of a list, set or map attribute or block.
const nestedObjectPrefix = "nested object: "

// hasGoType reports whether a plan modifier or validator entry starts with a Go
// type, such as "stringvalidator.oneOfValidator: value must be one of: [...]",
// rather than with a description, which has spaces before its first ": ".
func hasGoType(entry string) bool {
	typeName, _, _ := strings.Cut(strings.TrimPrefix(entry, nestedObjectPrefix), ": ")
	return strings.Contains(typeName, ".") && !strings.Contains(typeName, " ")
}

// withoutGoType returns a plan modifier or validator entry without the Go type
// that hasGoType finds, keeping a nested object prefix, or the entry unchanged when
// it has no Go type or nothing after it.
func withoutGoType(entry string) string {
	if !hasGoType(entry) {
		return entry
	}
	rest, nested := strings.CutPrefix(entry, nestedObjectPrefix)
	_, description, found := strings.Cut(rest, ": ")
	if !found {
		return entry
	}
	if nested {
		return nestedObjectPrefix + description
	}
	return description
}

// quotedList returns the values of list, a list of Go-quoted strings that %q
// formats from a []string, such as `["a" "b"]`, and false for any other text.
func quotedList(list string) ([]string, bool) {
	rest, ok := strings.CutPrefix(list, "[")
	if !ok {
		return nil, false
	}
	var values []string
	for {
		rest = strings.TrimPrefix(rest, " ")
		if rest == "]" {
			return values, true
		}
		quoted, err := strconv.QuotedPrefix(rest)
		if err != nil {
			return nil, false
		}
		value, err := strconv.Unquote(quoted)
		if err != nil {
			return nil, false
		}
		values = append(values, value)
		rest = rest[len(quoted):]
	}
}

// forcesReplacement recognises a plan modifier, recorded as its Go type and
// description, that can force replacement. The framework's RequiresReplace,
// RequiresReplaceIf and RequiresReplaceIfConfigured all have the type
// requiresReplaceIfModifier, whatever description they were given. A custom
// modifier is recognised when its type or description mentions replacing or
// recreating. A modifier that mentions replacing something else is labelled
// breaking too, which a reviewer can dismiss; a missed one would go unreviewed.
func forcesReplacement(modifier string) bool {
	lower := strings.ToLower(modifier)
	return strings.Contains(lower, "replace") || strings.Contains(lower, "recreate")
}

// replaces reports whether any of an attribute's plan modifiers can force
// replacement.
func replaces(modifiers []string) bool {
	return slices.ContainsFunc(modifiers, forcesReplacement)
}

// KeepsNullForStateWithout ends the description of a plan modifier that, on an
// existing object whose state lacks the attribute, keeps the state's null as the
// planned value while the configuration leaves the attribute out. Such a modifier
// plans no change and no replacement for objects that an earlier release wrote,
// whatever it plans for new objects. The provider's tests of that modifier must
// pin the claim from a state without the attribute; Diff only reads it.
const KeepsNullForStateWithout = "A state without the value plans no change while the " +
	"configuration leaves it out."

// keepsNullForStateWithout reports whether a new attribute has plan modifiers and
// every one of them ends its description with KeepsNullForStateWithout. One
// modifier without it, such as the framework's RequiresReplace on a computed
// attribute, can still plan a change for an existing object.
func keepsNullForStateWithout(modifiers []string) bool {
	if len(modifiers) == 0 {
		return false
	}
	for _, modifier := range modifiers {
		if !strings.HasSuffix(modifier, KeepsNullForStateWithout) {
			return false
		}
	}
	return true
}

// keepsPriorValue recognises the framework's UseStateForUnknown and
// UseNonNullStateForUnknown plan modifiers by their Go type, such as
// "stringplanmodifier.useStateForUnknownModifier". They only copy the prior state
// into an unknown planned value and cannot fail a plan. Any other plan modifier
// can, so Diff labels it breaking.
func keepsPriorValue(modifier string) bool {
	name := frameworkPlanModifier(modifier)
	return name == "useStateForUnknownModifier" || name == "useNonNullStateForUnknown"
}

// customPlanModifier returns the first of a new attribute's plan modifiers that is
// neither one that keepsPriorValue recognises nor the framework's RequiresReplace,
// RequiresReplaceIf or RequiresReplaceIfConfigured, or "" when there is none. The
// framework's replace modifiers replace only when the planned value differs from
// the prior state's, which is null in existing objects and stays null while the
// configuration leaves the attribute out and it is not computed. A custom plan
// modifier can plan any value, fail the plan or force replacement.
func customPlanModifier(modifiers []string) string {
	for _, modifier := range modifiers {
		if !keepsPriorValue(modifier) &&
			frameworkPlanModifier(modifier) != "requiresReplaceIfModifier" {
			return modifier
		}
	}
	return ""
}

// frameworkPlanModifier returns the Go type name, such as
// "useStateForUnknownModifier", of a plan modifier from one of the framework's
// planmodifier packages, recorded as its type and description, or "" for any other.
func frameworkPlanModifier(modifier string) string {
	typeName, _, _ := strings.Cut(strings.TrimPrefix(modifier, nestedObjectPrefix), ":")
	pkg, name, _ := strings.Cut(typeName, ".")
	if !strings.HasSuffix(pkg, "planmodifier") {
		return ""
	}
	return name
}

// mode says how a configuration can use an attribute.
func mode(a Attribute) string {
	switch {
	case a.Required:
		return "required"
	case a.Optional && a.Computed:
		return "optional+computed"
	case a.Optional:
		return "optional"
	case a.Computed:
		return "computed"
	}
	return "unset"
}

// modeBreak returns why a change of mode breaks a configuration, or "" when it
// does not.
func modeBreak(base, head Attribute) string {
	settable := func(a Attribute) bool { return a.Required || a.Optional }
	switch {
	case head.Required && !base.Required:
		return "configurations that leave it unset now fail"
	case settable(base) && !settable(head):
		return "configurations that set it now fail"
	case base.Computed && !head.Computed:
		return "it is no longer computed, so configurations that leave it unset get null"
	}
	return ""
}

// has reports whether path is an attribute or a block of schema.
func has(schema Schema, path string) bool {
	_, isAttribute := schema.Attributes[path]
	_, isBlock := schema.Blocks[path]
	return isAttribute || isBlock
}

// parentOnlyIn reports whether an attribute or block that path is nested in is in
// one snapshot and not the other, so its own change already covers path.
func parentOnlyIn(path string, in, notIn func(string) bool) bool {
	for i := strings.LastIndex(path, "."); i > 0; i = strings.LastIndex(path[:i], ".") {
		parent := path[:i]
		if in(parent) && !notIn(parent) {
			return true
		}
	}
	return false
}

// listDiff returns the entries of head missing from base and of base missing from
// head, counting repeated entries.
func listDiff(base, head []string) (added, removed []string) {
	counts := map[string]int{}
	for _, entry := range base {
		counts[entry]++
	}
	for _, entry := range head {
		counts[entry]--
	}
	for _, entry := range slices.Sorted(maps.Keys(counts)) {
		for n := counts[entry]; n < 0; n++ {
			added = append(added, entry)
		}
		for n := counts[entry]; n > 0; n-- {
			removed = append(removed, entry)
		}
	}
	return added, removed
}

func unionKeys[V any](a, b map[string]V) []string {
	keys := slices.Collect(maps.Keys(a))
	for key := range b {
		if _, ok := a[key]; !ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

func orNone(value string) string {
	if value == "" {
		return "none"
	}
	return fmt.Sprintf("%q", value)
}

func maxItems(n int64) string {
	if n == 0 {
		return "unlimited"
	}
	return fmt.Sprint(n)
}
