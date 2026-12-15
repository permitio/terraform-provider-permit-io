package relationship_tuples_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	tuplesPath = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/relationship_tuples"
	address = "permitio_relationship_tuple.reports_holds_memo"
	stored  = "relationship_tuples/document:memo#parent@folder:reports"
)

// routes are the route sets of the objects a tuple's configuration creates.
var routes = []mockpermit.Routes{
	mockpermit.Resources, mockpermit.Tenants, mockpermit.ResourceRelations,
	mockpermit.ResourceInstances, mockpermit.RelationshipTuples,
}

// instancesConfig is the folder and document resources, the parent relation from
// folders to documents, the acme and globex tenants, the reports folder and the
// memo document of acme, and the draft document of globex.
const instancesConfig = `
resource "permitio_resource" "folder" {
  key  = "folder"
  name = "Folder"
  actions = {
    list = { name = "List" }
  }
}

resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read = { name = "Read" }
  }
}

resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.document.key
}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}

resource "permitio_tenant" "globex" {
  key  = "globex"
  name = "Globex"
}

resource "permitio_resource_instance" "reports" {
  key      = "reports"
  resource = permitio_resource.folder.key
  tenant   = permitio_tenant.acme.key
}

resource "permitio_resource_instance" "memo" {
  key      = "memo"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.acme.key
}

resource "permitio_resource_instance" "draft" {
  key      = "draft"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.globex.key
}
`

// tupleConfig returns instancesConfig and a tuple named name that says the reports
// folder is the parent of object, an instance of instancesConfig, with the
// arguments in arguments besides subject, relation and object.
func tupleConfig(name, object, arguments string) string {
	return fmt.Sprintf(`
resource "permitio_relationship_tuple" %q {
  subject  = "folder:${permitio_resource_instance.reports.key}"
  relation = permitio_relation.parent.key
  object   = "document:${permitio_resource_instance.%[2]s.key}"
%[3]s
}
`, name, object, arguments)
}

// checkListed returns a check that passes when every list request the mock has
// received filters by the tuple that says the reports folder is the parent of the
// memo, and there are want of them.
func checkListed(m *mockpermit.Server, want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		requests := m.Requests(http.MethodGet, tuplesPath)
		wantQuery := url.Values{
			"subject": {"folder:reports"}, "relation": {"parent"},
			"object": {"document:memo"}, "per_page": {"100"}, "page": {"1"},
		}.Encode()
		for _, request := range requests {
			if request.RawQuery != wantQuery {
				return fmt.Errorf("GET %s?%s, want the query %s", tuplesPath,
					request.RawQuery, wantQuery)
			}
		}
		if len(requests) != want {
			return fmt.Errorf("GET %s: got %d requests, want %d", tuplesPath, len(requests),
				want)
		}
		return nil
	}
}

// TestRelationshipTupleCreateAndDestroy runs a tuple without a tenant through
// Terraform against the mock Permit API: the create looks for the tuple first and
// then sends it without a tenant, the state takes the instances' tenant, a plan
// after the apply has no changes, and destroy deletes the tuple by its subject,
// relation and object.
func TestRelationshipTupleCreateAndDestroy(t *testing.T) {
	m := mockpermit.New(t, routes...)
	config := instancesConfig + tupleConfig("reports_holds_memo", "memo", "")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			m.CheckRequests(http.MethodDelete, tuplesPath, `{"subject": "folder:reports",
				"relation": "parent", "object": "document:memo"}`),
		),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(address, "id",
						regexp.MustCompile(`^[0-9a-f]{32}$`)),
					resource.TestCheckResourceAttr(address, "subject", "folder:reports"),
					resource.TestCheckResourceAttr(address, "relation", "parent"),
					resource.TestCheckResourceAttr(address, "object", "document:memo"),
					resource.TestCheckResourceAttr(address, "tenant", "acme"),
					checkStateID(m),
					m.CheckRequests(http.MethodPost, tuplesPath, `{"subject": "folder:reports",
						"relation": "parent", "object": "document:memo"}`),
					checkListed(m, 1),
				),
			},
			{
				Config:   config,
				PlanOnly: true,
			},
		},
	})

	m.AssertRoutesHit(mockpermit.RelationshipTuples)
}

// checkStateID checks that the tuple's id in the state is the ID the mock gave it.
func checkStateID(m *mockpermit.Server) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		state, ok := s.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("%s is not in state", address)
		}
		return m.CheckStoredJSON(stored, "id", `"`+state.Primary.ID+`"`)(s)
	}
}

