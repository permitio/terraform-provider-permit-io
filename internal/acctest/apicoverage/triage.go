package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The statuses of a triaged operation.
const (
	// statusCovered: a call site of the provider sends the operation.
	statusCovered = "covered"
	// statusEquivalent: the provider does not send the operation, but a covered
	// operation does what it does for the Terraform surface.
	statusEquivalent = "equivalent"
	// statusInline: the provider manages the operation's object as an attribute of
	// another resource, through that resource's own operations.
	statusInline = "inline"
	// statusPlanned: a Terraform surface is planned for the operation; the entry's
	// note says which.
	statusPlanned = "planned"
	// statusExcluded: the provider will not manage the operation's object.
	statusExcluded = "excluded"
)

var statuses = []string{
	statusCovered, statusEquivalent, statusInline, statusPlanned, statusExcluded,
}

// The reasons the check compares with the spec.
const (
	reasonNotGA      = "not-ga"
	reasonDeprecated = "deprecated"
)

// reasonDeferred excludes an operation until something the entry's note names,
// such as a user's request, brings it in.
const reasonDeferred = "deferred"

// reasons is the vocabulary of triage reasons, with the status each one explains.
// The header of coverage/operations.yaml says what each one means.
var reasons = map[string]string{
	"list-variant":   statusEquivalent,
	"bulk-variant":   statusEquivalent,
	"alternate-form": statusEquivalent,
	"new-resource":   statusPlanned,
	reasonNotGA:      statusExcluded,
	reasonDeprecated: statusExcluded,
	"account-admin":  statusExcluded,
	"runtime-data":   statusExcluded,
	"read-only":      statusExcluded,
	"imperative":     statusExcluded,
	"pdp-runtime":    statusExcluded,
	reasonDeferred:   statusExcluded,
}

// triageFile is coverage/operations.yaml.
type triageFile struct {
	// Operations maps each spec operation ID to its triage.
	Operations map[string]triageEntry `yaml:"operations"`
	// KnownDecodeFailures are the decode failures the check allows.
	KnownDecodeFailures []knownFailure `yaml:"known_decode_failures"`
}

type triageEntry struct {
	Status string `yaml:"status"`
	// Surface names the Terraform resources and data sources the operation is
	// for: permitio_x for a resource, data.permitio_x for a data source, and
	// either followed by .attribute for one attribute.
	Surface []string `yaml:"surface"`
	// Calls are the provider calls that send a covered operation.
	Calls  []string `yaml:"calls"`
	Reason string   `yaml:"reason"`
	// Note says in words what is planned for a planned operation, what would bring
	// in a deferred one, and how the provider will move off a covered operation the
	// spec deprecates or marks not GA.
	Note string `yaml:"note"`
}

// knownFailure allows the decode failure of one fixture variant, named by the
// label the report gives it, such as AttributeType=object, in each of the models
// it lists, named as the report names them, such as *models.ResourceRead, when the
// error contains the error text.
type knownFailure struct {
	Variant string   `yaml:"variant"`
	Models  []string `yaml:"models"`
	Error   string   `yaml:"error"`
	Note    string   `yaml:"note"`
}

// parseTriage parses the triage file. Unknown keys, a key given twice, a file
// with no operations and a known decode failure that validateKnownFailures
// rejects are errors.
func parseTriage(data []byte) (triageFile, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file triageFile
	if err := decoder.Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return file, errors.New("the triage file is empty")
		}
		return file, fmt.Errorf("reading the triage file: %w", err)
	}
	if len(file.Operations) == 0 {
		return file, errors.New("the triage file has no operations")
	}
	return file, validateKnownFailures(file.KnownDecodeFailures)
}

// validateKnownFailures returns an error unless every known decode failure has a
// variant, models, an error and a note, none of them blank, and no variant of a
// model is listed twice. Without its variant, an entry would name the base
// fixture's failures; without its model or error, it would allow failures it
// was not written for.
func validateKnownFailures(known []knownFailure) error {
	listed := map[[2]string]bool{}
	for i, entry := range known {
		complete := !blank(entry.Variant) && len(entry.Models) > 0 && !blank(entry.Error) &&
			!blank(entry.Note)
		for _, model := range entry.Models {
			complete = complete && !blank(model)
		}
		if !complete {
			return fmt.Errorf("known decode failure %d (%s) needs a variant, models, an error "+
				"and a note", i+1, entry.Variant)
		}
		for _, model := range entry.Models {
			key := [2]string{entry.Variant, model}
			if listed[key] {
				return fmt.Errorf("the known decode failure %s of %s is listed twice",
					entry.Variant, model)
			}
			listed[key] = true
		}
	}
	return nil
}

func blank(text string) bool {
	return strings.TrimSpace(text) == ""
}

// validate returns the problems of one entry that do not depend on the provider
// or the spec: its status, reason, note and which fields its status needs.
func (e triageEntry) validate() []string {
	var problems []string
	if !slices.Contains(statuses, e.Status) {
		return []string{fmt.Sprintf("status %q is not one of %s", e.Status,
			strings.Join(statuses, ", "))}
	}
	needsSurface := e.Status == statusCovered || e.Status == statusEquivalent ||
		e.Status == statusInline
	if needsSurface && len(e.Surface) == 0 {
		problems = append(problems, fmt.Sprintf("a %s operation needs a surface", e.Status))
	}
	if e.Status == statusInline {
		for _, surface := range e.Surface {
			if _, attribute := splitSurface(surface); attribute == "" {
				problems = append(problems, fmt.Sprintf("an inline operation's surface names an "+
					"attribute, as in permitio_resource.actions, not %q", surface))
			}
		}
	}
	if (e.Status == statusCovered) != (len(e.Calls) > 0) {
		problems = append(problems, "calls are listed for covered operations, and only for them")
	}
	switch e.Status {
	case statusCovered, statusInline:
		if e.Reason != "" {
			problems = append(problems, fmt.Sprintf("a %s operation takes no reason", e.Status))
		}
	default:
		explains, known := reasons[e.Reason]
		switch {
		case !known:
			problems = append(problems, fmt.Sprintf("reason %q is not in the vocabulary", e.Reason))
		case explains != e.Status:
			problems = append(problems, fmt.Sprintf("reason %s does not explain a %s operation",
				e.Reason, e.Status))
		}
	}
	if e.Status == statusPlanned && !e.hasNote() {
		problems = append(problems, "a planned operation needs a note that says what is planned")
	}
	if e.Reason == reasonDeferred && !e.hasNote() {
		problems = append(problems, "a deferred operation needs a note that names what would "+
			"bring it in")
	}
	return problems
}

// hasNote reports whether the entry has a note that is not blank.
func (e triageEntry) hasNote() bool {
	return !blank(e.Note)
}

// splitSurface splits a surface into the Terraform type it names, "data.permitio_x"
// for a data source, and the attribute after it, if any.
func splitSurface(surface string) (string, string) {
	prefix := ""
	rest := surface
	if after, ok := strings.CutPrefix(surface, "data."); ok {
		prefix = "data."
		rest = after
	}
	typeName, attribute, _ := strings.Cut(rest, ".")
	return prefix + typeName, attribute
}
