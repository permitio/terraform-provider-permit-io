package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// removedArgumentCase removes one optional string or JSON argument of a resource
// from its configuration.
type removedArgumentCase struct {
	// argument is the argument, written "<resource type>.<attribute path>" with the
	// path's parts joined by ".", as removedArgumentsSchemaFile lists it.
	argument string
	routes   []mockpermit.Routes
	// config is the configuration, with the argument in place of %s. The object
	// whose argument is removed is "<resource type>.this".
	config string
	// set is the HCL that sets the argument.
	set string
	// path and field name the update that removing the argument sends: a PATCH to
	// path whose body has field, a path of object keys and array indexes, with the
	// value want, written as JSON. method is PATCH when it is empty.
	method, path string
	field        []string
	want         string
	// keep, for an argument whose removal keeps the value Permit has, is where the
	// provider documents that, and kept is the value the state keeps for attribute.
	// Removing the argument then plans no change.
	keep, attribute, kept string
}

// removedArgumentExemptions are the optional string and JSON arguments that
// removedArgumentCases leaves out, with why.
var removedArgumentExemptions = map[string]string{
	"permitio_environment.project": "names the environment's project, not a value of " +
		"the environment; the environment tests cover leaving it out",
	"permitio_group.resource_type": "names the group's resource type, which a change " +
		"replaces; the group tests cover the default",
	"permitio_proxy_config.auth_secret.basic": "auth_secret must hold the secret that " +
		"auth_mechanism names, so removing it is a change of auth_mechanism",
	"permitio_proxy_config.auth_secret.bearer": "auth_secret must hold the secret that " +
		"auth_mechanism names, so removing it is a change of auth_mechanism",
	"permitio_relationship_tuple.tenant": "names the tuple's tenant, which a configured " +
		"change replaces; left out, it takes the instances' tenant",
	"permitio_role.resource": "names the role's resource: removing it replaces the role " +
		"with a top-level role, as TestImmutableAttributesForceReplacement checks",
	"permitio_api_key.name": "Permit cannot update an API key, so removing the name " +
		"replaces the key, as TestAPIKeyChangesReplace checks for a change",
	"permitio_api_key.project": "names what the key belongs to, which object_type " +
		"requires or forbids; TestAPIKeyConfigValidation and TestAPIKeyMoveReplaces " +
		"cover it",
	"permitio_api_key.environment": "names what the key belongs to, which object_type " +
		"requires or forbids; TestAPIKeyConfigValidation and TestAPIKeyMoveReplaces " +
		"cover it",
	"permitio_policy_repo.project": "names the repository's project: left out, it " +
		"takes the provider's project, as TestPolicyRepoFollowsTheProviderProject checks",
	"permitio_policy_repo.main_branch_name": "Permit cannot update a policy repository, " +
		"so removing the branch replaces the repository with one on main, as " +
		"TestImmutableAttributesForceReplacement checks for a change",
	"permitio_policy_repo.credentials.public_key": "Permit cannot update a policy " +
		"repository, so removing the public key replaces the repository, as " +
		"TestImmutableAttributesForceReplacement checks for a change",
}

// TestRemovedArguments removes each optional string and JSON argument of each
// resource, one at a time, from a configuration that sets it. It checks that the
// update sends the value that clears it, null for most, or that the provider keeps
// the value where its documentation says so, and that the next plan is empty.
func TestRemovedArguments(t *testing.T) {
	for _, c := range removedArgumentCases() {
		t.Run(c.argument, func(t *testing.T) {
			resourceType, _, _ := strings.Cut(c.argument, ".")
			address := resourceType + ".this"
			m := mockpermit.New(t, c.routes...)
			removed := resource.TestStep{
				Config: fmt.Sprintf(c.config, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			}
			if c.keep != "" {
				removed.ConfigPlanChecks.PreApply = []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
				}
				removed.Check = resource.TestCheckResourceAttr(address, c.attribute, c.kept)
			} else {
				method := c.method
				if method == "" {
					method = http.MethodPatch
				}
				removed.ConfigPlanChecks.PreApply = []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
				}
				removed.Check = checkLastRequestField(m, method, c.path, c.field, c.want)
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{Config: fmt.Sprintf(c.config, c.set)},
					removed,
				},
			})
		})
	}
}

// removedArgumentsSchemaFile is the provider schema snapshot, which
// TestRemovedArgumentsCoverEveryArgument reads the arguments from.
const removedArgumentsSchemaFile = "testdata/provider-schema.json"

