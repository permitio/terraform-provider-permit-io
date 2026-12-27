package provider_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

// stateWithoutAttributesCases are states that an earlier release wrote: 1.0, which
// has no attributes of a role or of an action, and 1.3, which has no type
// attributes of a resource. Each has the path of the attributes the state lacks
// and the path, under the mock's schema, that a refresh reads.
var stateWithoutAttributesCases = []struct {
	name, typeName, state, readPath string
	attributes                      *tftypes.AttributePath
}{
	{
		name: "top-level role", typeName: "permitio_role",
		state: `{"id": "` + mockpermit.ObjectID(2) + `", "key": "auditor", "name": "Auditor",
			"description": null, "permissions": [], "extends": [], "resource": null,
			"resource_id": null, "organization_id": "o", "project_id": "p",
			"environment_id": "e", "created_at": "c", "updated_at": "u"}`,
		attributes: tftypes.NewAttributePath().WithAttributeName("attributes"),
		readPath:   "/roles/auditor",
	},
	{
		name: "resource role", typeName: "permitio_role",
		state: `{"id": "` + mockpermit.ObjectID(3) + `", "key": "reader", "name": "Reader",
			"description": null, "permissions": [], "extends": [], "resource": "document",
			"resource_id": "` + mockpermit.ObjectID(1) + `", "organization_id": "o",
			"project_id": "p", "environment_id": "e", "created_at": "c", "updated_at": "u"}`,
		attributes: tftypes.NewAttributePath().WithAttributeName("attributes"),
		readPath:   "/resources/document/roles/reader",
	},
	{
		name: "resource", typeName: "permitio_resource",
		state: `{"id": "` + mockpermit.ObjectID(1) + `", "key": "document", "name": "Document",
			"urn": null, "description": null, "attributes": null,
			"actions": {"read": {"id": "a", "name": "Read", "description": null}},
			"organization_id": "o", "project_id": "p", "environment_id": "e",
			"created_at": "c", "updated_at": "u"}`,
		attributes: tftypes.NewAttributePath().WithAttributeName("actions").
			WithElementKeyString("read").WithAttributeName("attributes"),
		readPath: "/resources/document",
	},
	{
		name: "resource type attributes", typeName: "permitio_resource",
		state: `{"id": "` + mockpermit.ObjectID(4) + `", "key": "folder", "name": "Folder",
			"urn": null, "description": null, "attributes": null,
			"actions": {"read": {"id": "a", "name": "Read", "description": null,
				"attributes": null}},
			"organization_id": "o", "project_id": "p", "environment_id": "e",
			"created_at": "c", "updated_at": "u"}`,
		attributes: tftypes.NewAttributePath().WithAttributeName("type_attributes"),
		readPath:   "/resources/folder",
	},
}

