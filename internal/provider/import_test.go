package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// importCase is how the object of a deleted object case is imported.
type importCase struct {
	// id is the import ID of the object at the case's address.
	id string
	// identifier is the attribute ImportStateVerify finds the imported object by,
	// for a resource type that has no id attribute.
	identifier string
	// verifyIgnore are the attributes that the API never returns, which an import
	// leaves out of the state.
	verifyIgnore []string
}

// importCases returns how to import the object of each deleted object case, by
// case name. Read fills every attribute from the API, the proxy config's secret
// included, since the mock returns the secret unmasked, as the API does only to an
// API key that may update the proxy config. Only a policy repository's private
// key, which the API always masks, is left out.
func importCases() map[string]importCase {
	return map[string]importCase{
		"resource":           {id: "document"},
		"role":               {id: "admin"},
		"user set":           {id: "reviewers"},
		"resource set":       {id: "drafts"},
		"condition set rule": {id: "reviewers,document:read,drafts"},
		"proxy config":       {id: "billing"},
		"relation":           {id: "file:parent"},
		// A role derivation has no ID of its own in the API, and no id attribute.
		"role derivation": {
			id: "file:editor:folder:manager:parent", identifier: "to_role",
		},
		"tenant":                                  {id: "acme"},
		"user attribute":                          {id: "department"},
		"tenant attribute":                        {id: "tier"},
		"role assignment":                         {id: "alice:editor:acme"},
		"resource instance":                       {id: "document:handbook"},
		"resource instance role assignment":       {id: "alice:reader:document:handbook:acme"},
		"group resource instance role assignment": {id: "readers:reader:document:handbook:acme"},
		"resource action group":                   {id: "document:editors"},
		"user":                                    {id: "ci-bot"},
		"relationship tuple":                      {id: "folder:reports:parent:file:memo"},
		"group":                                   {id: "engineering"},
		// The conditions have no ID of their own in the API, and no id attribute.
		"role derivation conditions": {id: "file:editor", identifier: "role"},
		"Elements config":            {id: "users"},
		"environment":                {id: "staging"},
		"group member":               {id: "engineering:alice"},
		"group nesting":              {id: "engineering:platform"},
		"project":                    {id: "billing"},
		"API key":                    {id: mockpermit.ObjectID(1)},
		"policy repository": {
			id:           mockpermit.ProjectID + ":policies",
			verifyIgnore: []string{"credentials.private_key"},
		},
		// The SMTP password, which the API never returns, is left out of the import.
		"email configuration": {
			id:           mockpermit.ProjectID + ":" + mockpermit.EnvironmentID,
			verifyIgnore: []string{"smtp.password"},
		},
	}
}

// TestImportEveryResource creates the object of each deleted object case, which
// has one case for each resource type, imports it with terraform import into an
// empty state, and checks that the imported state has the same attributes as the
// state the create left.
func TestImportEveryResource(t *testing.T) {
	cases := deletedObjectCases()
	imports := importCases()
	if len(imports) != len(cases) {
		t.Errorf("there are %d import cases and %d deleted object cases, want one import "+
			"case for each", len(imports), len(cases))
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			imported, ok := imports[c.name]
			if !ok {
				t.Fatalf("no import case for %s", c.name)
			}
			m := mockpermit.New(t, c.routes...)
			c.setup(m)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             m.CheckStored(c.afterDestroy()...),
				Steps: []resource.TestStep{
					{
						Config: c.config,
						Check:  checkMockHolds(m, c.stored),
					},
					{
						ResourceName:                         c.address,
						ImportState:                          true,
						ImportStateId:                        imported.id,
						ImportStateVerify:                    true,
						ImportStateVerifyIdentifierAttribute: imported.identifier,
						ImportStateVerifyIgnore:              imported.verifyIgnore,
					},
				},
			})
		})
	}
}