// TestRemovedArgumentsCoverEveryArgument checks that removedArgumentCases has a case
// for each optional string and JSON argument of each resource in the provider's
// schema, or removedArgumentExemptions says why not, and names no other argument.
func TestRemovedArgumentsCoverEveryArgument(t *testing.T) {
	data, err := os.ReadFile(removedArgumentsSchemaFile)
	if err != nil {
		t.Fatalf("reading %s: %v", removedArgumentsSchemaFile, err)
	}
	var schema struct {
		Resources map[string]struct {
			Attributes map[string]schemaAttribute `json:"attributes"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatalf("decoding %s: %v", removedArgumentsSchemaFile, err)
	}
	want := map[string]bool{}
	for name, r := range schema.Resources {
		for _, argument := range optionalStringArguments(name, r.Attributes) {
			want[argument] = true
		}
	}
	got := map[string]bool{}
	for _, c := range removedArgumentCases() {
		if got[c.argument] {
			t.Errorf("removedArgumentCases has two cases for %s", c.argument)
		}
		got[c.argument] = true
	}
	for argument := range removedArgumentExemptions {
		if got[argument] {
			t.Errorf("%s has a case and an exemption", argument)
		}
		got[argument] = true
	}
	for _, argument := range slices.Sorted(maps.Keys(want)) {
		if !got[argument] {
			t.Errorf("removedArgumentCases has no case for %s, an optional string or "+
				"JSON argument: add one, or say in removedArgumentExemptions why not",
				argument)
		}
	}
	for _, argument := range slices.Sorted(maps.Keys(got)) {
		if !want[argument] {
			t.Errorf("%s is not an optional string or JSON argument of the schema",
				argument)
		}
	}
}

// schemaAttribute is an attribute of the provider schema snapshot.
type schemaAttribute struct {
	Type       string                     `json:"type"`
	Optional   bool                       `json:"optional"`
	Attributes map[string]schemaAttribute `json:"attributes"`
}

// optionalStringArguments returns the optional string arguments, JSON ones
// included, among attributes and their nested attributes, each written
// "<prefix>.<path>".
func optionalStringArguments(prefix string, attributes map[string]schemaAttribute) []string {
	var arguments []string
	for name, attribute := range attributes {
		if attribute.Attributes != nil {
			arguments = append(arguments,
				optionalStringArguments(prefix+"."+name, attribute.Attributes)...)
			continue
		}
		if attribute.Optional && attribute.Type == "string" {
			arguments = append(arguments, prefix+"."+name)
		}
	}
	return arguments
}

// checkLastRequestField returns a check that the body of the last request with
// method to path has field, a path of object keys and array indexes, with the value
// want, written as JSON.
func checkLastRequestField(m *mockpermit.Server, method, path string, field []string,
	want string,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		requests := m.Requests(method, path)
		if len(requests) == 0 {
			return fmt.Errorf("no %s request to %s", method, path)
		}
		body := requests[len(requests)-1].Body
		var value any
		if err := json.Unmarshal(body, &value); err != nil {
			return fmt.Errorf("the body of %s %s is not JSON: %w", method, path, err)
		}
		for _, key := range field {
			var ok bool
			switch container := value.(type) {
			case map[string]any:
				value, ok = container[key]
			case []any:
				index, err := strconv.Atoi(key)
				ok = err == nil && index >= 0 && index < len(container)
				if ok {
					value = container[index]
				}
			}
			if !ok {
				return fmt.Errorf("%s %s: the body %s leaves out %s", method, path, body,
					strings.Join(field, "."))
			}
		}
		got, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if string(got) != want {
			return fmt.Errorf("%s %s: %s = %s, want %s; body: %s", method, path,
				strings.Join(field, "."), got, want, body)
		}
		return nil
	}
}

// removedArgumentCases returns a case for each optional string and JSON argument of
// each resource, except those in removedArgumentExemptions.
func removedArgumentCases() []removedArgumentCase {
	const (
		resourcesPath = mockSchemaPath + "/resources"
		setsPath      = mockSchemaPath + "/condition_sets/this"
		usersPath     = mockFactsPath + "/users/this"
	)
	documentRoutes := []mockpermit.Routes{mockpermit.Resources}
	resourceConfig := `
resource "permitio_resource" "this" {
  key  = "this"
  name = "This"
  actions = {
    read = { name = "Read" }
  }
  %s
}
`
	resourceSetConfig := documentResourceConfig + `
resource "permitio_resource_set" "this" {
  key      = "this"
  name     = "This"
  resource = permitio_resource.document.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.status" = { equals = "draft" } }] }]
  })
  %s
}

resource "permitio_resource_set" "parent" {
  key      = "parent"
  name     = "Parent"
  resource = permitio_resource.document.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.kind" = { equals = "document" } }] }]
  })
}
`
	userSetConfig := `