// TestStateWithoutAttributes upgrades states that an earlier release wrote,
// without the attributes of a role, an action or a resource type, and refreshes
// them from the mock Permit API, where the objects have no attributes. The
// attributes must be null after both, as they are for a configuration that leaves
// them out, so the next plan is empty.
func TestStateWithoutAttributes(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles, mockpermit.ResourceRoles)
	sendToMock(t, m, http.MethodPost, "/resources", `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read"}}}`)
	sendToMock(t, m, http.MethodPost, "/roles", `{"key": "auditor", "name": "Auditor"}`)
	sendToMock(t, m, http.MethodPost, "/resources/document/roles",
		`{"key": "reader", "name": "Reader"}`)
	sendToMock(t, m, http.MethodPost, "/resources", `{"key": "folder", "name": "Folder",
		"actions": {"read": {"name": "Read"}}}`)

	server, err := providerserver.NewProtocol6WithError(provider.New("test")())()
	if err != nil {
		t.Fatalf("starting the provider: %v", err)
	}
	ctx := t.Context()
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil || hasErrors(schemas.Diagnostics) {
		t.Fatalf("GetProviderSchema: %v, %v", err, schemas.Diagnostics)
	}
	configure(t, server, schemas.Provider)

	for _, tt := range stateWithoutAttributesCases {
		t.Run(tt.name, func(t *testing.T) {
			schemaType := schemas.ResourceSchemas[tt.typeName].ValueType()
			upgraded, err := server.UpgradeResourceState(ctx,
				&tfprotov6.UpgradeResourceStateRequest{
					TypeName: tt.typeName, RawState: &tfprotov6.RawState{JSON: []byte(tt.state)},
				})
			if err != nil || hasErrors(upgraded.Diagnostics) {
				t.Fatalf("UpgradeResourceState: %v, %v", err, upgraded.Diagnostics)
			}
			wantNull(t, "the upgraded state", upgraded.UpgradedState, schemaType, tt.attributes)

			read, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{
				TypeName: tt.typeName, CurrentState: upgraded.UpgradedState,
			})
			if err != nil || hasErrors(read.Diagnostics) {
				t.Fatalf("ReadResource: %v, %v", err, read.Diagnostics)
			}
			wantNull(t, "the refreshed state", read.NewState, schemaType, tt.attributes)
			if len(m.Requests(http.MethodGet, mockSchema+tt.readPath)) != 1 {
				t.Errorf("the refresh sent no GET %s", tt.readPath)
			}
		})
	}
}

// attributesSetOutsideConfig is a top-level role, a resource role and a resource
// with an action, none of which sets attributes, as a 1.0 configuration does.
// attributes, an HCL line that may be empty, goes into each role and the action,
// and typeAttributes, another one, into the resource.
func attributesSetOutsideConfig(attributes, typeAttributes string) string {
	return fmt.Sprintf(`
resource "permitio_resource" "document" {
  key     = "document"
  name    = "Document"
  actions = { read = { name = "Read", %[1]s } }
  %[2]s
}

resource "permitio_role" "auditor" {
  key  = "auditor"
  name = "Auditor"
  %[1]s
}

resource "permitio_role" "reader" {
  key      = "reader"
  name     = "Reader"
  resource = permitio_resource.document.key
  %[1]s
}
`, attributes, typeAttributes)
}

// TestAttributesSetOutsideTerraform covers what upgrade guide entry B16 describes:
// a role, a resource role and an action that have attributes in Permit while the
// configuration has none, and a resource that has type attributes. 1.0 neither
// read nor sent the former, and 1.3 the latter. Now leaving the argument out keeps
// them: the refresh reads them into the state and the plan is empty. Setting
// jsonencode({}) plans an update whose apply sends null for each, which clears
// them.
func TestAttributesSetOutsideTerraform(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles, mockpermit.ResourceRoles)
	const (
		document = "permitio_resource.document"
		auditor  = "permitio_role.auditor"
		reader   = "permitio_role.reader"
	)
	actionAttributes := tfjsonpath.New("actions").AtMapKey("read").AtMapKey("attributes")
	roleAttributes := tfjsonpath.New("attributes")
	typeAttributes := tfjsonpath.New("type_attributes")
	factories := map[string]func() (tfprotov6.ProviderServer, error){
		"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
	}
	setOutside := []string{
		`{"attributes": {"tier": "gold"}}`,
		`{"attributes": {"team": 7}}`,
		`{"actions": {"read": {"name": "Read", "attributes": {"risk": "high"}}},
		  "type_attributes": {"owner": "docs"}}`,
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: attributesSetOutsideConfig("", "")},
			{
				PreConfig: func() {
					sendToMock(t, m, http.MethodPatch, "/roles/auditor", setOutside[0])
					sendToMock(t, m, http.MethodPatch, "/resources/document/roles/reader",
						setOutside[1])
					sendToMock(t, m, http.MethodPatch, "/resources/document", setOutside[2])
				},
				Config: attributesSetOutsideConfig("", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(document, actionAttributes,
						knownvalue.StringExact(`{"risk":"high"}`)),
					statecheck.ExpectKnownValue(document, typeAttributes,
						knownvalue.StringExact(`{"owner":"docs"}`)),
					statecheck.ExpectKnownValue(auditor, roleAttributes,
						knownvalue.StringExact(`{"tier":"gold"}`)),
					statecheck.ExpectKnownValue(reader, roleAttributes,
						knownvalue.StringExact(`{"team":7}`)),
				},
			},
			{
				Config: attributesSetOutsideConfig("attributes = jsonencode({})",
					"type_attributes = jsonencode({})"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(document, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(auditor, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(reader, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckRequests(http.MethodPatch, mockSchema+"/roles/auditor",
						setOutside[0], `{"name": "Auditor", "attributes": null}`),
					m.CheckRequests(http.MethodPatch, mockSchema+"/resources/document/roles/reader",
						setOutside[1], `{"name": "Reader", "attributes": null}`),
					m.CheckRequests(http.MethodPatch, mockSchema+"/resources/document",
						setOutside[2],
						`{"name": "Document", "attributes": null, "actions": {
						    "read": {"name": "Read", "attributes": null}},
						  "type_attributes": null}`),
				),
			},
		},
	})
}

