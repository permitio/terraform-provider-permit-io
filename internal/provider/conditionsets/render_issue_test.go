package conditionsets_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// renderIssueConfig is a user set and a resource set, each with a data source that
// reads it. userSetName and department are the user set's name and the value its
// condition compares with.
func renderIssueConfig(userSetName, department string) string {
	return documentConfig + fmt.Sprintf(`
resource "permitio_user_set" "engineers" {
  key  = "engineers"
  name = %q
  conditions = jsonencode({
    allOf = [{ allOf = [{ "user.department" = { equals = %q } }] }]
  })
}

data "permitio_condition_set" "engineers" {
  key = permitio_user_set.engineers.key
}

data "permitio_condition_set" "internal_reports" {
  key = permitio_resource_set.internal_reports.key
}
`, userSetName, department)
}

// checkRenderIssue checks that the condition set at address has the render_issue with
// code, message and since.
func checkRenderIssue(address, code, message, since string) resource.TestCheckFunc {
	return resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckResourceAttr(address, "render_issue.code", code),
		resource.TestCheckResourceAttr(address, "render_issue.message", message),
		resource.TestCheckResourceAttr(address, "render_issue.since", since),
	)
}

// checkNoRenderIssue checks that the condition set at address has no render_issue.
func checkNoRenderIssue(address string) resource.TestCheckFunc {
	return resource.TestCheckNoResourceAttr(address, "render_issue.code")
}

// TestConditionSetRenderIssue has Permit find an issue with a user set and a resource
// set after Terraform created them, as it does shortly after a change, and checks that
// the resources and the data source show it, that no step fails or plans a change
// because of it, that an update which leaves the policy as it was keeps it, and that
// an update which changes the conditions clears it.
func TestConditionSetRenderIssue(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ConditionSets)
	const (
		userSet         = "permitio_user_set.engineers"
		userSetData     = "data.permitio_condition_set.engineers"
		resourceSet     = "permitio_resource_set.internal_reports"
		resourceSetData = "data.permitio_condition_set.internal_reports"

		userMessage     = "rego_type_error: undefined function"
		userSince       = "2026-12-20T10:00:00Z"
		resourceMessage = "The set and its parent sets are too large"
		resourceSince   = "2026-12-21T11:30:00.123456+00:00"
	)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: renderIssueConfig("Engineers", "engineering"),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkNoRenderIssue(userSet),
					checkNoRenderIssue(userSetData),
					checkNoRenderIssue(resourceSet),
					checkNoRenderIssue(resourceSetData),
				),
			},
			{
				PreConfig: func() {
					m.SetStored("condition_sets/engineers", map[string]any{
						"render_issue": map[string]any{
							"code": "opa_check", "message": userMessage, "since": userSince,
						},
					})
					m.SetStored("condition_sets/internal_reports", map[string]any{
						"render_issue": map[string]any{
							"code": "too_large", "message": resourceMessage,
							"since": resourceSince,
						},
					})
				},
				Config: renderIssueConfig("Engineers", "engineering"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(userSet, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(resourceSet, plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					checkRenderIssue(userSet, "opa_check", userMessage, userSince),
					checkRenderIssue(userSetData, "opa_check", userMessage, userSince),
					checkRenderIssue(resourceSet, "too_large", resourceMessage, resourceSince),
					checkRenderIssue(resourceSetData, "too_large", resourceMessage,
						resourceSince),
				),
			},
			{
				ResourceName:      userSet,
				ImportState:       true,
				ImportStateId:     "engineers",
				ImportStateVerify: true,
			},
			{
				Config: renderIssueConfig("All engineers", "engineering"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(userSet, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(resourceSet, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(userSet, "name", "All engineers"),
					checkRenderIssue(userSet, "opa_check", userMessage, userSince),
				),
			},
			{
				Config: renderIssueConfig("All engineers", "research"),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkNoRenderIssue(userSet),
					checkNoRenderIssue(userSetData),
					checkRenderIssue(resourceSet, "too_large", resourceMessage, resourceSince),
					m.CheckRequests(http.MethodPatch, conditionSetsPath+"/engineers",
						`{"name": "All engineers", "description": "", "conditions": {"allOf": [
						  {"allOf": [{"user.department": {"equals": "engineering"}}]}]}}`,
						`{"name": "All engineers", "description": "", "conditions": {"allOf": [
						  {"allOf": [{"user.department": {"equals": "research"}}]}]}}`),
				),
			},
		},
	})
}
