package user_attributes_test

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// profileStored is the attribute the tests below give a type the provider cannot
// read, as mockpermit.Server.StoredKeys lists it.
const profileStored = "resource_attributes/__user:profile"

// unreadableTypeError matches the error for the user attribute "profile" when
// Permit has it with attributeType: Terraform wraps long lines, so the words may be
// split by any whitespace.
func unreadableTypeError(attributeType string) *regexp.Regexp {
	text := `Unable to read user attribute "profile": its type in Permit is "` +
		attributeType + `", which this version of the provider cannot read yet (known ` +
		`issue K1 in the provider's version 1 upgrade guide). Manage this attribute ` +
		`outside Terraform: remove it from the configuration, and from the state with ` +
		`terraform state rm if the state holds it`
	return regexp.MustCompile(strings.Join(strings.Fields(regexp.QuoteMeta(text)), `\s+`))
}

// addProfileAttribute stores the user attribute "profile" with attributeType in the
// mock Permit API the way the Permit UI would, since the provider cannot create an
// attribute of a type it cannot read.
func addProfileAttribute(t *testing.T, m *mockpermit.Server, attributeType string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		m.URL+userAttributesPath,
		strings.NewReader(`{"key": "profile", "type": "`+attributeType+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("adding the user attribute profile: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("adding the user attribute profile: status %d, body %s",
			response.StatusCode, body)
	}
}

// TestUserAttributeImportUnreadableType imports a user attribute that Permit has
// with type object_array, which the SDK cannot decode, and checks that the import
// fails with an error that names the known issue and what to do.
func TestUserAttributeImportUnreadableType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ResourceAttributes)
	addProfileAttribute(t, m, "object_array")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored(profileStored),
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_user_attribute" "profile" {
  key  = "profile"
  type = "json"
}
`,
				ResourceName:  "permitio_user_attribute.profile",
				ImportState:   true,
				ImportStateId: "profile",
				ExpectError:   unreadableTypeError("object_array"),
			},
		},
	})
}

// TestUserAttributeRefreshUnreadableType changes the type of a managed user
// attribute to object outside Terraform and checks that the refresh fails with an
// error that names the known issue and what to do. Changing the type back lets
// the refresh and the destroy succeed.
func TestUserAttributeRefreshUnreadableType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ResourceAttributes)
	const config = `
resource "permitio_user_attribute" "profile" {
  key  = "profile"
  type = "json"
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.TestCheckResourceAttr("permitio_user_attribute.profile",
					"type", "json"),
			},
			{
				PreConfig: func() {
					m.SetStored(profileStored, map[string]any{"type": "object"})
				},
				Config:      config,
				ExpectError: unreadableTypeError("object"),
			},
			{
				PreConfig: func() {
					m.SetStored(profileStored, map[string]any{"type": "json"})
				},
				Config: config,
			},
		},
	})
}

// TestUserAttributeDataSourceUnreadableType reads a user attribute that Permit has
// with type object through the data source and checks that the read fails with an
// error that names the known issue and what to do.
func TestUserAttributeDataSourceUnreadableType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ResourceAttributes)
	addProfileAttribute(t, m, "object")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored(profileStored),
		Steps: []resource.TestStep{
			{
				Config: `
data "permitio_user_attribute" "profile" {
  key = "profile"
}
`,
				ExpectError: unreadableTypeError("object"),
			},
		},
	})
}