// TestRelationshipTupleTenant checks that a tuple created with a tenant sends it,
// that setting the tenant the tuple already has, or removing it, plans no change,
// and that setting another tenant plans a replacement, which fails: the API
// ignores the tenant of instances that exist and creates the tuple in theirs, and
// the provider deletes that tuple again.
func TestRelationshipTupleTenant(t *testing.T) {
	m := mockpermit.New(t, routes...)
	config := func(tenant string) string {
		return instancesConfig + tupleConfig("reports_holds_memo", "memo", tenant)
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config(`  tenant   = permitio_tenant.acme.key`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "tenant", "acme"),
					m.CheckRequests(http.MethodPost, tuplesPath, `{"subject": "folder:reports",
						"relation": "parent", "object": "document:memo", "tenant": "acme"}`),
				),
			},
			{
				Config:   config(""),
				PlanOnly: true,
			},
			{
				Config:   config(`  tenant   = "acme"`),
				PlanOnly: true,
			},
			{
				Config: config(`  tenant   = "globex"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				ExpectError: otherTenantError("globex", "The tuple was deleted again."),
			},
			{
				PreConfig: func() {
					if got := len(m.Requests(http.MethodDelete, tuplesPath)); got != 2 {
						t.Errorf("DELETE %s: got %d requests, want the replaced tuple's "+
							"and the one in the other tenant", tuplesPath, got)
					}
				},
				Config: config(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "tenant", "acme"),
					checkStateID(m),
				),
			},
		},
	})
}

// otherTenantError matches the error of a tuple that the API created in tenant
// acme while the configuration has a tenant that tenantPattern matches, followed
// by outcome.
func otherTenantError(tenantPattern, outcome string) *regexp.Regexp {
	return regexp.MustCompile(`(?s)Relationship tuple created in another tenant.*` +
		wordsPattern(`The relationship tuple "folder:reports:parent:document:memo" names `+
			`instances of tenant "acme", and Permit created it there`) + `.*` +
		wordsPattern(`The configuration has tenant`) + `\s+"` + tenantPattern + `"\.\s+` +
		wordsPattern(`Set tenant to the key of the instances' tenant, not its ID`) + `.*` +
		wordsPattern(outcome))
}

// idPattern matches a Permit ID as the mock gives it.
const idPattern = `[0-9a-f]{32}`

// TestRelationshipTupleTenantID configures the tenant by its ID, which the API
// ignores, and checks that the create fails and leaves no tuple. When deleting
// the tuple again fails, the tuple stays in the state, tainted, so that the next
// apply replaces it, and the destroy deletes it.
func TestRelationshipTupleTenantID(t *testing.T) {
	m := mockpermit.New(t, routes...)
	config := instancesConfig + tupleConfig("reports_holds_memo", "memo",
		`  tenant   = permitio_tenant.acme.id`)
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: otherTenantError(idPattern, "deleted again"),
			},
			{
				PreConfig: func() {
					if got := m.StoredKeys(); slices.Contains(got, stored) {
						t.Errorf("the mock holds %q after the failed create", stored)
					}
					stop = m.FailRequests(http.MethodDelete, tuplesPath,
						http.StatusInternalServerError, 0)
				},
				Config: config,
				ExpectError: otherTenantError(idPattern, "Deleting the tuple "+
					"again failed, so it stays in the state and the next apply or destroy "+
					"deletes it: Unable to delete relationship tuple "+
					`"folder:reports:parent:document:memo": 500 Internal Server Error`),
			},
			{
				PreConfig: func() { stop() },
				Config:    instancesConfig + tupleConfig("reports_holds_memo", "memo", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "tenant", "acme"),
					checkStateID(m),
				),
			},
		},
	})
}

// TestRelationshipTupleTenantIDUndoneByA404 configures the tenant by its ID and
// answers the delete that undoes the tuple created in the instances' tenant with a
// 404, which means the tuple is gone, and checks that the create reports the
// tenants and that the tuple was deleted, and leaves nothing in the state.
func TestRelationshipTupleTenantIDUndoneByA404(t *testing.T) {
	m := mockpermit.New(t, routes...)
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodDelete, tuplesPath, http.StatusNotFound, 0)
				},
				Config: instancesConfig + tupleConfig("reports_holds_memo", "memo",
					`  tenant   = permitio_tenant.acme.id`),
				ExpectError: otherTenantError(idPattern, "The tuple was deleted again."),
			},
			{
				PreConfig: func() {
					stop()
					m.DeleteStored(stored)
				},
				Config: instancesConfig + tupleConfig("reports_holds_memo", "memo", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate),
					},
				},
				Check: checkStateID(m),
			},
		},
	})
}

// TestRelationshipTupleCreateAfterA404 answers the list of the create with a 404,
// which the provider takes as no tuple, and checks that the create goes on to send
// the tuple, whose answer reports anything that is missing.
func TestRelationshipTupleCreateAfterA404(t *testing.T) {
	m := mockpermit.New(t, routes...)
	config := instancesConfig + tupleConfig("reports_holds_memo", "memo", "")
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, tuplesPath, http.StatusNotFound, 0)
				},
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(*terraform.State) error { stop(); return nil },
					resource.TestCheckResourceAttr(address, "tenant", "acme"),
					checkStateID(m),
					m.CheckRequests(http.MethodPost, tuplesPath, `{"subject": "folder:reports",
						"relation": "parent", "object": "document:memo"}`),
				),
			},
		},
	})
}

