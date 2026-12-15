package resources_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// The resource the tests below give attributes of type object and object_array,
// and those attributes, as mockpermit.Server.StoredKeys lists them.
const (
	documentStored = "resources/document"
	profileStored  = "resource_attributes/document:profile"
	historyStored  = "resource_attributes/document:history"
)

// objectDocumentConfig declares the resource "document" with the attribute
// "profile" of type object and "history" of type object_array.
const objectDocumentConfig = `
resource "permitio_resource" "document" {
  key     = "document"
  name    = "Document"
  actions = {
    read = { name = "Read" }
  }
  attributes = {
    profile = { type = "object", description = "Who wrote the document" }
    history = { type = "object_array" }
  }
}
`

// addDocument stores the resource "document", with attributes, a JSON object of
// attribute keys and their fields, in the mock Permit API the way the Permit UI
// would.
func addDocument(t *testing.T, m *mockpermit.Server, attributes string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		m.URL+resourcesPath, strings.NewReader(`{"key": "document", "name": "Document", `+
			`"actions": {"read": {"name": "Read"}}, `+
			`"attributes": `+attributes+`}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("adding the resource document: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("adding the resource document: status %d, body %s",
			response.StatusCode, body)
	}
}

// TestResourceObjectAttributeTypes creates a resource with attributes of type
// object and object_array, checks the body the provider sends and the state it
// reads back, imports it, and updates it: the attributes swap types and one of
// type json is added.
func TestResourceObjectAttributeTypes(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "permitio_resource.document"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: objectDocumentConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "attributes.%", "2"),
					resource.TestCheckResourceAttr(address, "attributes.profile.type", "object"),
					resource.TestCheckResourceAttr(address, "attributes.profile.description",
						"Who wrote the document"),
					resource.TestCheckResourceAttr(address, "attributes.history.type",
						"object_array"),
					resource.TestCheckNoResourceAttr(address, "attributes.history.description"),
					m.CheckRequests(http.MethodPost, resourcesPath, `{
						"key": "document",
						"name": "Document",
						"actions": {"read": {"name": "Read"}},
						"attributes": {
							"profile": {"type": "object", "description": "Who wrote the document"},
							"history": {"type": "object_array"}
						}
					}`),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "document",
				ImportStateVerify: true,
			},
			{
				Config: `
resource "permitio_resource" "document" {
  key     = "document"
  name    = "Document"
  actions = {
    read = { name = "Read" }
  }
  attributes = {
    profile = { type = "object_array", description = "Who wrote the document" }
    history = { type = "object" }
    tags    = { type = "json" }
  }
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "attributes.%", "3"),
					resource.TestCheckResourceAttr(address, "attributes.profile.type",
						"object_array"),
					resource.TestCheckResourceAttr(address, "attributes.history.type", "object"),
					resource.TestCheckResourceAttr(address, "attributes.tags.type", "json"),
					m.CheckRequests(http.MethodPatch, resourcesPath+"/document", `{
						"name": "Document",
						"actions": {"read": {"name": "Read"}},
						"attributes": {
							"profile": {
								"type": "object_array",
								"description": "Who wrote the document"
							},
							"history": {"type": "object"},
							"tags": {"type": "json"}
						}
					}`),
				),
			},
		},
	})
}

// TestResourceImportObjectAttributeType imports a resource whose attribute Permit
// has with type object_array, which a resource created outside Terraform can have,
// and checks that the state holds the type.
func TestResourceImportObjectAttributeType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	addDocument(t, m, `{"profile": {"type": "object_array"}}`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored(documentStored, profileStored),
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_resource" "document" {
  key     = "document"
  name    = "Document"
  actions = {
    read = { name = "Read" }
  }
  attributes = {
    profile = { type = "object_array" }
  }
}
`,
				ResourceName:  "permitio_resource.document",
				ImportState:   true,
				ImportStateId: "document",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("imported %d objects, want 1", len(states))
					}
					got := states[0].Attributes["attributes.profile.type"]
					if got != "object_array" {
						return fmt.Errorf("attributes.profile.type = %q, want object_array", got)
					}
					return nil
				},
			},
		},
	})
}

// TestResourceRefreshObjectAttributeType changes the type of a managed resource's
// attribute to object outside Terraform and checks that the refresh reads the new
// type, so the plan changes it back.
func TestResourceRefreshObjectAttributeType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "permitio_resource.document"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: objectDocumentConfig,
			},
			{
				PreConfig: func() {
					m.SetStored(historyStored, map[string]any{"type": "object"})
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check: resource.TestCheckResourceAttr(address, "attributes.history.type",
					"object"),
			},
			{
				Config: objectDocumentConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr(address, "attributes.history.type",
					"object_array"),
			},
		},
	})
}

// TestResourceDataSourceObjectAttributeTypes reads a resource whose attributes
// Permit has with types object and object_array through the data source.
func TestResourceDataSourceObjectAttributeTypes(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "data.permitio_resource.document"
	addDocument(t, m, `{"profile": {"type": "object"}, "history": {"type": "object_array"}}`)
	m.SetStored(profileStored, map[string]any{"description": "Who wrote the document"})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored(documentStored, profileStored, historyStored),
		Steps: []resource.TestStep{
			{
				Config: `
data "permitio_resource" "document" {
  key = "document"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "attributes.%", "2"),
					resource.TestCheckResourceAttr(address, "attributes.profile.type", "object"),
					resource.TestCheckResourceAttr(address, "attributes.profile.description",
						"Who wrote the document"),
					resource.TestCheckResourceAttr(address, "attributes.history.type",
						"object_array"),
				),
			},
		},
	})
}
