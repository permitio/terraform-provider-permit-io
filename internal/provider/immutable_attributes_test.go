package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// immutableAttributesCase is a resource type with attributes the Permit API cannot
// change in place, while it updates the others: a key names the object in the
// update URL, and a PATCH cannot move a resource set, a role or a resource instance
// to another resource or tenant.
type immutableAttributesCase struct {
	resourceType string
	routes       []mockpermit.Routes
	// config returns the objects the resource under test refers to, and that
	// resource, named "this", with its attributes set from values.
	config func(values map[string]string) string
	// base are the attribute values of the first step.
	base map[string]string
	// changes are the values each later step sets, one immutable attribute at a
	// time.
	changes []attributeChange
	// destroyKeeps are the objects the mock still holds after destroy, for a resource
	// type whose object the API has no delete for, such as an email configuration.
	destroyKeeps []string
}

// TestImmutableAttributesForceReplacement changes each attribute the Permit API
// cannot change in place, one at a time, and checks that Terraform plans to
// replace the object and that the apply against the mock gives it the new value.
func TestImmutableAttributesForceReplacement(t *testing.T) {
	for _, c := range immutableAttributesCases() {
		t.Run(c.resourceType, func(t *testing.T) {
			m := mockpermit.New(t, c.routes...)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             m.CheckStored(c.destroyKeeps...),
				Steps: replacementSteps(c.resourceType, c.config, c.base,
					c.changes),
			})
		})
	}
}

func immutableAttributesCases() []immutableAttributesCase {
	return []immutableAttributesCase{
		{
			resourceType: "permitio_resource",
			routes:       []mockpermit.Routes{mockpermit.Resources},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_resource" "this" {
  key  = %q
  name = "Document"
  actions = {
    read = { name = "Read" }
  }
}
`, v["key"])
			},
			base:    map[string]string{"key": "document"},
			changes: []attributeChange{{"key", "file"}},
		},
		{
			resourceType: "permitio_user_set",
			routes:       []mockpermit.Routes{mockpermit.ConditionSets},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_user_set" "this" {
  key  = %q
  name = "Reviewers"
  conditions = jsonencode({
    allOf = [{ allOf = [{ "subject.team" = { equals = "review" } }] }]
  })
}
`, v["key"])
			},
			base:    map[string]string{"key": "reviewers"},
			changes: []attributeChange{{"key", "editors"}},
		},
		{
			resourceType: "permitio_resource_set",
			routes:       []mockpermit.Routes{mockpermit.Resources, mockpermit.ConditionSets},
			config: func(v map[string]string) string {
				return documentAndFolderConfig + fmt.Sprintf(`
resource "permitio_resource_set" "this" {
  key      = %q
  name     = "Drafts"
  resource = permitio_resource.%s.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.status" = { equals = "draft" } }] }]
  })
}
`, v["key"], v["resource"])
			},
			base: map[string]string{"key": "drafts", "resource": "document"},
			changes: []attributeChange{
				{"key", "unpublished"}, {"resource", "folder"},
			},
		},
		{
			resourceType: "permitio_proxy_config",
			routes:       []mockpermit.Routes{mockpermit.ProxyConfigs},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_proxy_config" "this" {
  key            = %q
  name           = "Billing API"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = "example-bearer-token"
  }
  mapping_rules = [
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
    },
  ]
}
`, v["key"])
			},
			base:    map[string]string{"key": "billing"},
			changes: []attributeChange{{"key", "payments"}},
		},
		{
			resourceType: "permitio_tenant_attribute",
			routes:       []mockpermit.Routes{mockpermit.TenantAttributes},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_tenant_attribute" "this" {
  key  = %q
  type = "string"
}
`, v["key"])
			},
			base:    map[string]string{"key": "tier"},
			changes: []attributeChange{{"key", "plan"}},
		},
		{
			resourceType: "permitio_user_attribute",
			routes:       []mockpermit.Routes{mockpermit.ResourceAttributes},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_user_attribute" "this" {
  key  = %q
  type = "string"
}
`, v["key"])
			},
			base:    map[string]string{"key": "department"},
			changes: []attributeChange{{"key", "team"}},
		},
		{
			resourceType: "permitio_resource_action_group",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceActionGroups,
			},
			config: func(v map[string]string) string {
				action := map[string]string{"document": "read", "folder": "list"}[v["resource"]]
				return documentAndFolderConfig + fmt.Sprintf(`