resource "permitio_user_set" "this" {
  key  = "this"
  name = "This"
  conditions = jsonencode({
    allOf = [{ allOf = [{ "user.intern" = { equals = true } }] }]
  })
  %s
}

resource "permitio_user_set" "parent" {
  key  = "parent"
  name = "Parent"
  conditions = jsonencode({
    allOf = [{ allOf = [{ "user.employed" = { equals = true } }] }]
  })
}
`
	tenantConfig := `
resource "permitio_tenant" "this" {
  key  = "this"
  name = "This"
  %s
}
`
	userConfig := `
resource "permitio_user" "this" {
  key = "this"
  %s
}
`
	environmentConfig := `
resource "permitio_environment" "this" {
  key  = "this"
  name = "This"
  %s
}
`
	elementsPath := "/v2/elements/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/config/this"
	environmentPath := "/v2/projects/" + mockpermit.ProjectID + "/envs/" + mockpermit.ObjectID(1)
	actionGroupConfig := documentResourceConfig + `
resource "permitio_resource_action_group" "this" {
  resource = permitio_resource.document.key
  key      = "this"
  name     = "This"
  actions  = ["read"]
  %s
}
`
	elementsConfig := `
resource "permitio_role" "admin" {
  key  = "admin"
  name = "Admin"
}

resource "permitio_elements_config" "this" {
  key             = "this"
  name            = "This"
  elements_type   = "user_management"
  roles_to_levels = { LEVEL_1 = [permitio_role.admin.key] }
  %s
}
`
	projectConfig := `
resource "permitio_project" "this" {
  key  = "this"
  name = "This"
  %s
}
`
	proxyConfig := documentResourceConfig + `
resource "permitio_proxy_config" "this" {
  key            = "this"
  name           = "This"
  auth_mechanism = "Bearer"
  auth_secret    = { bearer = "token" }
  mapping_rules = [{
    url         = "https://api.example.com/documents"
    http_method = "get"
    resource    = permitio_resource.document.key
    %s
  }]
}
`
	return []removedArgumentCase{
		{
			argument: "permitio_elements_config.settings",
			routes:   []mockpermit.Routes{mockpermit.Roles, mockpermit.ElementsConfigs},
			config:   elementsConfig,
			set:      `settings = jsonencode({ configureType = "RBAC" })`,
			path:     elementsPath,
			field:    []string{"settings"},
			want:     `{}`,
		},
		{
			argument: "permitio_elements_config.webhook.bearer_token",
			routes:   []mockpermit.Routes{mockpermit.Roles, mockpermit.ElementsConfigs},
			config: fmt.Sprintf(elementsConfig, `webhook = {
    url = "https://hooks.example.com/users"
    %s
  }`),
			set:   `bearer_token = "secret"`,
			path:  elementsPath,
			field: []string{"webhook", "bearer_token"},
			want:  `null`,
		},
		{
			argument: "permitio_environment.custom_branch_name",
			routes:   []mockpermit.Routes{mockpermit.Environments},
			config:   environmentConfig,
			set:      `custom_branch_name = "staging"`,
			path:     environmentPath,
			field:    []string{"custom_branch_name"},
			want:     `null`,
		},
		{
			argument: "permitio_environment.description",
			routes:   []mockpermit.Routes{mockpermit.Environments},
			config:   environmentConfig,
			set:      `description = "Staging"`,
			path:     environmentPath,
			field:    []string{"description"},
			want:     `null`,
		},
		{
			argument: "permitio_project.description",
			routes:   []mockpermit.Routes{mockpermit.Projects},
			config:   projectConfig,
			set:      `description = "Invoices"`,
			path:     "/v2/projects/this",
			field:    []string{"description"},
			want:     `null`,
		},
		{
			argument:  "permitio_project.urn_namespace",
			routes:    []mockpermit.Routes{mockpermit.Projects},
			config:    projectConfig,
			set:       `urn_namespace = "billing-eu"`,
			keep:      "its description: removing it keeps the namespace the project has",
			attribute: "urn_namespace",
			kept:      "billing-eu",
		},
		{
			argument: "permitio_proxy_config.mapping_rules.action",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ProxyConfigs,
			},
			config: proxyConfig,
			set:    `action = "read"`,
			path:   mockFactsPath + "/proxy_configs/this",
			// The update deletes the rule and adds it again without the action.
			field: []string{"mapping_rules", "1"},
			want: `{"http_method":"get","resource":"document",` +
				`"url":"https://api.example.com/documents"}`,
		},
		{
			argument: "permitio_proxy_config.mapping_rules.url_type",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ProxyConfigs,
			},
			config: proxyConfig,
			set:    `url_type = "regex"`,
			path:   mockFactsPath + "/proxy_configs/this",
			// The update deletes the rule and adds it again without the url_type.
			field: []string{"mapping_rules", "1"},
			want: `{"http_method":"get","resource":"document",` +
				`"url":"https://api.example.com/documents"}`,
		},
		{
			argument: "permitio_relation.description",
			routes:   []mockpermit.Routes{mockpermit.Resources, mockpermit.ResourceRelations},
			config: folderAndFileConfig + `
