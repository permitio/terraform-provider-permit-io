package provider

import (
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// permitID has the form of the IDs the Permit API returns: a UUID written as 32
// hex digits, without dashes. dashedPermitID is the same ID with the dashes of a
// UUID, which the API also takes.
const (
	permitID       = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60"
	dashedPermitID = "4f6c1e2a-7b3d-4c5e-9f8a-1b2c3d4e5f60"
)

// keyOnlyArguments are, by resource type, the arguments that take the key of a
// resource, role or relation and reject an ID. Developers choose those keys. The
// other arguments of these types, such as user, tenant, group, resource_instance
// and the instance's own key, accept an ID, because those keys can be UUIDs.
var keyOnlyArguments = map[string][]string{
	"permitio_relation":          {"subject_resource", "object_resource"},
	"permitio_role_derivation":   {"resource", "role", "on_resource", "to_role", "linked_by"},
	"permitio_resource_instance": {"resource"},
	"permitio_role_assignment":   {"role"},

	"permitio_resource_instance_role_assignment":       {"role", "resource"},
	"permitio_group_resource_instance_role_assignment": {"role", "resource"},
	"permitio_resource_action_group":                   {"resource"},
	// A user's own key can be a UUID, such as the ID an identity provider gives.
	"permitio_user":                       {},
	"permitio_relationship_tuple":         {"relation"},
	"permitio_group":                      {"resource_type"},
	"permitio_role_derivation_conditions": {"resource", "role"},
	// roles_to_levels takes role keys too, in a map of sets that this test does not
	// fill in; TestKeyOnlyArgumentsFailThePlan checks it.
	"permitio_elements_config": {},
	// An environment's project takes a key or an ID.
	"permitio_environment": {},
	// A group's and a user's key can be a UUID.
	"permitio_group_member":  {},
	"permitio_group_nesting": {},
	"permitio_project":       {},
	// An API key's project and environment take a key or an ID.
	"permitio_api_key": {},
	// A policy repository's project takes a key or an ID.
	"permitio_policy_repo": {},
	// An email configuration's project and environment take a key or an ID, and
	// email_provider_type is an enum, not a key.
	"permitio_email_configuration": {},
	// These types took a key or an ID in 1.0, and a minor release cannot reject what
	// 1.0 accepted: a role's and a resource set's resource still take either.
	"permitio_resource":       {},
	"permitio_role":           {},
	"permitio_user_set":       {},
	"permitio_resource_set":   {},
	"permitio_proxy_config":   {},
	"permitio_user_attribute": {},
	"permitio_tenant":         {},
	// A tenant attribute's own key, type and description reference nothing.
	"permitio_tenant_attribute": {},
	// An email template's arguments are a type, addresses and text, none a key.
	"permitio_email_template": {},
	// user_set and resource_set reject an ID only when is_role or is_resource is
	// true, which this test leaves null; TestKeyOnlyArgumentsFailThePlan checks it.
	"permitio_condition_set_rule": {},
}

// TestKeyOnlyArgumentsRejectIDs validates, through the provider's protocol server
// as Terraform does, a configuration of each resource type in keyOnlyArguments
// for each string argument it has, with that argument set to an ID and every
// other one null, for each form of ID. It checks that exactly the key-only
// arguments reject the ID, and that no other argument does.
func TestKeyOnlyArgumentsRejectIDs(t *testing.T) {
	for _, id := range []string{permitID, dashedPermitID} {
		t.Run(id, func(t *testing.T) { testKeyOnlyArgumentsRejectID(t, id) })
	}
}

func testKeyOnlyArgumentsRejectID(t *testing.T, id string) {
	server, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatalf("starting the provider server: %v", err)
	}
	schemas, err := server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatalf("reading the provider schema: %v", err)
	}

	served := slices.Sorted(maps.Keys(schemas.ResourceSchemas))
	if listed := slices.Sorted(maps.Keys(keyOnlyArguments)); !slices.Equal(listed, served) {
		t.Errorf("keyOnlyArguments lists %q, want one entry for each resource type %q",
			listed, served)
	}

	rejected, accepted := 0, 0
	for _, typeName := range slices.Sorted(maps.Keys(keyOnlyArguments)) {
		schema, ok := schemas.ResourceSchemas[typeName]
		if !ok {
			t.Errorf("the provider serves no %s", typeName)
			continue
		}
		if len(schema.Block.BlockTypes) > 0 {
			t.Fatalf("%s has blocks, which this test does not fill in", typeName)
		}
		for _, attribute := range schema.Block.Attributes {
			configurable := attribute.Required || attribute.Optional
			if !configurable || !attribute.ValueType().Is(tftypes.String) {
				continue
			}
			diagnostics := validateWithID(t, server, typeName, schema, attribute.Name, id)
			keyOnly := slices.Contains(keyOnlyArguments[typeName], attribute.Name)
			switch {
			case keyOnly && !hasError(diagnostics, "Expected a key, got an ID"):
				t.Errorf("%s.%s accepts an ID; want the error \"Expected a key, got an "+
					"ID\", got %q", typeName, attribute.Name, summaries(diagnostics))
			case !keyOnly && hasError(diagnostics, "Expected a key, got an ID"):
				t.Errorf("%s.%s rejects an ID, which can be a key there: %q",
					typeName, attribute.Name, summaries(diagnostics))
			case keyOnly:
				rejected++
			default:
				accepted++
			}
		}
	}

	wantRejected := 0
	for _, arguments := range keyOnlyArguments {
		wantRejected += len(arguments)
	}
	if rejected != wantRejected {
		t.Errorf("%d key-only arguments rejected an ID, want %d", rejected, wantRejected)
	}
	// user, tenant, group, resource_instance, the relation's, the instance's and the
	// action group's own key, name, description and attributes, the user's key, email,
	// names and attributes, a relationship tuple's subject, object and tenant, the
	// group's own key and tenant, an Elements config's key, name, type and settings,
	// the environment's project, key, name, description and custom branch name, a
	// group member's group and user, a group nesting's two groups, the project's key,
	// name, description and URN namespace, an API key's name, object type, project,
	// environment and access level, and the policy repository's project, key, URL and
	// main branch name, and the string arguments of the types that took an ID in 1.0
	// and of the condition set rule. These do not raise "Expected a key, got an ID"; a
	// tuple's subject and object still reject a bare ID, with "Invalid resource
	// instance".
	const minAccepted = 87
	if accepted < minAccepted {
		t.Errorf("DID NOT RUN: %d other arguments accepted an ID, want at least %d",
			accepted, minAccepted)
	}
}