resource "permitio_resource_action_group" "this" {
  resource = permitio_resource.%s.key
  key      = %q
  name     = "Editors"
  actions  = [%q]
}
`, v["resource"], v["key"], action)
			},
			base: map[string]string{"key": "editors", "resource": "document"},
			changes: []attributeChange{
				{"key", "writers"}, {"resource", "folder"},
			},
		},
		{
			resourceType: "permitio_user",
			routes:       []mockpermit.Routes{mockpermit.Users},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_user" "this" {
  key   = %q
  email = "ci@example.com"
}
`, v["key"])
			},
			base:    map[string]string{"key": "ci-bot"},
			changes: []attributeChange{{"key", "release-bot"}},
		},
		{
			resourceType: "permitio_role_derivation_conditions",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.ResourceRelations,
				mockpermit.ImplicitGrants, mockpermit.RoleDerivationConditions,
			},
			config: derivationConditionsConfig,
			base:   map[string]string{"resource": "file", "role": "editor"},
			// The role changes first, so the resource change moves the conditions to a
			// role of another resource.
			changes: []attributeChange{{"role", "viewer"}, {"resource", "note"}},
		},
		{
			resourceType: "permitio_elements_config",
			routes:       []mockpermit.Routes{mockpermit.ElementsConfigs},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_elements_config" "this" {
  key           = %q
  name          = "Users"
  elements_type = %q
}
`, v["key"], v["elements_type"])
			},
			base: map[string]string{"key": "users", "elements_type": "user_management"},
			changes: []attributeChange{
				{"key", "people"}, {"elements_type", "audit_log"},
			},
		},
		{
			// ModifyPlan, not a plan modifier in the schema, replaces an environment
			// whose project changes.
			resourceType: "permitio_environment",
			routes:       []mockpermit.Routes{mockpermit.Environments},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_environment" "this" {
  project = %q
  key     = %q
  name    = "Staging"
}
`, v["project"], v["key"])
			},
			base: map[string]string{"project": mockpermit.ProjectKey, "key": "staging"},
			changes: []attributeChange{
				{"key", "stage"}, {"project", mockpermit.OtherProjectKey},
			},
		},
		{
			resourceType: "permitio_project",
			routes:       []mockpermit.Routes{mockpermit.Projects},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_project" "this" {
  key           = %q
  name          = "Billing"
  urn_namespace = %q
}
`, v["key"], v["urn_namespace"])
			},
			base: map[string]string{"key": "billing", "urn_namespace": "billing"},
			changes: []attributeChange{
				{"key", "payments"}, {"urn_namespace", "billing-eu"},
			},
		},
		{
			// Every argument of an API key forces replacement, but a change of
			// project or environment between the key and the ID of the same one
			// updates only the state, so Update does not fail like a replace-only
			// resource's.
			resourceType: "permitio_api_key",
			routes:       []mockpermit.Routes{mockpermit.APIKeys, mockpermit.Environments},
			config: func(v map[string]string) string {
				// Only a key of an environment takes environment, so the change of
				// object_type to project removes it too.
				environment := ""
				if v["object_type"] == "env" {
					environment = fmt.Sprintf("  environment  = %q\n", v["environment"])
				}
				return fmt.Sprintf(`
resource "permitio_environment" "other" {
  project = %q
  key     = %q
  name    = "Other"
}

