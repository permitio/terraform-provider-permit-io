package provider_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/providerschema"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

// The releases an upgrade starts from, the newest 0.0.x and 1.0.x releases, and
// where Terraform installs them from.
const (
	upgradeFromV0027      = "0.0.27"
	upgradeFromV101       = "1.0.1"
	upgradeRegistryHost   = "registry.terraform.io"
	upgradeNamespace      = "permitio"
	upgradeProviderType   = "permit-io"
	upgradeProviderLocal  = "permitio"
	upgradeProviderSource = upgradeRegistryHost + "/" + upgradeNamespace + "/" +
		upgradeProviderType
)

// upgradeSumsPath is the SHA256SUMS file of the release, byte for byte as
// published, so the release's detached signature, by the key SECURITY.md lists,
// still verifies against it. The test trusts only the checksums in this file, not
// the registry or the download.
func upgradeSumsPath(version string) string {
	return "testdata/upgrade/terraform-provider-permit-io_" + version + "_SHA256SUMS"
}

// upgradeExpectation is what this build must plan for one object that an earlier
// release created.
type upgradeExpectation struct {
	// action is the planned action.
	action plancheck.ResourceActionType
	// changed lists, sorted, the attributes this build plans a known new value
	// for, or whose change forces the replacement. A computed attribute that is
	// only unknown until apply, such as a timestamp during an update, is left out.
	// It is empty for a no-op.
	changed []string
	// why is the upgrade guide entry, such as S9, that documents a planned change,
	// or the bug that excludes the object. It is empty for a no-op.
	why string
	// excluded marks an object left out of the configuration because the earlier
	// release cannot manage it against the mock or does not have its resource type;
	// why names the bug or the release that added the type.
	excluded bool
}

// noChange is the expectation for an object that upgrades with nothing to do.
var noChange = upgradeExpectation{action: plancheck.ResourceActionNoop}

// upgradeExpectations has an entry for every object in upgradeConfig, by address,
// and at least one for every resource type of the provider. It holds for an upgrade
// from v0.0.27 and from v1.0.1, which have the same resource types. A change that
// makes such an upgrade plan something for an object replaces its noChange with the
// action, the changed attributes and the upgrade guide entry that documents them.
// An object either release cannot manage against the mock, or of a resource type
// it does not have, is excluded with the bug or the release that added the type in
// why, never skipped.
var upgradeExpectations = map[string]upgradeExpectation{
	"permitio_condition_set_rule.reviewers_read_drafts": noChange,
	"permitio_elements_config.users": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_elements_config",
	},
	"permitio_email_template.user_management": {
		excluded: true, why: "added in 1.2.0: earlier releases have no permitio_email_template",
	},
	"permitio_email_configuration.smtp": {
		excluded: true,
		why:      "added in 1.2.0: earlier releases have no permitio_email_configuration",
	},
	"permitio_group_resource_instance_role_assignment.developers": noChange,
	"permitio_proxy_config.billing":                               noChange,
	"permitio_proxy_config.ledger":                                noChange,
	"permitio_relation.parent":                                    noChange,
	"permitio_relation.tagged":                                    noChange,
	"permitio_resource.document":                                  noChange,
	"permitio_resource.folder":                                    noChange,
	"permitio_resource.tag":                                       noChange,
	"permitio_resource_instance.handbook":                         noChange,
	"permitio_resource_instance.memo":                             noChange,
	"permitio_resource_instance_role_assignment.bob":              noChange,
	"permitio_resource_action_group.editors": {
		excluded: true,
		why:      "added in 1.1.0: earlier releases have no permitio_resource_action_group",
	},
	"permitio_relationship_tuple.reports_holds_memo": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_relationship_tuple",
	},
	"permitio_group.engineering": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_group",
	},
	"permitio_environment.staging": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_environment",
	},
	"permitio_project.billing": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_project",
	},
	"permitio_policy_repo.policies": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_policy_repo",
	},
	"permitio_resource_set.all_documents":            noChange,
	"permitio_resource_set.drafts":                   noChange,
	"permitio_role.editor":                           noChange,
	"permitio_role.guest":                            noChange,
	"permitio_role.owner":                            noChange,
	"permitio_role.reader":                           noChange,
	"permitio_role.viewer":                           noChange,
	"permitio_role_assignment.alice":                 noChange,
	"permitio_role_derivation.owner_edits_documents": noChange,
	"permitio_group_member.alice": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_group_member",
	},
	"permitio_group_nesting.engineering_platform": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_group_nesting",
	},
	"permitio_api_key.ci": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_api_key",
	},
	"permitio_role_derivation_conditions.document_editor": {
		excluded: true,
		why:      "added in 1.1.0: earlier releases have no permitio_role_derivation_conditions",
	},
	"permitio_tenant.acme":    noChange,
	"permitio_tenant.sandbox": noChange,
	"permitio_tenant_attribute.tier": {
		excluded: true,
		why:      "added in 1.2.0: earlier releases have no permitio_tenant_attribute",
	},
	"permitio_user.ci": {
		excluded: true, why: "added in 1.1.0: earlier releases have no permitio_user resource",
	},
	"permitio_user_attribute.department": noChange,
	"permitio_user_set.reviewers":        noChange,
	"permitio_user_set.staff":            noChange,
}