resource "permitio_relation" "this" {
  key              = "this"
  name             = "This"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.file.key
  %s
}
`,
			set:       `description = "Folder of the file"`,
			keep:      "its description: leaving it out keeps the one in Permit",
			attribute: "description",
			kept:      "Folder of the file",
		},
		{
			argument: "permitio_resource.actions.attributes",
			routes:   documentRoutes,
			config: `
resource "permitio_resource" "this" {
  key  = "this"
  name = "This"
  actions = {
    read = {
      name = "Read"
      %s
    }
  }
}
`,
			set:       `attributes = jsonencode({ risk = "low" })`,
			keep:      "its description: leaving it out keeps the attributes Permit holds",
			attribute: "actions.read.attributes",
			kept:      `{"risk":"low"}`,
		},
		{
			argument: "permitio_resource.actions.description",
			routes:   documentRoutes,
			config: `
resource "permitio_resource" "this" {
  key  = "this"
  name = "This"
  actions = {
    read = {
      name = "Read"
      %s
    }
  }
}
`,
			set:   `description = "Read it"`,
			path:  resourcesPath + "/this",
			field: []string{"actions", "read", "description"},
			want:  `null`,
		},
		{
			argument: "permitio_resource.attributes.description",
			routes:   documentRoutes,
			config: fmt.Sprintf(resourceConfig, `attributes = {
    pages = {
      type = "number"
      %s
    }
  }`),
			set:   `description = "Page count"`,
			path:  resourcesPath + "/this",
			field: []string{"attributes", "pages", "description"},
			want:  `null`,
		},
		{
			argument:  "permitio_resource.description",
			routes:    documentRoutes,
			config:    resourceConfig,
			set:       `description = "A document"`,
			keep:      "B11 in the upgrade guide: an unset description is left out of requests",
			attribute: "description",
			kept:      "A document",
		},
		{
			argument:  "permitio_resource.type_attributes",
			routes:    documentRoutes,
			config:    resourceConfig,
			set:       `type_attributes = jsonencode({ tier = "gold" })`,
			keep:      "its description: leaving it out keeps the type attributes Permit holds",
			attribute: "type_attributes",
			kept:      `{"tier":"gold"}`,
		},
		{
			argument:  "permitio_resource.urn",
			routes:    documentRoutes,
			config:    resourceConfig,
			set:       `urn = "prn:this"`,
			keep:      "B11 in the upgrade guide: an unset urn is left out of requests",
			attribute: "urn",
			kept:      "prn:this",
		},
		{
			argument: "permitio_resource_action_group.attributes",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceActionGroups,
			},
			config: actionGroupConfig,
			set:    `attributes = jsonencode({ tier = "gold" })`,
			path:   resourcesPath + "/document/action_groups/this",
			field:  []string{"attributes"},
			want:   `null`,
		},
		{
			argument: "permitio_resource_action_group.description",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceActionGroups,
			},
			config: actionGroupConfig,
			set:    `description = "Edit documents"`,
			path:   resourcesPath + "/document/action_groups/this",
			field:  []string{"description"},
			want:   `null`,
		},
		{
			argument: "permitio_resource_instance.attributes",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.Tenants, mockpermit.ResourceInstances,
			},
			config: documentResourceConfig + acmeTenantConfig + `
