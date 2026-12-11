package resources_test

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// The resource the tests below give an attribute of a type the provider cannot
// read, and that attribute, as mockpermit.Server.StoredKeys lists them.
const (
	documentStored = "resources/document"
	profileStored  = "resource_attributes/document:profile"
)

// documentConfig declares the resource "document" with the attribute "profile" of
// type json.
const documentConfig = `
resource "permitio_resource" "document" {
  key     = "document"
  name    = "Document"
  actions = {
    read = { name = "Read" }
  }
  attributes = {
    profile = { type = "json" }
  }
}
`

// unreadableTypeError matches the error for the resource "document" when Permit
// has its attribute "profile" with attributeType: Terraform wraps long lines, so
// the words may be split by any whitespace.
func unreadableTypeError(attributeType string) *regexp.Regexp {
	text := `Unable to read resource "document": its attribute "profile" has type "` +
		attributeType + `" in Permit, which this version of the provider cannot read yet ` +
		`(known issue K1 in the provider's version 1 upgrade guide). Manage this ` +
		`resource outside Terraform: remove it from the configuration, and from the ` +
		`state with terraform state rm if the state holds it`
	return regexp.MustCompile(strings.Join(strings.Fields(regexp.QuoteMeta(text)), `\s+`))
}

// addDocument stores the resource "document", with the attribute "profile" of
// attributeType, in the mock Permit API the way the Permit UI would, since the
// provider cannot create an attribute of a type it cannot read.
func addDocument(t *testing.T, m *mockpermit.Server, attributeType string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		m.URL+resourcesPath, strings.NewReader(`{"key": "document", "name": "Document", `+
			`"actions": {"read": {"name": "Read"}}, `+
			`"attributes": {"profile": {"type": "`+attributeType+`"}}}`))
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

// TestResourceImportUnreadableAttributeType imports a resource whose attribute
// Permit has with type object_array, which the SDK cannot decode, and checks that
// the import fails with an error that names the attribute, the known issue and
// what to do.
func TestResourceImportUnreadableAttributeType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	addDocument(t, m, "object_array")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored(documentStored, profileStored),
		Steps: []resource.TestStep{
			{
				Config:        documentConfig,
				ResourceName:  "permitio_resource.document",
				ImportState:   true,
				ImportStateId: "document",
				ExpectError:   unreadableTypeError("object_array"),
			},
		},
	})
}

// TestResourceRefreshUnreadableAttributeType changes the type of a managed
// resource's attribute to object outside Terraform and checks that the refresh
// fails with an error that names the attribute, the known issue and what to do.
// Changing the type back lets the refresh and the destroy succeed.
func TestResourceRefreshUnreadableAttributeType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: documentConfig,
				Check: resource.TestCheckResourceAttr("permitio_resource.document",
					"attributes.profile.type", "json"),
			},
			{
				PreConfig: func() {
					m.SetStored(profileStored, map[string]any{"type": "object"})
				},
				Config:      documentConfig,
				ExpectError: unreadableTypeError("object"),
			},
			{
				PreConfig: func() {
					m.SetStored(profileStored, map[string]any{"type": "json"})
				},
				Config: documentConfig,
			},
		},
	})
}

// TestResourceDataSourceUnreadableAttributeType reads a resource whose attribute
// Permit has with type object through the data source and checks that the read
// fails with an error that names the attribute, the known issue and what to do.
func TestResourceDataSourceUnreadableAttributeType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	addDocument(t, m, "object")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored(documentStored, profileStored),
		Steps: []resource.TestStep{
			{
				Config: `
data "permitio_resource" "document" {
  key = "document"
}
`,
				ExpectError: unreadableTypeError("object"),
			},
		},
	})
}