// mockSchema is the path of the mock Permit API's schema for its environment.
const mockSchema = "/v2/schema/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID

// sendToMock sends body to path in the mock Permit API with method, under the
// schema of the mock's environment, as a change made outside Terraform.
func sendToMock(t *testing.T, m *mockpermit.Server, method, path, body string) {
	t.Helper()
	url := m.URL + mockSchema + path
	request, err := http.NewRequestWithContext(t.Context(), method, url,
		strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		answer, _ := io.ReadAll(response.Body)
		t.Fatalf("%s %s: status %d, body %s", method, path, response.StatusCode, answer)
	}
}

// configure configures the provider with a configuration that sets nothing, so it
// takes the mock Permit API's URL and key from the environment.
func configure(t *testing.T, server tfprotov6.ProviderServer, schema *tfprotov6.Schema) {
	t.Helper()
	objectType, ok := schema.ValueType().(tftypes.Object)
	if !ok {
		t.Fatalf("the provider schema is a %T, not an object", schema.ValueType())
	}
	values := map[string]tftypes.Value{}
	for name, attributeType := range objectType.AttributeTypes {
		values[name] = tftypes.NewValue(attributeType, nil)
	}
	config, err := tfprotov6.NewDynamicValue(objectType, tftypes.NewValue(objectType, values))
	if err != nil {
		t.Fatalf("encoding the provider configuration: %v", err)
	}
	response, err := server.ConfigureProvider(t.Context(),
		&tfprotov6.ConfigureProviderRequest{Config: &config})
	if err != nil || hasErrors(response.Diagnostics) {
		t.Fatalf("ConfigureProvider: %v, %v", err, response.Diagnostics)
	}
}

// wantNull fails the test unless the value at path of state, of type schemaType,
// is null. what names the state.
func wantNull(t *testing.T, what string, state *tfprotov6.DynamicValue,
	schemaType tftypes.Type, path *tftypes.AttributePath,
) {
	t.Helper()
	value, err := state.Unmarshal(schemaType)
	if err != nil {
		t.Fatalf("decoding %s: %v", what, err)
	}
	found, _, err := tftypes.WalkAttributePath(value, path)
	if err != nil {
		t.Fatalf("%s has no %s: %v", what, path, err)
	}
	if attribute, ok := found.(tftypes.Value); !ok || !attribute.IsNull() {
		t.Errorf("%s has %s = %v, want null", what, path, found)
	}
}

// hasErrors reports whether diagnostics has an error.
func hasErrors(diagnostics []*tfprotov6.Diagnostic) bool {
	for _, diagnostic := range diagnostics {
		if diagnostic.Severity == tfprotov6.DiagnosticSeverityError {
			return true
		}
	}
	return false
}