// validateWithID asks server to validate a configuration of typeName that sets
// argument to id and leaves every other attribute null.
func validateWithID(t *testing.T, server tfprotov6.ProviderServer, typeName string,
	schema *tfprotov6.Schema, argument, id string,
) []*tfprotov6.Diagnostic {
	t.Helper()
	values := map[string]tftypes.Value{}
	for _, attribute := range schema.Block.Attributes {
		values[attribute.Name] = tftypes.NewValue(attribute.ValueType(), nil)
	}
	values[argument] = tftypes.NewValue(tftypes.String, id)
	config, err := tfprotov6.NewDynamicValue(schema.ValueType(),
		tftypes.NewValue(schema.ValueType(), values))
	if err != nil {
		t.Fatalf("encoding a %s configuration: %v", typeName, err)
	}
	response, err := server.ValidateResourceConfig(t.Context(),
		&tfprotov6.ValidateResourceConfigRequest{TypeName: typeName, Config: &config})
	if err != nil {
		t.Fatalf("validating a %s configuration: %v", typeName, err)
	}
	return response.Diagnostics
}

// hasError reports whether diagnostics has an error whose summary is summary.
func hasError(diagnostics []*tfprotov6.Diagnostic, summary string) bool {
	for _, diagnostic := range diagnostics {
		if diagnostic.Severity == tfprotov6.DiagnosticSeverityError &&
			diagnostic.Summary == summary {
			return true
		}
	}
	return false
}

// summaries returns the summary and detail of each of diagnostics.
func summaries(diagnostics []*tfprotov6.Diagnostic) []string {
	var texts []string
	for _, diagnostic := range diagnostics {
		texts = append(texts, diagnostic.Summary+": "+diagnostic.Detail)
	}
	return texts
}