// TestUpgradeFromV0027 upgrades states that the published v0.0.27 wrote against the
// mock Permit API to this build. Its subtests share one download of v0.0.27 from
// the Terraform registry, which must match the checksum in upgradeSumsPath; when it
// cannot be fetched or does not match, the test fails.
func TestUpgradeFromV0027(t *testing.T) {
	checkUpgradeExpectations(t)
	useUpgradeMirror(t, upgradeFromV0027)
	t.Run("same configuration", func(t *testing.T) {
		testUpgradeSameConfiguration(t, upgradeFromV0027, false)
	})
	t.Run("documented changes", testUpgradeDocumentedChanges)
}

// TestUpgradeFromV101 upgrades states that the published v1.0.1 wrote against the
// mock Permit API to this build, as TestUpgradeFromV0027 does from v0.0.27. The
// upgrade guide says that a configuration that plans nothing on 1.0.x plans nothing
// on 1.1.0 either: the first subtest checks that, and the second that roles and
// actions whose attributes, and resources whose type attributes, were set outside
// Terraform also plan nothing (B16).
func TestUpgradeFromV101(t *testing.T) {
	checkUpgradeExpectations(t)
	useUpgradeMirror(t, upgradeFromV101)
	t.Run("same configuration", func(t *testing.T) {
		testUpgradeSameConfiguration(t, upgradeFromV101, true)
	})
	t.Run("attributes set outside Terraform", testUpgradeAttributesSetOutside)
}

// useUpgradeMirror makes terraform init install the release from a mirror of the
// download that upgradeMirrorConfig checks, and the steps that run this build
// reattach it at the release's registry address.
func useUpgradeMirror(t *testing.T, version string) {
	t.Helper()
	t.Setenv("TF_CLI_CONFIG_FILE", upgradeMirrorConfig(t, version))
	// This build must serve the address the release wrote into the state, so the
	// testing framework reattaches it as registry.terraform.io/permitio/permit-io,
	// also in the OpenTofu lanes, which set registry.opentofu.org for other tests.
	// The steps that run this build also exclude the release by their version
	// constraint, which Terraform ignores for a reattached provider: if this build
	// is not reattached at that address, terraform init fails instead of installing
	// the release from the mirror and comparing the release with itself.
	t.Setenv("TF_ACC_PROVIDER_HOST", upgradeRegistryHost)
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", upgradeNamespace)
}