resource "permitio_api_key" "this" {
  name         = %q
  object_type  = %q
  project      = %q
%s  access_level = %q
  depends_on   = [permitio_environment.other]
}
`, mockpermit.OtherProjectKey, mockpermit.OtherEnvironmentKey, v["name"],
					v["object_type"], v["project"], environment, v["access_level"])
			},
			base: map[string]string{
				"name": "ci", "object_type": "env", "project": mockpermit.ProjectKey,
				"environment": mockpermit.EnvironmentKey, "access_level": "read",
			},
			// The other environment's key names an environment of the mock's
			// project and of the other project, which the configuration creates.
			changes: []attributeChange{
				{"name", "build"}, {"access_level", "write"},
				{"environment", mockpermit.OtherEnvironmentKey},
				{"project", mockpermit.OtherProjectKey}, {"object_type", "project"},
			},
		},
		{
			// The API cannot update a policy repository. ModifyPlan, not a plan
			// modifier in the schema, replaces one whose project changes.
			resourceType: "permitio_policy_repo",
			routes:       []mockpermit.Routes{mockpermit.PolicyRepos},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_policy_repo" "this" {
  project                 = %q
  key                     = %q
  url                     = %q
  main_branch_name        = %q
  activate_when_validated = %s
  credentials = {
    username    = %q
    private_key = %q
    public_key  = %q
  }
}
`, v["project"], v["key"], v["url"], v["main_branch_name"], v["activate_when_validated"],
					v["credentials.username"], v["credentials.private_key"],
					v["credentials.public_key"])
			},
			base: map[string]string{ //nolint:gosec // G101: placeholders the mock takes.
				"project": mockpermit.ProjectKey, "key": "policies",
				"url": "git@github.com:acme/policies.git", "main_branch_name": "main",
				"activate_when_validated": "false", "credentials.username": "git",
				"credentials.private_key": "first key", "credentials.public_key": "ssh-ed25519 A",
			},
			changes: []attributeChange{
				{"key", "rules"}, {"url", "git@github.com:acme/rules.git"},
				{"main_branch_name", "release"}, {"activate_when_validated", "true"},
				{"credentials.username", "deploy"}, {"credentials.private_key", "second key"},
				{"credentials.public_key", "ssh-ed25519 B"},
				{"project", mockpermit.OtherProjectKey},
			},
		},
		{
			resourceType: "permitio_role",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.Roles, mockpermit.ResourceRoles,
			},
			config: func(v map[string]string) string {
				scope := ""
				if v["resource"] != "" {
					scope = fmt.Sprintf("  resource    = permitio_resource.%s.key\n", v["resource"])
				}
				return documentAndFolderConfig + fmt.Sprintf(`
resource "permitio_role" "this" {
  key         = %q
  name        = "Editor"
  permissions = []
  extends     = []
%s}
`, v["key"], scope)
			},
			base: map[string]string{"key": "editor", "resource": ""},
			// The role starts top-level, becomes a document role, then a folder role.
			changes: []attributeChange{
				{"key", "writer"}, {"resource", "document"}, {"resource", "folder"},
			},
		},
		{
			resourceType: "permitio_tenant",
			routes:       []mockpermit.Routes{mockpermit.Tenants},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_tenant" "this" {
  key  = %q
  name = "Acme"
}
`, v["key"])
			},
			base:    map[string]string{"key": "acme"},
			changes: []attributeChange{{"key", "globex"}},
		},
		{
			resourceType: "permitio_resource_instance",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.Tenants, mockpermit.ResourceInstances,
			},
			config: func(v map[string]string) string {
				return documentAndFolderConfig + tenantsConfig + fmt.Sprintf(`