// TestKeyOnlyArgumentsFailThePlan plans, with Terraform and the mock Permit API,
// one configuration of each resource type that has key-only arguments, with an ID
// in one of them, and a resource instance without a tenant. Each plan must fail
// with the error that names the argument, before the provider sends a request:
// the mock serves no Permit object, so a request fails the test.
func TestKeyOnlyArgumentsFailThePlan(t *testing.T) {
	idError := func(argument string) *regexp.Regexp {
		return regexp.MustCompile(`Expected a key, got an ID[\s\S]*` + argument +
			`\s+is\s+"` + permitID + `"`)
	}
	for _, tt := range []struct {
		name        string
		config      string
		expectError *regexp.Regexp
	}{
		{
			name: "permitio_relation",
			config: `
resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent folder"
  subject_resource = "folder"
  object_resource  = "` + permitID + `"
}
`,
			expectError: idError("object_resource"),
		},
		{
			name: "permitio_role_derivation",
			config: `
resource "permitio_role_derivation" "managers_edit_files" {
  resource    = "` + permitID + `"
  to_role     = "editor"
  on_resource = "folder"
  role        = "manager"
  linked_by   = "parent"
}
`,
			expectError: idError("resource"),
		},
		{
			name: "permitio_role_derivation_conditions",
			config: `
resource "permitio_role_derivation_conditions" "editor" {
  resource                  = "file"
  role                      = "` + permitID + `"
  no_direct_roles_on_object = true
}
`,
			expectError: idError("role"),
		},
		{
			name: "permitio_resource_instance",
			config: `
resource "permitio_resource_instance" "handbook" {
  key      = "handbook"
  resource = "` + permitID + `"
  tenant   = "acme"
}
`,
			expectError: idError("resource"),
		},
		{
			name: "permitio_role_assignment",
			config: `
resource "permitio_role_assignment" "alice_editor" {
  user   = "alice"
  role   = "` + permitID + `"
  tenant = "acme"
}
`,
			expectError: idError("role"),
		},
		{
			name: "permitio_resource_instance_role_assignment",
			config: `
resource "permitio_resource_instance_role_assignment" "alice_reads_handbook" {
  user              = "alice"
  role              = "reader"
  resource          = "` + permitID + `"
  resource_instance = "handbook"
  tenant            = "acme"
}
`,
			expectError: idError("resource"),
		},
		{
			name: "permitio_group_resource_instance_role_assignment",
			config: `
resource "permitio_group_resource_instance_role_assignment" "readers_read_handbook" {
  group             = "readers"
  role              = "` + permitID + `"
  resource          = "document"
  resource_instance = "handbook"
  tenant            = "acme"
}
`,
			expectError: idError("role"),
		},
		{
			name: "permitio_resource_action_group",
			config: `
resource "permitio_resource_action_group" "editors" {
  resource = "` + permitID + `"
  key      = "editors"
  name     = "Editors"
  actions  = ["read"]
}
`,
			expectError: idError("resource"),
		},
		{
			name: "permitio_relationship_tuple",
			config: `
resource "permitio_relationship_tuple" "reports_holds_memo" {
  subject  = "folder:reports"
  relation = "` + permitID + `"
  object   = "file:memo"
}
`,
			expectError: idError("relation"),
		},
		{
			name: "permitio_group",
			config: `
resource "permitio_group" "engineering" {
  key           = "engineering"
  tenant        = "acme"
  resource_type = "` + permitID + `"
}
`,
			expectError: idError("resource_type"),
		},
		{
			name: "permitio_elements_config",
			config: `
resource "permitio_elements_config" "users" {
  key             = "users"
  name            = "Users"
  elements_type   = "user_management"
  roles_to_levels = { LEVEL_1 = ["admin", "` + permitID + `"] }
}
`,
			expectError: idError(`roles_to_levels\["LEVEL_1"\]\[Value\("` + permitID +
				`"\)\]`),
		},
		{
			name: "permitio_condition_set_rule",
			config: `
resource "permitio_condition_set_rule" "editors_read_drafts" {
  user_set     = "` + permitID + `"
  permission   = "document:read"
  resource_set = "drafts"
  is_role      = true
}
`,
			expectError: idError("user_set"),
		},
		{
			name: "permitio_resource_instance without tenant",
			config: `
resource "permitio_resource_instance" "handbook" {
  key      = "handbook"
  resource = "document"
}
`,
			expectError: regexp.MustCompile(`The argument "tenant" is required`),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mockpermit.New(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: tt.config, PlanOnly: true, ExpectError: tt.expectError},
				},
			})
		})
	}
}

