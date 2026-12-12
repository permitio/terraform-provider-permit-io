package conditionsetrules_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	setRulesPath = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/set_rules"
	ruleBody = `{"user_set": "reviewers", "permission": "document:read",
		"resource_set": "drafts", "is_role": false, "is_resource": false}`
)

// TestConditionSetRuleCreateImportDestroy runs permitio_condition_set_rule through
// Terraform against the mock Permit API and checks the exact bodies the provider
// sends to assign and unassign the permission. Every attribute of a rule forces a
// replacement, so there is no in-place update. Reading the rule back filters the
// rules by the action's key, which the import also does.
func TestConditionSetRuleCreateImportDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ConditionSets,
		mockpermit.ConditionSetRules)
	const address = "permitio_condition_set_rule.reviewers_read_drafts"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			m.CheckRequests(http.MethodDelete, setRulesPath, ruleBody),
		),
		Steps: []resource.TestStep{
			{
				Config: ruleConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					// The rule depends on every other object, so the mock creates it
					// last, after the resource, its two actions and the two sets.
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(6)),
					resource.TestCheckResourceAttr(address, "user_set", "reviewers"),
					resource.TestCheckResourceAttr(address, "permission", "document:read"),
					resource.TestCheckResourceAttr(address, "resource_set", "drafts"),
					resource.TestCheckResourceAttr(address, "is_role", "false"),
					resource.TestCheckResourceAttr(address, "is_resource", "false"),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					m.CheckRequests(http.MethodPost, setRulesPath, ruleBody),
					m.CheckRequests(http.MethodDelete, setRulesPath),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "reviewers,document:read,drafts",
				ImportStateVerify: true,
			},
		},
	})

	m.AssertRoutesHit(mockpermit.ConditionSetRules)
}

// ruleConfig is a document resource, a user set of reviewers, a resource set of
// draft documents, and the rule that lets reviewers read drafts.
const ruleConfig = `
resource "permitio_resource" "document" {
  key         = "document"
  name        = "Document"
  description = "A text document"
  urn         = "prn:test:document"
  actions = {
    read  = { name = "Read" }
    write = { name = "Write" }
  }
}

resource "permitio_user_set" "reviewers" {
  key         = "reviewers"
  name        = "Reviewers"
  description = "Users who review documents"
  conditions = jsonencode({
    allOf = [{ allOf = [{ "subject.team" = { equals = "review" } }] }]
  })
}

resource "permitio_resource_set" "drafts" {
  key         = "drafts"
  name        = "Drafts"
  description = "Documents not yet published"
  resource    = permitio_resource.document.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.status" = { equals = "draft" } }] }]
  })
}

resource "permitio_condition_set_rule" "reviewers_read_drafts" {
  user_set     = permitio_user_set.reviewers.key
  permission   = "${permitio_resource.document.key}:read"
  resource_set = permitio_resource_set.drafts.key
}
`

// TestConditionSetRuleForRoleOrResource creates a rule that names a role, a
// resource or both, checks the exact bodies the provider sends to assign and
// unassign it, imports it with the flags in the fourth part of the ID, and checks
// that a plan after the apply is empty, which it is only when the refresh finds
// the rule by the keys of the sets the API generates for the role and the resource.
func TestConditionSetRuleForRoleOrResource(t *testing.T) {
	tests := []struct {
		name                 string
		userSet, resourceSet string
		isRole, isResource   bool
		importFlags          string
	}{
		{
			name: "is_role", userSet: "permitio_role.editor.key",
			resourceSet: "permitio_resource_set.drafts.key", isRole: true,
			importFlags: "is_role",
		},
		{
			name: "is_resource", userSet: "permitio_user_set.reviewers.key",
			resourceSet: "permitio_resource.document.key", isResource: true,
			importFlags: "is_resource",
		},
		{
			name: "is_role and is_resource", userSet: "permitio_role.editor.key",
			resourceSet: "permitio_resource.document.key", isRole: true, isResource: true,
			importFlags: "is_role+is_resource",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles,
				mockpermit.ConditionSets, mockpermit.ConditionSetRules)
			const address = "permitio_condition_set_rule.this"
			userSet, resourceSet := "reviewers", "drafts"
			if tt.isRole {
				userSet = "editor"
			}
			if tt.isResource {
				resourceSet = "document"
			}
			body := fmt.Sprintf(`{"user_set": %q, "permission": "document:read",
				"resource_set": %q, "is_role": %t, "is_resource": %t}`,
				userSet, resourceSet, tt.isRole, tt.isResource)
			config := ruleConfig + fmt.Sprintf(`
resource "permitio_role" "editor" {
  key  = "editor"
  name = "Editor"
}

resource "permitio_condition_set_rule" "this" {
  user_set     = %s
  permission   = "${permitio_resource.document.key}:read"
  resource_set = %s
  is_role      = %t
  is_resource  = %t
}
`, tt.userSet, tt.resourceSet, tt.isRole, tt.isResource)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy: resource.ComposeAggregateTestCheckFunc(
					m.CheckEmpty,
					m.CheckRequests(http.MethodDelete, setRulesPath, ruleBody, body),
				),
				Steps: []resource.TestStep{
					{
						Config: config,
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(address, "user_set", userSet),
							resource.TestCheckResourceAttr(address, "resource_set", resourceSet),
							resource.TestCheckResourceAttr(address, "is_role",
								fmt.Sprint(tt.isRole)),
							resource.TestCheckResourceAttr(address, "is_resource",
								fmt.Sprint(tt.isResource)),
							resource.TestCheckResourceAttrSet(address, "id"),
							m.CheckRequests(http.MethodPost, setRulesPath, ruleBody, body),
						),
					},
					{
						ResourceName:      address,
						ImportState:       true,
						ImportStateId:     userSet + ",document:read," + resourceSet + "," + tt.importFlags,
						ImportStateVerify: true,
					},
				},
			})
		})
	}
}