// testUpgradeSameConfiguration applies upgradeConfig with the release, then plans
// the same configuration with this build, which must plan what upgradeExpectations
// says for each object: nothing, until a change is documented. It then applies with
// this build, which must leave nothing to plan, and destroys with it. With
// withoutRefresh, this build must first plan nothing for the release's state both
// without and after a refresh, as a minor release must for a 1.0.x state: a refresh
// can hide a change that plan -refresh=false, or a plan before the first refresh
// writes the new attributes, would show.
func testUpgradeSameConfiguration(t *testing.T, version string, withoutRefresh bool) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceAttributes,
		mockpermit.Roles, mockpermit.ResourceRoles, mockpermit.ResourceRelations,
		mockpermit.ImplicitGrants, mockpermit.ConditionSets, mockpermit.ConditionSetRules,
		mockpermit.ProxyConfigs, mockpermit.Tenants, mockpermit.TenantList,
		mockpermit.ResourceInstances, mockpermit.RoleAssignments, mockpermit.GroupRoles)
	m.AddUser(`{"key": "alice", "email": "alice@example.com"}`)
	m.AddUser(`{"key": "bob", "email": "bob@example.com"}`)
	m.AddGroup("developers", "acme")

	steps := []resource.TestStep{{
		ExternalProviders: upgradeFromProvider(version),
		Config:            upgradeConfig(version),
	}}
	if withoutRefresh {
		steps = append(steps, resource.TestStep{
			ProtoV6ProviderFactories: upgradeToProvider(),
			Config:                   upgradeConfig("!= " + version),
			PlanOnly:                 true,
		})
	}
	steps = append(steps, resource.TestStep{
		ProtoV6ProviderFactories: upgradeToProvider(),
		Config:                   upgradeConfig("!= " + version),
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{expectUpgradePlan{
				table: "upgradeExpectations",
				want:  upgradeExpectations,
			}},
		},
	})
	resource.UnitTest(t, resource.TestCase{
		CheckDestroy: m.CheckStored("groups/group:developers", "users/alice", "users/bob"),
		Steps:        steps,
	})
}

// upgradeAttributeExpectations is what this build must plan for the objects of
// upgradeAttributesConfig after their attributes were set outside Terraform.
var upgradeAttributeExpectations = map[string]upgradeExpectation{
	"permitio_resource.document": noChange,
	"permitio_role.auditor":      noChange,
	"permitio_role.reader":       noChange,
}

// upgradeAttributesConfig is a role, a resource role and a resource with an
// action, none of which sets attributes, as a 1.0.x configuration cannot.
const upgradeAttributesConfig = `
resource "permitio_resource" "document" {
  key     = "document"
  name    = "Document"
  actions = { read = { name = "Read" } }
}

resource "permitio_role" "auditor" {
  key  = "auditor"
  name = "Auditor"
}

resource "permitio_role" "reader" {
  key      = "reader"
  name     = "Reader"
  resource = permitio_resource.document.key
}
`

// testUpgradeAttributesSetOutside applies upgradeAttributesConfig with v1.0.1, then
// sets attributes on its objects, and type attributes on its resource, outside
// Terraform. v1.0.1 neither reads nor sends them, so it still plans nothing. This
// build must plan nothing too, as B16 describes: it reads the attributes into the
// state and keeps them in Permit, so its apply sends no update.
func testUpgradeAttributesSetOutside(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles, mockpermit.ResourceRoles)
	resource.UnitTest(t, resource.TestCase{
		CheckDestroy: m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				ExternalProviders: upgradeFromProvider(upgradeFromV101),
				Config:            upgradeTerraformBlock(upgradeFromV101) + upgradeAttributesConfig,
			},
			{
				PreConfig: func() {
					sendToMock(t, m, http.MethodPatch, "/roles/auditor",
						`{"attributes": {"tier": "gold"}}`)
					sendToMock(t, m, http.MethodPatch, "/resources/document/roles/reader",
						`{"attributes": {"team": 7}}`)
					sendToMock(t, m, http.MethodPatch, "/resources/document",
						`{"actions": {"read": {"name": "Read", "attributes": {"risk": "high"}}},
						  "type_attributes": {"owner": "docs"}}`)
				},
				ExternalProviders: upgradeFromProvider(upgradeFromV101),
				Config:            upgradeTerraformBlock(upgradeFromV101) + upgradeAttributesConfig,
				PlanOnly:          true,
			},
			{
				ProtoV6ProviderFactories: upgradeToProvider(),
				Config: upgradeTerraformBlock("!= "+upgradeFromV101) +
					upgradeAttributesConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{expectUpgradePlan{
						table: "upgradeAttributeExpectations",
						want:  upgradeAttributeExpectations,
					}},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckRequests(http.MethodPatch, mockSchema+"/roles/auditor",
						`{"attributes": {"tier": "gold"}}`),
					m.CheckRequests(http.MethodPatch, mockSchema+"/resources/document/roles/reader",
						`{"attributes": {"team": 7}}`),
					m.CheckRequests(http.MethodPatch, mockSchema+"/resources/document",
						`{"actions": {"read": {"name": "Read", "attributes": {"risk": "high"}}},
						  "type_attributes": {"owner": "docs"}}`),
					resource.TestCheckResourceAttr("permitio_resource.document",
						"type_attributes", `{"owner":"docs"}`),
				),
			},
		},
	})
}