// TestKeyOnlyArgumentWithIDUnknownAtPlan applies a relation that names its
// subject resource by the id of a resource the same apply creates. The ID is
// unknown at plan, so the plan passes and the apply creates both resources; then
// Terraform validates the relation with the ID known, and the apply fails before
// the provider creates the relation.
func TestKeyOnlyArgumentWithIDUnknownAtPlan(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRelations)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_resource" "folder" {
  key     = "folder"
  name    = "Folder"
  actions = { list = { name = "List" } }
}

resource "permitio_resource" "file" {
  key     = "file"
  name    = "File"
  actions = { read = { name = "Read" } }
}

resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent folder"
  subject_resource = permitio_resource.folder.id
  object_resource  = permitio_resource.file.key
}
`,
				ExpectError: regexp.MustCompile(`Expected a key, got an ID[\s\S]*` +
					`subject_resource\s+is\s+"[0-9a-f]{32}"`),
			},
		},
	})

	if got := len(m.Requests(http.MethodPost, mockSchemaPath+"/resources")); got != 2 {
		t.Errorf("the apply created %d resources, want 2: the plan must pass while the "+
			"ID is unknown", got)
	}
	relations := mockSchemaPath + "/resources/file/relations"
	if got := len(m.Requests(http.MethodPost, relations)); got != 0 {
		t.Errorf("the apply sent %d relation creates, want none", got)
	}
}

// TestAccKeyOnlyArgumentWithKnownID runs keyOnlyArgumentWithKnownIDSteps against
// the Permit API, to show that the IDs the API returns fail the key-only check.
func TestAccKeyOnlyArgumentWithKnownID(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: keyOnlyArgumentWithKnownIDSteps(
			acctest.RandomWithPrefix(testAccKeyPrefix)),
	})
}

// TestKeyOnlyArgumentWithKnownID runs keyOnlyArgumentWithKnownIDSteps against the
// mock Permit API, which gives IDs the API's form, and checks that the provider
// sent no request to create the relation.
func TestKeyOnlyArgumentWithKnownID(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRelations)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps:                    keyOnlyArgumentWithKnownIDSteps("offline"),
	})

	relations := mockSchemaPath + "/resources/offline-file/relations"
	if got := len(m.Requests(http.MethodPost, relations)); got != 0 {
		t.Errorf("the provider sent %d relation creates, want none", got)
	}
}

// keyOnlyArgumentWithKnownIDSteps creates two resources, whose keys start with
// keyPrefix, and checks that their IDs have the form the Permit API sends, 32
// lower-case hex digits. Then it plans a relation that names its subject resource
// by the id of one of them. The ID is in the state, so it is known at plan, and
// the plan must fail with the error that names the argument and the ID.
func keyOnlyArgumentWithKnownIDSteps(keyPrefix string) []resource.TestStep {
	resources := providerConfig + fmt.Sprintf(`
resource "permitio_resource" "folder" {
  key     = "%[1]s-folder"
  name    = "Folder"
  actions = { list = { name = "List" } }
}

resource "permitio_resource" "file" {
  key     = "%[1]s-file"
  name    = "File"
  actions = { read = { name = "Read" } }
}
`, keyPrefix)
	apiIDForm := regexp.MustCompile(`^[0-9a-f]{32}$`)
	return []resource.TestStep{
		{
			Config: resources,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestMatchResourceAttr("permitio_resource.folder", "id", apiIDForm),
				resource.TestMatchResourceAttr("permitio_resource.file", "id", apiIDForm),
			),
		},
		{
			Config: resources + fmt.Sprintf(`
resource "permitio_relation" "parent" {
  key              = "%s-parent"
  name             = "Parent folder"
  subject_resource = permitio_resource.folder.id
  object_resource  = permitio_resource.file.key
}
`, keyPrefix),
			ExpectError: regexp.MustCompile(`Expected a key, got an ID[\s\S]*` +
				`subject_resource\s+is\s+"[0-9a-f]{32}"`),
		},
	}
}
