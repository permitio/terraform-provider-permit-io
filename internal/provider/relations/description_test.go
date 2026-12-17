package relations_test

import (
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/relations"
)

// TestRelationReplacementDescriptions checks the descriptions of name and
// description, which the docs show: each says, after one space, that changing it
// replaces the relation, and description says what a replacement does to a
// description that the configuration leaves out, as
// TestRelationReplacementDropsDescription checks.
func TestRelationReplacementDescriptions(t *testing.T) {
	var response fwresource.SchemaResponse
	relations.NewRelationResource().Schema(t.Context(), fwresource.SchemaRequest{}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Schema: %v", response.Diagnostics)
	}
	want := map[string]string{
		"name": "The name. This is a human-readable name for the object. Changing it " +
			"replaces the relation.",
		"description": "A description of the relation. Leaving it out keeps the one in " +
			"Permit until a change replaces the relation: the new relation has no " +
			"description. Changing it replaces the relation.",
	}
	for name, text := range want {
		attribute, ok := response.Schema.Attributes[name]
		if !ok {
			t.Errorf("the schema has no %s", name)
			continue
		}
		if got := attribute.GetMarkdownDescription(); got != text {
			t.Errorf("%s description =\n%q, want\n%q", name, got, text)
		}
	}
}

// TestRelationReplacementDropsDescription leaves description out of a relation's
// configuration and sets one outside Terraform. Refreshing keeps it and plans no
// change; renaming the relation replaces it, and the new relation has no
// description, as the description argument's documentation says.
func TestRelationReplacementDropsDescription(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRelations)
	const address = "permitio_relation.parent"
	config := func(name string) string {
		return relationResources + `
resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "` + name + `"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.file.key
}
`
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config("Parent folder"),
				Check:  resource.TestCheckNoResourceAttr(address, "description"),
			},
			{
				PreConfig: func() {
					m.SetStored("relations/file:parent",
						map[string]any{"description": "Set in the Permit UI"})
				},
				Config: config("Parent folder"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(address, "description",
					"Set in the Permit UI"),
			},
			{
				Config: config("Containing folder"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "name", "Containing folder"),
					resource.TestCheckNoResourceAttr(address, "description"),
				),
			},
		},
	})
}

// TestRelationEmptyDescriptionRoundTrips sets an explicit empty description on a
// relation. The create must send "", not drop it, and the read must give back "",
// not null, so the apply does not report an inconsistent result and a later plan is
// empty.
func TestRelationEmptyDescriptionRoundTrips(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRelations)
	const address = "permitio_relation.parent"
	config := relationResources + `
resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent folder"
  description      = ""
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.file.key
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr(address, "description", ""),
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "file:parent",
				ImportStateVerify: true,
			},
		},
	})
}

// TestRelationUpdateReportsReplaceOnlyError calls Update, which Terraform never
// does because every argument replaces a relation, and checks that it reports the
// error the other replace-only resources report.
func TestRelationUpdateReportsReplaceOnlyError(t *testing.T) {
	var response fwresource.UpdateResponse

	relations.NewRelationResource().Update(t.Context(), fwresource.UpdateRequest{}, &response)

	errs := response.Diagnostics.Errors()
	const detail = "A relation cannot be updated in place; all attributes force " +
		"replacement. Please report this issue to the provider developers."
	if len(response.Diagnostics) != 1 || len(errs) != 1 ||
		errs[0].Summary() != "Unable to update relation" || errs[0].Detail() != detail {
		t.Errorf("Update reported %v, want one error %q: %q", response.Diagnostics,
			"Unable to update relation", detail)
	}
}