// upgradeFromProvider is the release that the first step of an upgrade test runs.
func upgradeFromProvider(version string) map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{
		upgradeProviderLocal: {
			Source:            upgradeProviderSource,
			VersionConstraint: version,
		},
	}
}

// upgradeToProvider is this build, which the later steps of an upgrade test run.
func upgradeToProvider() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		upgradeProviderType: providerserver.NewProtocol6WithError(provider.New("test")()),
	}
}

// checkUpgradeExpectations fails the test unless upgradeExpectations names an
// object of every resource type the provider serves, and every expectation table
// passes checkExpectationTable.
func checkUpgradeExpectations(t *testing.T) {
	t.Helper()
	snapshot, err := providerschema.Build(t.Context(), provider.New("test")())
	if err != nil {
		t.Fatalf("reading the provider's resource types: %v", err)
	}
	if len(snapshot.Resources) == 0 {
		t.Fatal("DID NOT RUN: the provider serves no resource types")
	}
	checkExpectationTable(t, snapshot.Resources, "upgradeExpectations", upgradeExpectations)
	checkExpectationTable(t, snapshot.Resources, "upgradeChangeExpectations",
		upgradeChangeExpectations)
	checkExpectationTable(t, snapshot.Resources, "upgradeAttributeExpectations",
		upgradeAttributeExpectations)
	covered := map[string]bool{}
	for address := range upgradeExpectations {
		resourceType, _, _ := strings.Cut(address, ".")
		covered[resourceType] = true
	}
	for resourceType := range snapshot.Resources {
		if !covered[resourceType] {
			t.Errorf("upgradeExpectations has no %s; add one to upgradeConfig and "+
				"upgradeExpectations, or exclude it with the reason", resourceType)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

// checkExpectationTable fails the test for each entry of the table that names a
// resource type the provider does not serve, plans a change or excludes the object
// without saying why, or lists its changed attributes out of order.
func checkExpectationTable(t *testing.T, resourceTypes map[string]providerschema.Schema,
	table string, expectations map[string]upgradeExpectation,
) {
	t.Helper()
	for address, want := range expectations {
		resourceType, _, _ := strings.Cut(address, ".")
		if _, ok := resourceTypes[resourceType]; !ok {
			t.Errorf("%s names %s, but the provider serves no %s", table, address,
				resourceType)
		}
		noOp := want.action == plancheck.ResourceActionNoop && len(want.changed) == 0 &&
			!want.excluded
		if !noOp && want.why == "" {
			t.Errorf("%s[%s] plans a change or excludes the object without saying why",
				table, address)
		}
		if !slices.IsSorted(want.changed) {
			t.Errorf("%s[%s].changed is not sorted: %q", table, address, want.changed)
		}
	}
}

// upgradeTerraformBlock returns the terraform block of an upgrade test step, which
// requires the provider from its registry source at the version constraint.
func upgradeTerraformBlock(version string) string {
	return fmt.Sprintf(`
terraform {
  required_providers {
    %s = {
      source  = %q
      version = %q
    }
  }
}
`, upgradeProviderLocal, upgradeProviderSource, version)
}

// upgradeConfig returns objects of every resource type, with the provider source
// and the version constraint. The first object of a type sets its optional
// attributes, so the state the release writes holds them; a second object of some
// types leaves them out or takes another branch, so the state holds what the release
// stores for an unset attribute. The two user role assignments use different users and
// roles, so the result does not depend on how role_assignment Read treats
// instance-level rows.
func upgradeConfig(version string) string {
	return upgradeTerraformBlock(version) + `
resource "permitio_resource" "folder" {
  key         = "folder"
  name        = "Folder"
  description = "A folder of documents"
  urn         = "prn:test:folder"
  actions = {
    list = { name = "List" }
  }
}

resource "permitio_resource" "document" {
  key         = "document"
  name        = "Document"
  description = "A text document"
  urn         = "prn:test:document"
  actions = {
    read  = { name = "Read" }
    write = { name = "Write", description = "Change the text" }
  }
  attributes = {
    owner = { type = "string", description = "Who owns the document" }
    pages = { type = "number" }
  }
}

resource "permitio_resource" "tag" {
  key  = "tag"
  name = "Tag"
  actions = {
    apply = { name = "Apply" }
  }
}

resource "permitio_role" "owner" {
  key         = "owner"
  name        = "Owner"
  description = "Owns a folder"
  resource    = permitio_resource.folder.key
  permissions = ["list"]
  extends     = []
}

resource "permitio_role" "reader" {
  key         = "reader"
  name        = "Reader"
  description = "Reads a document"
  resource    = permitio_resource.document.key
  permissions = ["read"]
  extends     = []
}

resource "permitio_role" "editor" {
  key         = "editor"
  name        = "Editor"
  description = "Edits a document"
  resource    = permitio_resource.document.key
  permissions = ["read", "write"]
  extends     = []
}

resource "permitio_role" "viewer" {
  key         = "viewer"
  name        = "Viewer"
  description = "Views everything"
  permissions = []
  extends     = []
}

resource "permitio_role" "guest" {
  key  = "guest"
  name = "Guest"
}

resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent folder"
  description      = "The folder that holds the document"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.document.key
}

resource "permitio_relation" "tagged" {
  key              = "tagged"
  name             = "Tagged with"
  subject_resource = permitio_resource.tag.key
  object_resource  = permitio_resource.document.key
}

resource "permitio_role_derivation" "owner_edits_documents" {
  resource    = permitio_resource.document.key
  to_role     = permitio_role.editor.key
  on_resource = permitio_resource.folder.key
  role        = permitio_role.owner.key
  linked_by   = permitio_relation.parent.key
}

resource "permitio_user_set" "reviewers" {
  key         = "reviewers"
  name        = "Reviewers"
  description = "Users who review documents"
  parent_id   = permitio_user_set.staff.id
  conditions = jsonencode({
    allOf = [{ allOf = [{ "user.team" = { equals = "review" } }] }]
  })
}

resource "permitio_user_set" "staff" {
  key  = "staff"
  name = "Staff"
  conditions = jsonencode({
    allOf = [{ allOf = [{ "user.employed" = { equals = true } }] }]
  })
}

resource "permitio_resource_set" "drafts" {
  key         = "drafts"
  name        = "Drafts"
  description = "Documents not yet published"
  resource    = permitio_resource.document.key
  parent_id   = permitio_resource_set.all_documents.id
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.status" = { equals = "draft" } }] }]
  })
}

resource "permitio_resource_set" "all_documents" {
  key      = "all_documents"
  name     = "All documents"
  resource = permitio_resource.document.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.kind" = { equals = "document" } }] }]
  })
}

resource "permitio_condition_set_rule" "reviewers_read_drafts" {
  user_set     = permitio_user_set.reviewers.key
  permission   = "${permitio_resource.document.key}:read"
  resource_set = permitio_resource_set.drafts.key
}

resource "permitio_proxy_config" "billing" {
  key            = "billing"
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
      action      = "read"
      priority    = 1
      headers     = { "x-tenant" = "required" }
    },
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "post"
      resource    = "invoice"
    },
  ]
}

resource "permitio_proxy_config" "ledger" {
  key            = "ledger"
  name           = "Ledger API"
  auth_mechanism = "Basic"
  auth_secret = {
    basic = "example-user:example-password"
  }
  mapping_rules = [
    {
      url         = "https://ledger.example.com/v1/entries"
      http_method = "get"
      resource    = "entry"
    },
  ]
}

resource "permitio_user_attribute" "department" {
  key         = "department"
  type        = "string"
  description = "The department the user works in"
}

resource "permitio_tenant" "acme" {
  key         = "acme"
  name        = "Acme"
  description = "The acme tenant"
  attributes  = jsonencode({ tier = "gold" })
}

resource "permitio_tenant" "sandbox" {
  key  = "sandbox"
  name = "Sandbox"
}

resource "permitio_resource_instance" "handbook" {
  key        = "handbook"
  resource   = permitio_resource.document.key
  tenant     = permitio_tenant.acme.key
  attributes = jsonencode({ classification = "internal", pages = 12 })
}

resource "permitio_resource_instance" "memo" {
  key      = "memo"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.acme.key
}

resource "permitio_role_assignment" "alice" {
  user   = "alice"
  role   = permitio_role.viewer.key
  tenant = permitio_tenant.acme.key
}

resource "permitio_resource_instance_role_assignment" "bob" {
  user              = "bob"
  role              = permitio_role.reader.key
  resource          = permitio_resource.document.key
  resource_instance = permitio_resource_instance.handbook.key
  tenant            = permitio_tenant.acme.key
}

resource "permitio_group_resource_instance_role_assignment" "developers" {
  group             = "developers"
  role              = permitio_role.editor.key
  resource          = permitio_resource.document.key
  resource_instance = permitio_resource_instance.handbook.key
  tenant            = permitio_tenant.acme.key
}
`
}

// planActions is the part of a planned change's actions that expectUpgradePlan
// reads. It stands in for tfjson.Actions so that this test does not make
// terraform-json a direct requirement in go.mod.
type planActions interface {
	NoOp() bool
	Update() bool
	DestroyBeforeCreate() bool
	CreateBeforeDestroy() bool
	Create() bool
	Delete() bool
	Read() bool
}

// actionType names planned actions the way plancheck.ExpectResourceAction does.
func actionType(actions planActions) plancheck.ResourceActionType {
	switch {
	case actions.NoOp():
		return plancheck.ResourceActionNoop
	case actions.Update():
		return plancheck.ResourceActionUpdate
	case actions.DestroyBeforeCreate():
		return plancheck.ResourceActionDestroyBeforeCreate
	case actions.CreateBeforeDestroy():
		return plancheck.ResourceActionCreateBeforeDestroy
	case actions.Create():
		return plancheck.ResourceActionCreate
	case actions.Delete():
		return plancheck.ResourceActionDestroy
	case actions.Read():
		return plancheck.ResourceActionRead
	}
	return plancheck.ResourceActionType(fmt.Sprint(actions))
}

// actionMatches reports whether the planned action is the expected one. Replace
// matches a replacement in either order.
func actionMatches(got, want plancheck.ResourceActionType) bool {
	if want == plancheck.ResourceActionReplace {
		return got == plancheck.ResourceActionDestroyBeforeCreate ||
			got == plancheck.ResourceActionCreateBeforeDestroy
	}
	return got == want
}

// expectUpgradePlan fails unless the plan does what its table says for every
// object, and has every object the table does not exclude. Its error lists each
// changed attribute of an unexpected change, so a failure reads as a plan diff.
type expectUpgradePlan struct {
	// table is the name of the variable that holds want, for the error messages.
	table string
	want  map[string]upgradeExpectation
}

func (e expectUpgradePlan) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest,
	resp *plancheck.CheckPlanResponse,
) {
	var errs []error
	planned := map[string]bool{}
	for _, rc := range req.Plan.ResourceChanges {
		planned[rc.Address] = true
		want, ok := e.want[rc.Address]
		if !ok {
			errs = append(errs, fmt.Errorf("%s is not in %s; add it with noChange or with "+
				"its documented upgrade plan", rc.Address, e.table))
			continue
		}
		if want.excluded {
			errs = append(errs, fmt.Errorf("%s excludes %s (%s), but the configuration "+
				"has it", e.table, rc.Address, want.why))
			continue
		}
		change := plannedChange{
			before:          asObject(rc.Change.Before),
			after:           asObject(rc.Change.After),
			afterUnknown:    asObject(rc.Change.AfterUnknown),
			beforeSensitive: asObject(rc.Change.BeforeSensitive),
			afterSensitive:  asObject(rc.Change.AfterSensitive),
			replacePaths:    rc.Change.ReplacePaths,
		}
		got := actionType(rc.Change.Actions)
		changed, diff := change.diff()
		if actionMatches(got, want.action) && slices.Equal(changed, want.changed) {
			continue
		}
		expected := string(want.action)
		if want.why != "" {
			expected += " (" + want.why + ")"
		}
		errs = append(errs, fmt.Errorf("%s: this build plans %s, changing %q; "+
			"%s wants %s, changing %q\n%s",
			rc.Address, got, changed, e.table, expected, want.changed, diff))
	}
	for address, want := range e.want {
		if !want.excluded && !planned[address] {
			errs = append(errs, fmt.Errorf("the configuration has no %s; add it, or "+
				"exclude it in %s with the reason", address, e.table))
		}
	}
	resp.Error = errors.Join(errs...)
}

// plannedChange is the prior state and the plan of one object, each an object of
// attribute values as terraform show -json writes them.
type plannedChange struct {
	before, after, afterUnknown     map[string]any
	beforeSensitive, afterSensitive map[string]any
	replacePaths                    []any
}

// diff returns the sorted names of the attributes this build plans a known new
// value for, or whose change forces a replacement, and one line for every attribute
// whose planned value differs from the prior state, including one that is only
// unknown until apply, such as a computed timestamp during an update.
func (c plannedChange) diff() ([]string, string) {
	names := map[string]bool{}
	for _, values := range []map[string]any{c.before, c.after, c.afterUnknown} {
		for name := range values {
			names[name] = true
		}
	}
	var changed []string
	var lines strings.Builder
	for _, name := range slices.Sorted(maps.Keys(names)) {
		unknown := hasTrue(c.afterUnknown[name])
		if !unknown && reflect.DeepEqual(c.before[name], c.after[name]) {
			continue
		}
		forcesReplacement := c.forcesReplacement(name)
		if forcesReplacement || knownChange(c.before[name], c.after[name],
			c.afterUnknown[name]) {
			changed = append(changed, name)
		}
		after := render(c.after[name], c.afterSensitive[name])
		if c.afterUnknown[name] == true {
			after = "(known after apply)"
		} else if unknown {
			after += " (partly known after apply)"
		}
		fmt.Fprintf(&lines, "  ~ %s: %s -> %s", name, render(c.before[name],
			c.beforeSensitive[name]), after)
		if forcesReplacement {
			lines.WriteString("  # forces replacement")
		}
		lines.WriteString("\n")
	}
	return changed, lines.String()
}

// knownChange reports whether a planned value differs from the prior one in a part
// that is known before apply. unknown is the value's after_unknown marks.
func knownChange(before, after, unknown any) bool {
	if unknown == true {
		return false
	}
	switch after := after.(type) {
	case map[string]any:
		beforeObject, ok := before.(map[string]any)
		if !ok {
			return true
		}
		unknownObject, _ := unknown.(map[string]any)
		for key := range beforeObject {
			if _, planned := after[key]; !planned && unknownObject[key] != true {
				return true
			}
		}
		for key, value := range after {
			if knownChange(beforeObject[key], value, unknownObject[key]) {
				return true
			}
		}
		return false
	case []any:
		beforeList, ok := before.([]any)
		if !ok || len(beforeList) != len(after) {
			return true
		}
		unknownList, _ := unknown.([]any)
		for i, value := range after {
			var mark any
			if i < len(unknownList) {
				mark = unknownList[i]
			}
			if knownChange(beforeList[i], value, mark) {
				return true
			}
		}
		return false
	}
	return !reflect.DeepEqual(before, after)
}

// forcesReplacement reports whether a replace path starts at the attribute.
func (c plannedChange) forcesReplacement(name string) bool {
	for _, replacePath := range c.replacePaths {
		steps, ok := replacePath.([]any)
		if ok && len(steps) > 0 && steps[0] == name {
			return true
		}
	}
	return false
}

// asObject returns an object value from terraform show -json, or nil for any
// other value, such as the missing prior state of an object being created.
func asObject(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

// hasTrue reports whether a value from after_unknown or a *_sensitive object marks
// the attribute or any part of it.
func hasTrue(marks any) bool {
	switch marks := marks.(type) {
	case bool:
		return marks
	case map[string]any:
		for _, mark := range marks {
			if hasTrue(mark) {
				return true
			}
		}
	case []any:
		if slices.ContainsFunc(marks, hasTrue) {
			return true
		}
	}
	return false
}

// render writes an attribute value as JSON, or hides it when it is sensitive.
func render(value, sensitive any) string {
	if hasTrue(sensitive) {
		return "(sensitive value)"
	}
	if value == nil {
		return "null"
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%#v", value)
	}
	return string(encoded)
}

// upgradeMirrorConfig downloads this platform's build of the release from the
// Terraform registry into a filesystem mirror, after checking it against
// upgradeSumsPath, and returns a Terraform CLI configuration that installs the
// provider only from that mirror. It fails the test when the build cannot be
// fetched or does not match.
func upgradeMirrorConfig(t *testing.T, version string) string {
	t.Helper()
	platform := runtime.GOOS + "_" + runtime.GOARCH
	archive, err := fetchUpgradeArchive(t.Context(), version, platform)
	if err != nil {
		t.Fatalf("could not fetch v%s of the provider for %s: %v", version, platform, err)
	}
	mirror := t.TempDir()
	packageDir := filepath.Join(mirror, upgradeRegistryHost, upgradeNamespace,
		upgradeProviderType)
	if err := os.MkdirAll(packageDir, 0o750); err != nil {
		t.Fatalf("creating the provider mirror: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packageDir, archive.name), archive.data,
		0o600); err != nil {
		t.Fatalf("writing v%s to the provider mirror: %v", version, err)
	}
	config := filepath.Join(t.TempDir(), "terraformrc")
	content := fmt.Sprintf(`provider_installation {
  filesystem_mirror {
    path    = %q
    include = [%q]
  }
  direct {
    exclude = [%q]
  }
}
`, filepath.ToSlash(mirror), upgradeProviderSource, upgradeProviderSource)
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatalf("writing the Terraform CLI configuration: %v", err)
	}
	return config
}

// upgradeArchive is a release zip of the provider.
type upgradeArchive struct {
	name string
	data []byte
}

// fetchUpgradeArchive asks the registry where the zip of the release for the
// platform is, downloads it, and returns it only if its SHA-256 is the one in
// upgradeSumsPath.
func fetchUpgradeArchive(ctx context.Context, version, platform string) (
	upgradeArchive, error,
) {
	name := "terraform-provider-" + upgradeProviderType + "_" + version + "_" +
		platform + ".zip"
	sumsPath := upgradeSumsPath(version)
	pinned, err := pinnedChecksum(sumsPath, name)
	if err != nil {
		return upgradeArchive{}, err
	}
	goos, goarch, _ := strings.Cut(platform, "_")
	downloadURL := fmt.Sprintf("https://%s/v1/providers/%s/%s/%s/download/%s/%s",
		upgradeRegistryHost, upgradeNamespace, upgradeProviderType, version, goos, goarch)
	body, err := httpGet(ctx, downloadURL, 1<<20)
	if err != nil {
		return upgradeArchive{}, err
	}
	var download struct {
		Filename    string `json:"filename"`
		DownloadURL string `json:"download_url"`
		Shasum      string `json:"shasum"`
	}
	if err := json.Unmarshal(body, &download); err != nil {
		return upgradeArchive{}, fmt.Errorf("reading the registry's answer from %s: %w",
			downloadURL, err)
	}
	if download.Filename != name || download.Shasum != pinned {
		return upgradeArchive{}, fmt.Errorf("the registry lists %s with SHA-256 %s, "+
			"but %s pins %s with %s", download.Filename, download.Shasum, sumsPath, name,
			pinned)
	}
	data, err := httpGet(ctx, download.DownloadURL, 256<<20)
	if err != nil {
		return upgradeArchive{}, err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != pinned {
		return upgradeArchive{}, fmt.Errorf("%s from %s has SHA-256 %s, but %s pins %s",
			name, download.DownloadURL, got, sumsPath, pinned)
	}
	return upgradeArchive{name: name, data: data}, nil
}

// pinnedChecksum returns the SHA-256 that the SHA256SUMS file at sumsPath lists for
// the file name.
func pinnedChecksum(sumsPath, name string) (string, error) {
	sums, err := os.Open(sumsPath)
	if err != nil {
		return "", fmt.Errorf("reading the pinned checksums: %w", err)
	}
	defer sums.Close()
	scanner := bufio.NewScanner(sums)
	for scanner.Scan() {
		sum, file, ok := strings.Cut(scanner.Text(), "  ")
		if ok && file == name {
			return sum, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("reading %s: %w", sumsPath, err)
	}
	return "", fmt.Errorf("%s lists no %s; the release was not published for this "+
		"platform", sumsPath, name)
}

// httpGet returns the body of a 200 response to a GET of the URL, trying up to
// three times, and fails a body longer than limit bytes.
func httpGet(ctx context.Context, url string, limit int64) ([]byte, error) {
	client := &http.Client{Timeout: 2 * time.Minute}
	var lastErr error
	for attempt := range 3 {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		body, err := httpGetOnce(ctx, client, url, limit)
		if err == nil {
			return body, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("GET %s failed 3 times, last with: %w", url, lastErr)
}

func httpGetOnce(ctx context.Context, client *http.Client, url string, limit int64) (
	[]byte, error,
) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("the body is longer than %d bytes", limit)
	}
	return body, nil
}