resource "permitio_resource_instance" "this" {
  key      = %q
  resource = permitio_resource.%s.key
  tenant   = permitio_tenant.%s.key
}
`, v["key"], v["resource"], v["tenant"])
			},
			base: map[string]string{"key": "handbook", "resource": "document", "tenant": "acme"},
			changes: []attributeChange{
				{"key", "guide"}, {"resource", "folder"}, {"tenant", "globex"},
			},
		},
		{
			// The template type names the template in the URL, so changing it
			// replaces the resource. The API has no delete, so the destroy at the end
			// sends no request and leaves the template in the mock, which CheckEmpty
			// ignores because the mock does not count email templates.
			resourceType: "permitio_email_template",
			routes:       []mockpermit.Routes{mockpermit.EmailTemplates},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_email_template" "this" {
  template_type = %q
  from_address  = "noreply@example.com"
  redirect_to   = "https://app.example.com"
  url_ttl       = "3600"
  subject       = "Welcome"
  messages      = { test_email = "Hello" }
}
`, v["template_type"])
			},
			base:    map[string]string{"template_type": "user_management"},
			changes: []attributeChange{{"template_type", "approval_flows"}},
		},
		{
			// Only project_id and environment_id force replacement; the provider type
			// and its block update in place, so an email configuration is not
			// replace-only. The project and environment each change between the ID and
			// the key of the same one, which the mock takes and which forces
			// replacement. The API has no delete, so the configuration stays in the
			// mock after destroy.
			resourceType: "permitio_email_configuration",
			routes:       []mockpermit.Routes{mockpermit.EmailConfigurations},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_email_configuration" "this" {
  project_id          = %q
  environment_id      = %q
  email_provider_type = "smtp"
  smtp = {
    host         = "smtp.example.com"
    port         = 587
    username     = "mailer"
    password     = "smtp-pass-fake"
    from_address = "noreply@example.com"
  }
}
`, v["project_id"], v["environment_id"])
			},
			base: map[string]string{
				"project_id": mockpermit.ProjectID, "environment_id": mockpermit.EnvironmentID,
			},
			changes: []attributeChange{
				{"project_id", mockpermit.ProjectKey},
				{"environment_id", mockpermit.EnvironmentKey},
			},
			destroyKeeps: []string{"email_configurations/config"},
		},
	}
}

// derivationConditionsConfig returns the folder resource with a manager role; the
// file and note resources, each with editor and viewer roles, a parent relation
// from folder and a derivation that grants each role to folder managers; and the
// conditions of the role v names.
func derivationConditionsConfig(v map[string]string) string {
	var config strings.Builder
	config.WriteString(`
resource "permitio_resource" "folder" {
  key     = "folder"
  name    = "Folder"
  actions = {
    list = { name = "List" }
  }
}

resource "permitio_role" "folder_manager" {
  key         = "manager"
  name        = "Manager"
  resource    = permitio_resource.folder.key
  permissions = ["list"]
  extends     = []
}
`)
	var derivations []string
	for _, object := range []string{"file", "note"} {
		fmt.Fprintf(&config, `
resource "permitio_resource" "%[1]s" {
  key     = %[1]q
  name    = %[1]q
  actions = {
    read = { name = "Read" }
  }
}

resource "permitio_relation" "%[1]s_parent" {
  key              = "parent"
  name             = "Parent"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.%[1]s.key
}
`, object)
		for _, roleKey := range []string{"editor", "viewer"} {
			fmt.Fprintf(&config, `
resource "permitio_role" "%[1]s_%[2]s" {
  key         = %[2]q
  name        = %[2]q
  resource    = permitio_resource.%[1]s.key
  permissions = ["read"]
  extends     = []
}

resource "permitio_role_derivation" "%[1]s_%[2]s" {
  resource    = permitio_resource.%[1]s.key
  to_role     = permitio_role.%[1]s_%[2]s.key
  on_resource = permitio_resource.folder.key
  role        = permitio_role.folder_manager.key
  linked_by   = permitio_relation.%[1]s_parent.key
}
`, object, roleKey)
			derivations = append(derivations, "permitio_role_derivation."+object+"_"+roleKey)
		}
	}
	fmt.Fprintf(&config, `
resource "permitio_role_derivation_conditions" "this" {
  resource                  = %q
  role                      = %q
  no_direct_roles_on_object = true

  depends_on = [%s]
}
`, v["resource"], v["role"], strings.Join(derivations, ", "))
	return config.String()
}

// documentAndFolderConfig is two resources that resource sets and relations refer
// to.
const documentAndFolderConfig = `
resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read = { name = "Read" }
  }
}

resource "permitio_resource" "folder" {
  key  = "folder"
  name = "Folder"
  actions = {
    list = { name = "List" }
  }
}
`