// TestRelationshipTupleAcrossTenants checks that the API's answer to a tuple whose
// instances are in two tenants is shown with the tuple's import ID.
func TestRelationshipTupleAcrossTenants(t *testing.T) {
	m := mockpermit.New(t, routes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: instancesConfig + tupleConfig("reports_holds_draft", "draft", ""),
				ExpectError: regexp.MustCompile(`(?s)Unable to create relationship tuple.*` +
					wordsPattern(`"folder:reports:parent:document:draft": 400 Bad Request: `+
						`the subject and the object of a relationship tuple must be in one `+
						`tenant`)),
			},
		},
	})
}

// TestRelationshipTupleThatExistsIsNotTakenOver creates a tuple, then the same tuple
// under a second name, and checks that the second create fails with the command
// that imports the tuple instead of taking over the first one's tuple, and sends
// no second POST.
func TestRelationshipTupleThatExistsIsNotTakenOver(t *testing.T) {
	m := mockpermit.New(t, routes...)
	config := instancesConfig + tupleConfig("reports_holds_memo", "memo", "")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				Config: config + tupleConfig("again", "memo", ""),
				ExpectError: regexp.MustCompile(`(?s)Relationship tuple already exists.*` +
					wordsPattern(`Permit already holds the relationship tuple `+
						`"folder:reports:parent:document:memo" in tenant "acme"`) + `.*` +
					wordsPattern(`terraform import permitio_relationship_tuple.<name> `+
						`"folder:reports:parent:document:memo"`)),
			},
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckRequests(http.MethodPost, tuplesPath, `{"subject": "folder:reports",
						"relation": "parent", "object": "document:memo"}`),
				),
			},
		},
	})
}

// TestRelationshipTupleReadTakesA404AsGone answers the refresh's list with a 404,
// which the provider takes as a tuple that is gone, and checks that the plan
// creates the tuple again instead of failing.
func TestRelationshipTupleReadTakesA404AsGone(t *testing.T) {
	m := mockpermit.New(t, routes...)
	config := instancesConfig + tupleConfig("reports_holds_memo", "memo", "")
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, tuplesPath, http.StatusNotFound, 0)
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				PreConfig: func() { stop() },
				Config:    config,
				PlanOnly:  true,
			},
		},
	})
}

// TestRelationshipTupleCreateListFailure answers the list that the create sends
// before the tuple with a 500, and checks that the create fails with an error that
// names the tuple by its import ID and the list, sends no tuple, and succeeds on
// the next apply.
func TestRelationshipTupleCreateListFailure(t *testing.T) {
	m := mockpermit.New(t, routes...)
	config := instancesConfig + tupleConfig("reports_holds_memo", "memo", "")
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, tuplesPath,
						http.StatusInternalServerError, 0)
				},
				Config: config,
				ExpectError: regexp.MustCompile(`(?s)Unable to create relationship tuple.*` +
					wordsPattern(`Unable to create relationship tuple `+
						`"folder:reports:parent:document:memo": list the relationship tuples `+
						`with subject "folder:reports", relation "parent" and object `+
						`"document:memo": page 1: 500 Internal Server Error`)),
			},
			{
				PreConfig: func() {
					stop()
					if got := len(m.Requests(http.MethodPost, tuplesPath)); got != 0 {
						t.Errorf("POST %s: got %d requests after the failed list, want none",
							tuplesPath, got)
					}
				},
				Config: config,
				Check: m.CheckRequests(http.MethodPost, tuplesPath, `{"subject": "folder:reports",
					"relation": "parent", "object": "document:memo"}`),
			},
		},
	})
}

// wordsPattern matches text with any run of spaces in place of each space, so that
// it matches the line breaks Terraform wraps a diagnostic with.
func wordsPattern(text string) string {
	return strings.Join(strings.Fields(regexp.QuoteMeta(text)), `\s+`)
}

// TestRelationshipTupleInvalidArguments checks the plan-time errors of the
// arguments a configuration can get wrong. The tests of package provider check
// the relation named by ID.
func TestRelationshipTupleInvalidArguments(t *testing.T) {
	mockpermit.New(t)
	tests := []struct {
		name, arguments string
		wantError       *regexp.Regexp
	}{
		{
			name: "subject without an instance",
			arguments: `
  subject  = "folder"
  relation = "parent"
  object   = "document:memo"`,
			wantError: regexp.MustCompile(`(?s)Invalid resource instance.*` +
				wordsPattern(`subject is "folder". Write the instance as `+
					`resource_key:instance_key`)),
		},
		{
			name: "object with a resource ID",
			arguments: `
  subject  = "folder:reports"
  relation = "parent"
  object   = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60:memo"`,
			wantError: regexp.MustCompile(`(?s)Expected a key, got an ID.*` +
				wordsPattern(`whose resource "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60" has the form `+
					`of a Permit ID`)),
		},
		{
			name: "relation missing",
			arguments: `
  subject = "folder:reports"
  object  = "document:memo"`,
			wantError: regexp.MustCompile(`The argument "relation" is required`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config: `resource "permitio_relationship_tuple" "this" {` +
							tt.arguments + "\n}\n",
						PlanOnly:    true,
						ExpectError: tt.wantError,
					},
				},
			})
		})
	}
}