// TestImportRejectsMalformedIDs imports each resource type with IDs that have too
// few or too many parts, or an empty part, and checks that the import fails with
// an error that gives the format of the type's import ID.
func TestImportRejectsMalformedIDs(t *testing.T) {
	keyFormat := `Expected an import ID in the format "key", got ""`
	cases := map[string]struct {
		ids    []string
		format string
	}{
		"permitio_resource":         {ids: []string{""}, format: keyFormat},
		"permitio_user_set":         {ids: []string{""}, format: keyFormat},
		"permitio_resource_set":     {ids: []string{""}, format: keyFormat},
		"permitio_proxy_config":     {ids: []string{""}, format: keyFormat},
		"permitio_tenant":           {ids: []string{""}, format: keyFormat},
		"permitio_user_attribute":   {ids: []string{""}, format: keyFormat},
		"permitio_tenant_attribute": {ids: []string{""}, format: keyFormat},
		"permitio_user":             {ids: []string{""}, format: keyFormat},
		"permitio_elements_config":  {ids: []string{""}, format: keyFormat},
		"permitio_email_template": {
			ids:    []string{""},
			format: `Expected an import ID in the format "template_type", got ""`,
		},
		"permitio_relation": {
			ids:    []string{"", "file", "file:parent:x", ":parent", "file:"},
			format: `"object_resource:key"`,
		},
		"permitio_role_derivation": {
			ids: []string{
				"file:editor:folder:manager", "file:editor:folder:manager:parent:x",
				"file::folder:manager:parent", "file:editor:folder:manager:",
			},
			format: `"resource:to_role:on_resource:role:linked_by"`,
		},
		"permitio_role_assignment": {
			ids:    []string{"alice:editor", "alice:editor:acme:x", "alice::acme", ":editor:acme"},
			format: `"user:role:tenant"`,
		},
		"permitio_resource_instance_role_assignment": {
			ids: []string{
				"alice:reader:document:acme", "alice:reader:document:handbook:acme:x",
				"alice:reader:document::acme",
			},
			format: `"user:role:resource:resource_instance:tenant"`,
		},
		"permitio_group_resource_instance_role_assignment": {
			ids: []string{
				"readers:reader:document:acme", "readers:reader:document:handbook:acme:x",
				"readers:reader::handbook:acme",
			},
			format: `"group:role:resource:resource_instance:tenant"`,
		},
		"permitio_resource_action_group": {
			ids:    []string{"", "document", "document:editors:x", ":editors", "document:"},
			format: `"resource:key"`,
		},
		"permitio_relationship_tuple": {
			ids: []string{
				"folder:reports:parent:file", "folder:reports:parent:file:memo:x",
				"folder::parent:file:memo", "folder:reports:parent:file:",
			},
			format: `"subject_resource:subject_instance:relation:object_resource:object_instance"`,
		},
		"permitio_group": {
			ids:    []string{"", "group:engineering:x", ":engineering", "group:"},
			format: `"key" or "resource_type:key"`,
		},
		"permitio_role_derivation_conditions": {
			ids:    []string{"", "file", "file:editor:x", ":editor", "file:"},
			format: `"resource:role"`,
		},
		"permitio_environment": {
			ids:    []string{"", "billing:staging:x", ":staging", "billing:"},
			format: `"project:environment" or "environment"`,
		},
		"permitio_group_member": {
			ids:    []string{"", "engineering", "engineering:alice:x", ":alice", "engineering:"},
			format: `"group:user"`,
		},
		"permitio_group_nesting": {
			ids: []string{
				"", "engineering", "engineering:platform:x", ":platform", "engineering:",
			},
			format: `"parent_group:child_group"`,
		},
		"permitio_project": {ids: []string{""}, format: keyFormat},
		"permitio_api_key": {
			ids:    []string{""},
			format: `Expected an import ID in the format "id", got ""`,
		},
		"permitio_policy_repo": {
			ids:    []string{"", "policies", "billing:policies:x", ":policies", "billing:"},
			format: `"project:key"`,
		},
		"permitio_email_configuration": {
			ids:    []string{"", "project", "project:env:x", ":env", "project:"},
			format: `"project_id:environment_id"`,
		},
		// The IDs below are checked against the example of the format that the
		// errors of these resource types give.
		"permitio_role": {
			ids:    []string{"", ":editor", "document:", "document:editor:x"},
			format: `terraform import permitio_role.editor "document:editor"`,
		},
		"permitio_resource_instance": {
			ids:    []string{"document", ":handbook", "document:"},
			format: "Expected format: resource_key:instance_key",
		},
		"permitio_condition_set_rule": {
			ids: []string{
				"reviewers,document:read", "reviewers,,drafts", ",document:read,drafts",
				"editor,document:read,drafts,role", "editor,document:read,drafts,",
				"editor,document:read,document,is_role,is_resource",
			},
			format: `permitio_condition_set_rule.example "admins,document:read,sensitive-docs"`,
		},
	}
	var served []string
	for _, newResource := range (&PermitProvider{}).Resources(context.Background()) {
		var metadata fwresource.MetadataResponse
		newResource().Metadata(context.Background(),
			fwresource.MetadataRequest{ProviderTypeName: "permitio"}, &metadata)
		served = append(served, metadata.TypeName)
	}
	slices.Sort(served)
	if covered := slices.Sorted(maps.Keys(cases)); len(served) == 0 ||
		!slices.Equal(covered, served) {
		t.Errorf("malformed ID cases cover %q, want one case for each resource type %q",
			covered, served)
	}
	for resourceType, c := range cases {
		for _, id := range c.ids {
			t.Run(fmt.Sprintf("%s/%q", resourceType, id), func(t *testing.T) {
				_, diags := importState(t, resourceType, id)
				if !diags.HasError() {
					t.Fatalf("importing %s with ID %q succeeded, want an error", resourceType, id)
				}
				var details []string
				for _, d := range diags.Errors() {
					details = append(details, d.Summary()+": "+d.Detail())
				}
				detail := strings.Join(details, "\n")
				if !strings.Contains(detail, c.format) {
					t.Errorf("importing %s with ID %q failed with %q, want it to contain %q",
						resourceType, id, detail, c.format)
				}
			})
		}
	}
}