// TestConditionSetRuleFlagRemovedReplaces names the user set the API generates for
// a role by its key, first with is_role and then without it, which names the same
// set. Leaving the flag out plans false, and so replaces the rule.
func TestConditionSetRuleFlagRemovedReplaces(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles,
		mockpermit.ConditionSets, mockpermit.ConditionSetRules)
	const address = "permitio_condition_set_rule.this"
	config := func(flag string) string {
		return ruleConfig + fmt.Sprintf(`
resource "permitio_role" "editor" {
  key  = "editor"
  name = "Editor"
}

resource "permitio_condition_set_rule" "this" {
  user_set     = "__autogen_${permitio_role.editor.key}"
  permission   = "${permitio_resource.document.key}:read"
  resource_set = permitio_resource_set.drafts.key
  %s
}
`, flag)
	}
	withFlag := `{"user_set": "__autogen_editor", "permission": "document:read",
		"resource_set": "drafts", "is_role": true, "is_resource": false}`
	withoutFlag := `{"user_set": "__autogen_editor", "permission": "document:read",
		"resource_set": "drafts", "is_role": false, "is_resource": false}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config("is_role = true"),
				Check:  resource.TestCheckResourceAttr(address, "is_role", "true"),
			},
			{
				Config: config(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "is_role", "false"),
					m.CheckRequests(http.MethodPost, setRulesPath, ruleBody, withFlag,
						withoutFlag),
					m.CheckRequests(http.MethodDelete, setRulesPath, withFlag),
				),
			},
		},
	})
}

// TestConditionSetRuleFlagRejectsAnID plans a rule whose user_set with is_role, or
// whose resource_set with is_resource, is an ID, and checks that the plan fails
// before the provider sends a request: the API takes only the key of a role or a
// resource there. Without the flag, the same IDs name a user set and a resource
// set, which the API takes by ID too.
func TestConditionSetRuleFlagRejectsAnID(t *testing.T) {
	const id = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60"
	tests := []struct {
		name, flag, attribute, objectType string
	}{
		{"role", "is_role", "user_set", "permitio_role"},
		{"resource", "is_resource", "resource_set", "permitio_resource"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockpermit.New(t)
			values := map[string]string{"user_set": "reviewers", "resource_set": "drafts"}
			values[tt.attribute] = id
			config := fmt.Sprintf(`
