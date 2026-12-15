package tenant_attributes_test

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

// profileStored is the tenant attribute the tests below give type object or
// object_array, as mockpermit.Server.StoredKeys lists it.
const profileStored = "resource_attributes/__tenant:profile"

// profileConfig declares the tenant attribute "profile" of attributeType.
func profileConfig(attributeType string) string {
	return fmt.Sprintf(`
resource "permitio_tenant_attribute" "profile" {
  key         = "profile"
  type        = %q
  description = "What the tenant is"
}
`, attributeType)
}

// addProfileAttribute stores the tenant attribute "profile" with attributeType in
// the mock Permit API the way the Permit UI would.
func addProfileAttribute(t *testing.T, m *mockpermit.Server, attributeType string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		m.URL+tenantAttributesPath,
		strings.NewReader(`{"key": "profile", "type": "`+attributeType+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("adding the tenant attribute profile: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("adding the tenant attribute profile: status %d, body %s",
			response.StatusCode, body)
	}
}

// TestTenantAttributeObjectTypes creates a tenant attribute of type object, checks
// the body the provider sends and the state it reads back, imports it, and updates
// its type to object_array.
func TestTenantAttributeObjectTypes(t *testing.T) {
	m := mockpermit.New(t, mockpermit.TenantAttributes)
	const address = "permitio_tenant_attribute.profile"
	attributeID := mockpermit.ObjectID(1)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: profileConfig("object"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "type", "object"),
					m.CheckRequests(http.MethodPost, tenantAttributesPath, `{
						"key": "profile",
						"type": "object",
						"description": "What the tenant is"
					}`),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "profile",
				ImportStateVerify: true,
			},
			{
				Config: profileConfig("object_array"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "type", "object_array"),
					m.CheckRequests(http.MethodPatch, tenantAttributesPath+"/"+attributeID, `{
						"type": "object_array",
						"description": "What the tenant is"
					}`),
				),
			},
		},
	})
}

// TestTenantAttributeImportObjectType imports a tenant attribute that Permit has
// with type object_array, as one created outside Terraform can be, and checks that
// the state holds the type.
func TestTenantAttributeImportObjectType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.TenantAttributes)
	addProfileAttribute(t, m, "object_array")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored(profileStored),
		Steps: []resource.TestStep{
			{
				Config:        profileConfig("object_array"),
				ResourceName:  "permitio_tenant_attribute.profile",
				ImportState:   true,
				ImportStateId: "profile",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("imported %d objects, want 1", len(states))
					}
					if got := states[0].Attributes["type"]; got != "object_array" {
						return fmt.Errorf("type = %q, want object_array", got)
					}
					return nil
				},
			},
		},
	})
}

// TestTenantAttributeRefreshObjectType changes the type of a managed tenant
// attribute to object outside Terraform and checks that the refresh reads the new
// type, so the plan changes it back.
func TestTenantAttributeRefreshObjectType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.TenantAttributes)
	const address = "permitio_tenant_attribute.profile"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: profileConfig("object_array"),
			},
			{
				PreConfig: func() {
					m.SetStored(profileStored, map[string]any{"type": "object"})
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check:              resource.TestCheckResourceAttr(address, "type", "object"),
			},
			{
				Config: profileConfig("object_array"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttr(address, "type", "object_array"),
			},
		},
	})
}

// TestTenantAttributeDataSourceObjectTypes reads a tenant attribute that Permit
// has with type object, and one with type object_array, through the data source.
func TestTenantAttributeDataSourceObjectTypes(t *testing.T) {
	for _, attributeType := range []string{"object", "object_array"} {
		t.Run(attributeType, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.TenantAttributes)
			addProfileAttribute(t, m, attributeType)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckStored(profileStored),
				Steps: []resource.TestStep{
					{
						Config: `
data "permitio_tenant_attribute" "profile" {
  key = "profile"
}
`,
						Check: resource.TestCheckResourceAttr(
							"data.permitio_tenant_attribute.profile", "type", attributeType),
					},
				},
			})
		})
	}
}