resource "permitio_resource_instance" "this" {
  key      = "this"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.acme.key
  %s
}
`,
			set:   `attributes = jsonencode({ pages = 12 })`,
			path:  mockFactsPath + "/resource_instances/document:this",
			field: []string{"attributes"},
			want:  `{}`,
		},
		{
			argument: "permitio_resource_set.description",
			routes:   []mockpermit.Routes{mockpermit.Resources, mockpermit.ConditionSets},
			config:   resourceSetConfig,
			set:      `description = "Drafts"`,
			path:     setsPath,
			field:    []string{"description"},
			want:     `""`,
		},
		{
			argument: "permitio_resource_set.parent_id",
			routes:   []mockpermit.Routes{mockpermit.Resources, mockpermit.ConditionSets},
			config:   resourceSetConfig,
			set:      `parent_id = permitio_resource_set.parent.id`,
			path:     setsPath,
			field:    []string{"parent_id"},
			want:     `null`,
		},
		{
			argument: "permitio_role.attributes",
			routes:   []mockpermit.Routes{mockpermit.Roles},
			config: `
resource "permitio_role" "this" {
  key  = "this"
  name = "This"
  %s
}
`,
			set:       `attributes = jsonencode({ tier = "gold" })`,
			keep:      "its description: leaving it out keeps the attributes Permit holds",
			attribute: "attributes",
			kept:      `{"tier":"gold"}`,
		},
		{
			argument: "permitio_role.description",
			routes:   []mockpermit.Routes{mockpermit.Roles},
			config: `
resource "permitio_role" "this" {
  key  = "this"
  name = "This"
  %s
}
`,
			set:       `description = "Reads everything"`,
			keep:      "B11 in the upgrade guide: an unset description is left out of requests",
			attribute: "description",
			kept:      "Reads everything",
		},
		{
			argument: "permitio_tenant.attributes",
			routes:   []mockpermit.Routes{mockpermit.Tenants},
			config:   tenantConfig,
			set:      `attributes = jsonencode({ tier = "gold" })`,
			path:     mockFactsPath + "/tenants/this",
			field:    []string{"attributes"},
			want:     `{}`,
		},
		{
			argument:  "permitio_tenant.description",
			routes:    []mockpermit.Routes{mockpermit.Tenants},
			config:    tenantConfig,
			set:       `description = "A customer"`,
			keep:      "B11 in the upgrade guide: an unset description is left out of requests",
			attribute: "description",
			kept:      "A customer",
		},
		{
			argument: "permitio_user.attributes",
			routes:   []mockpermit.Routes{mockpermit.Users},
			config:   userConfig,
			set:      `attributes = jsonencode({ team = "infra" })`,
			path:     usersPath,
			field:    []string{"attributes"},
			want:     `{}`,
		},
		{
			argument: "permitio_user.email",
			routes:   []mockpermit.Routes{mockpermit.Users},
			config:   userConfig,
			set:      `email = "this@example.com"`,
			path:     usersPath,
			field:    []string{"email"},
			want:     `null`,
		},
		{
			argument: "permitio_user.first_name",
			routes:   []mockpermit.Routes{mockpermit.Users},
			config:   userConfig,
			set:      `first_name = "Ada"`,
			path:     usersPath,
			field:    []string{"first_name"},
			want:     `null`,
		},
		{
			argument: "permitio_user.last_name",
			routes:   []mockpermit.Routes{mockpermit.Users},
			config:   userConfig,
			set:      `last_name = "Lovelace"`,
			path:     usersPath,
			field:    []string{"last_name"},
			want:     `null`,
		},
		{
			argument: "permitio_tenant_attribute.description",
			routes:   []mockpermit.Routes{mockpermit.TenantAttributes},
			config: `
resource "permitio_tenant_attribute" "this" {
  key  = "this"
  type = "string"
  %s
}
`,
			set:       `description = "Plan"`,
			keep:      "its description: leaving it out keeps the current description",
			attribute: "description",
			kept:      "Plan",
		},
		{
			argument: "permitio_user_attribute.description",
			routes:   []mockpermit.Routes{mockpermit.ResourceAttributes},
			config: `
resource "permitio_user_attribute" "this" {
  key  = "this"
  type = "string"
  %s
}
`,
			set:       `description = "Team"`,
			keep:      "its description: leaving it out keeps the current description",
			attribute: "description",
			kept:      "Team",
		},
		{
			argument: "permitio_user_set.description",
			routes:   []mockpermit.Routes{mockpermit.ConditionSets},
			config:   userSetConfig,
			set:      `description = "Interns"`,
			path:     setsPath,
			field:    []string{"description"},
			want:     `""`,
		},
		{
			argument: "permitio_user_set.parent_id",
			routes:   []mockpermit.Routes{mockpermit.ConditionSets},
			config:   userSetConfig,
			set:      `parent_id = permitio_user_set.parent.id`,
			path:     setsPath,
			field:    []string{"parent_id"},
			want:     `null`,
		},
	}
}