resource "permitio_condition_set_rule" "this" {
  user_set     = %q
  permission   = "document:read"
  resource_set = %q
  %s = true
}
`, values["user_set"], values["resource_set"], tt.flag)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{{
					Config: config, PlanOnly: true,
					ExpectError: regexp.MustCompile(`Expected a key, got an ID[\s\S]*` +
						tt.attribute + `\s+is\s+"` + id + `"[\s\S]*key\s+of\s+a\s+` +
						tt.objectType),
				}},
			})
		})
	}
}

// TestConditionSetRuleStateWithoutFlags runs, against a rule that this build
// created, what Terraform runs on a state that 1.0 wrote, at schema version 0 and
// without is_role and is_resource: the state upgrade must set both flags to false,
// the plan must keep them and replace nothing, and a refresh must read the
// upgraded state unchanged, so that a refresh-only plan reports no change.
func TestConditionSetRuleStateWithoutFlags(t *testing.T) {
	mockpermit.New(t, mockpermit.Resources, mockpermit.ConditionSets,
		mockpermit.ConditionSetRules)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{{
			Config: ruleConfig,
			Check: func(state *terraform.State) error {
				attributes := state.RootModule().
					Resources["permitio_condition_set_rule.reviewers_read_drafts"].Primary.Attributes
				return checkStateWithoutFlags(t.Context(), attributes)
			},
		}},
	})
}

// checkStateWithoutFlags upgrades, plans and refreshes, through a new provider
// server, the rule whose state has attributes, as 1.0 wrote it: version 0, with
// the flags left out.
func checkStateWithoutFlags(ctx context.Context, attributes map[string]string) error {
	server, err := providerFactories["permitio"]()
	if err != nil {
		return err
	}
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		return err
	}
	providerConfig, err := nullObject(schemas.Provider)
	if err != nil {
		return err
	}
	configured, err := server.ConfigureProvider(ctx,
		&tfprotov6.ConfigureProviderRequest{Config: &providerConfig})
	if err != nil || len(configured.Diagnostics) > 0 {
		return fmt.Errorf("configuring the provider: %v %v", err, configured.Diagnostics)
	}
	const typeName = "permitio_condition_set_rule"
	schema := schemas.ResourceSchemas[typeName]
	saved := map[string]string{}
	config := map[string]tftypes.Value{}
	for _, attribute := range schema.Block.Attributes {
		value, ok := attributes[attribute.Name]
		switch {
		case attribute.Name == "is_role" || attribute.Name == "is_resource":
			config[attribute.Name] = tftypes.NewValue(tftypes.Bool, nil)
		case !ok:
			return fmt.Errorf("the state has no %s", attribute.Name)
		case attribute.Name == "user_set" || attribute.Name == "permission" ||
			attribute.Name == "resource_set":
			saved[attribute.Name] = value
			config[attribute.Name] = tftypes.NewValue(tftypes.String, value)
		default:
			saved[attribute.Name] = value
			config[attribute.Name] = tftypes.NewValue(tftypes.String, nil)
		}
	}
	savedJSON, err := json.Marshal(saved)
	if err != nil {
		return err
	}

	upgraded, err := server.UpgradeResourceState(ctx, &tfprotov6.UpgradeResourceStateRequest{
		TypeName: typeName, Version: 0, RawState: &tfprotov6.RawState{JSON: savedJSON},
	})
	if err != nil || len(upgraded.Diagnostics) > 0 {
		return fmt.Errorf("upgrading: %v %v", err, upgraded.Diagnostics)
	}
	if err := wantFlags(upgraded.UpgradedState, schema, false); err != nil {
		return fmt.Errorf("upgraded state: %w", err)
	}
	configValue, err := tfprotov6.NewDynamicValue(schema.ValueType(),
		tftypes.NewValue(schema.ValueType(), config))
	if err != nil {
		return err
	}

	planned, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: typeName, PriorState: upgraded.UpgradedState,
		ProposedNewState: upgraded.UpgradedState, Config: &configValue,
	})
	if err != nil || len(planned.Diagnostics) > 0 {
		return fmt.Errorf("planning: %v %v", err, planned.Diagnostics)
	}
	if len(planned.RequiresReplace) > 0 {
		return fmt.Errorf("the plan replaces the rule for %v", planned.RequiresReplace)
	}
	if err := wantFlags(planned.PlannedState, schema, false); err != nil {
		return fmt.Errorf("planned state: %w", err)
	}

	read, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{
		TypeName: typeName, CurrentState: upgraded.UpgradedState,
	})
	if err != nil || len(read.Diagnostics) > 0 {
		return fmt.Errorf("refreshing: %v %v", err, read.Diagnostics)
	}
	before, err := upgraded.UpgradedState.Unmarshal(schema.ValueType())
	if err != nil {
		return err
	}
	after, err := read.NewState.Unmarshal(schema.ValueType())
	if err != nil {
		return err
	}
	if !after.Equal(before) {
		return fmt.Errorf("the refresh changed the upgraded state from %v to %v", before, after)
	}
	return nil
}

// nullObject returns a value of schema's type with every attribute null.
func nullObject(schema *tfprotov6.Schema) (tfprotov6.DynamicValue, error) {
	values := map[string]tftypes.Value{}
	for _, attribute := range schema.Block.Attributes {
		values[attribute.Name] = tftypes.NewValue(attribute.ValueType(), nil)
	}
	return tfprotov6.NewDynamicValue(schema.ValueType(),
		tftypes.NewValue(schema.ValueType(), values))
}

// wantFlags fails unless both flags of state have the value want, nil for null.
func wantFlags(state *tfprotov6.DynamicValue, schema *tfprotov6.Schema, want any) error {
	value, err := state.Unmarshal(schema.ValueType())
	if err != nil {
		return err
	}
	var object map[string]tftypes.Value
	if err := value.As(&object); err != nil {
		return err
	}
	for _, flag := range []string{"is_role", "is_resource"} {
		var got *bool
		if err := object[flag].As(&got); err != nil {
			return err
		}
		switch {
		case want == nil && got != nil:
			return fmt.Errorf("%s is %t, want null", flag, *got)
		case want != nil && (got == nil || *got != want):
			return fmt.Errorf("%s is %v, want %v", flag, got, want)
		}
	}
	return nil
}
