package conditionsets

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
)

// The descriptions of render_issue and its attributes, which the resources and the
// data source share.
const (
	renderIssueMessageDescription = "What is wrong, in plain text."
	renderIssueSinceDescription   = "When Permit first found the issue, as an RFC 3339 time."
)

// renderIssueDescription describes render_issue.
func renderIssueDescription() string {
	return "Why Permit cannot apply this version of the set, or null when it knows of no " +
		"issue. While it is set, PDPs keep the policy they last received for the set, if any, " +
		"so changes to the set do not take effect. Terraform shows it as a warning and does " +
		"not fail. Permit checks a set shortly after a change, so an issue can first show on " +
		"the next plan, and one that a change to a parent set fixes can still show until " +
		"Permit has checked the set again."
}

// renderIssueCodeDescription describes the code of a render_issue.
func renderIssueCodeDescription() string {
	return "What is wrong: `opa_check`, the policy generated from the set is not valid; " +
		"`unreadable`, the stored conditions of the set or of one of its parent sets cannot " +
		"be read, or hold a condition that Permit does not support; `portability`, the " +
		"conditions cannot be written as a policy that every PDP can load; or `too_large`, " +
		"the set with the conditions of its parent sets is too large. Permit can add other " +
		"codes."
}

// renderIssueTypes are the types of the attributes of render_issue.
var renderIssueTypes = map[string]attr.Type{
	"code":    types.StringType,
	"message": types.StringType,
	"since":   types.StringType,
}

// renderIssueRead is why Permit cannot generate the policy of a version of a
// condition set, as the API returns it.
type renderIssueRead struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Since   string `json:"since"`
}

// renderIssueValue returns the render_issue of a condition set the API answered
// with, null when the answer has none.
func renderIssueValue(issue *renderIssueRead) types.Object {
	if issue == nil {
		return types.ObjectNull(renderIssueTypes)
	}
	return types.ObjectValueMust(renderIssueTypes, map[string]attr.Value{
		"code":    types.StringValue(issue.Code),
		"message": types.StringValue(issue.Message),
		"since":   types.StringValue(issue.Since),
	})
}

// renderIssueWarning returns a warning that Permit cannot apply the condition set
// with the type and the key, or no diagnostic when issue is null or unknown. The
// set is stored and the API call succeeded, so it is never an error. The summary
// names the set because Terraform shows only the first of the warnings that have the
// same summary. An apply that fixes the set still shows the warning, from the read
// before it, so the detail says which version it is about.
func renderIssueWarning(setType models.ConditionSetType, key types.String, issue types.Object,
) diag.Diagnostics {
	var diags diag.Diagnostics
	if issue.IsNull() || issue.IsUnknown() {
		return diags
	}
	attributes := issue.Attributes()
	text := func(name string) string {
		value, _ := attributes[name].(types.String)
		return value.ValueString()
	}
	name := conditionSetTypes[setType].name
	if name == "" {
		name = "condition set"
	}
	diags.AddWarning(
		fmt.Sprintf("Permit cannot apply the %s %q", name, key.ValueString()),
		fmt.Sprintf("Permit stored the %s, but cannot generate its policy (%s, since %s): %s\n\n"+
			"Until this is fixed, PDPs keep the policy they last received for the set, if any, "+
			"and changes to the set do not take effect. Change its conditions, or those of its "+
			"parent set, and apply again.\n\n"+
			"This is about the version Permit had when Terraform read the set. If this run "+
			"changes those conditions, Permit checks the new version shortly after, and the "+
			"next plan shows whether the issue is gone.",
			name, text("code"), text("since"), text("message")),
	)
	return diags
}