// TestImportByKeyTakesTheWholeID imports each resource type whose import ID is a
// key with a key that contains ":", and checks that the whole ID becomes the key:
// only a composite ID is split.
func TestImportByKeyTakesTheWholeID(t *testing.T) {
	for _, resourceType := range []string{
		"permitio_resource", "permitio_user_set", "permitio_resource_set",
		"permitio_proxy_config", "permitio_tenant", "permitio_user_attribute",
		"permitio_tenant_attribute", "permitio_user",
	} {
		t.Run(resourceType, func(t *testing.T) {
			state, diags := importState(t, resourceType, "billing:eu")
			if diags.HasError() {
				t.Fatalf("importing %s with ID billing:eu failed: %v", resourceType, diags)
			}
			var key string
			diags = state.GetAttribute(context.Background(), path.Root("key"), &key)
			if diags.HasError() {
				t.Fatalf("reading the imported key: %v", diags)
			}
			if key != "billing:eu" {
				t.Errorf("importing %s with ID billing:eu set key %q, want billing:eu",
					resourceType, key)
			}
		})
	}
}

// importState runs the ImportState method of resourceType with id, as Terraform
// does before it reads the imported object, and returns the state it leaves for
// Read, and its diagnostics.
func importState(t *testing.T, resourceType, id string) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	for _, newResource := range (&PermitProvider{}).Resources(ctx) {
		r := newResource()
		var metadata fwresource.MetadataResponse
		r.Metadata(ctx, fwresource.MetadataRequest{ProviderTypeName: "permitio"}, &metadata)
		if metadata.TypeName != resourceType {
			continue
		}
		importer, ok := r.(fwresource.ResourceWithImportState)
		if !ok {
			t.Fatalf("%s does not support import", resourceType)
		}
		var schema fwresource.SchemaResponse
		r.Schema(ctx, fwresource.SchemaRequest{}, &schema)
		response := fwresource.ImportStateResponse{State: tfsdk.State{
			Schema: schema.Schema,
			Raw:    tftypes.NewValue(schema.Schema.Type().TerraformType(ctx), nil),
		}}
		importer.ImportState(ctx, fwresource.ImportStateRequest{ID: id}, &response)
		return response.State, response.Diagnostics
	}
	t.Fatalf("the provider has no resource type %s", resourceType)
	return tfsdk.State{}, nil
}
