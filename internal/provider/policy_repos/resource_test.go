package policy_repos_test

import (
	"bytes"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	address = "permitio_policy_repo.policies"
	// The repositories of the mock's project and of its other project.
	reposPath      = "/v2/projects/" + mockpermit.ProjectID + "/repos"
	otherReposPath = "/v2/projects/" + mockpermit.OtherProjectID + "/repos"
	stored         = "policy_repos/" + mockpermit.ProjectKey + ":policies"
	privateKey     = "-----BEGIN OPENSSH PRIVATE KEY-----"
)

// policiesConfig returns the policies repository with arguments, which set its
// project and optional arguments.
func policiesConfig(arguments string) string {
	return fmt.Sprintf(`
resource "permitio_policy_repo" "policies" {
  key = "policies"
  url = "git@github.com:acme/policies.git"
  credentials = {
    username    = "git"
    private_key = %q
  }
  %s
}
`, privateKey, arguments)
}

// TestPolicyRepoCreateRefreshImportDestroy creates a repository with a
// project-level API key and no environment in the provider, in the provider's
// project, with the API's defaults; checks that a refresh after Permit validates
// and activates it shows that without planning a change; imports it, which leaves
// the private key out; and destroys it.
func TestPolicyRepoCreateRefreshImportDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	m.SetKeyLevel(mockpermit.ProjectLevel)
	config := policiesConfig(`activate_when_validated = true`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "main_branch_name", "main"),
					resource.TestCheckResourceAttr(address, "activate_when_validated", "true"),
					resource.TestCheckResourceAttr(address, "credentials.username", "git"),
					resource.TestCheckResourceAttr(address, "credentials.private_key",
						privateKey),
					resource.TestCheckNoResourceAttr(address, "credentials.public_key"),
					resource.TestCheckResourceAttr(address, "status", "pending"),
					resource.TestCheckResourceAttr(address, "active", "false"),
					m.CheckRequests(http.MethodPost, reposPath, `{"key": "policies",
						"url": "git@github.com:acme/policies.git", "main_branch_name": "main",
						"activate_when_validated": true, "credentials": {"username": "git",
						"private_key": "`+privateKey+`"}}`),
				),
			},
			{
				PreConfig: m.ValidatePolicyRepos,
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "status", "valid"),
					resource.TestCheckResourceAttr(address, "active", "true"),
					resource.TestCheckResourceAttr(address, "credentials.private_key",
						privateKey),
				),
			},
			{
				ResourceName:            address,
				ImportState:             true,
				ImportStateId:           mockpermit.ProjectID + ":policies",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"credentials.private_key"},
			},
		},
	})

	if got := len(m.Requests(http.MethodDelete, reposPath+"/"+mockpermit.ObjectID(1))); got != 1 {
		t.Errorf("destroy sent %d deletes of the repository, want 1", got)
	}
}

// TestPolicyRepoEveryArgument creates a repository with every argument, then
// checks that a refresh after Permit finds it invalid shows that, and that the
// repository stays inactive while another repository of the project is active.
func TestPolicyRepoEveryArgument(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	config := `
resource "permitio_policy_repo" "policies" {
  project                 = "` + mockpermit.OtherProjectKey + `"
  key                     = "policies"
  url                     = "ssh://git@git.example.com/acme/policies.git"
  main_branch_name        = "release"
  activate_when_validated = false
  credentials = {
    username    = "deploy"
    private_key = "` + privateKey + `"
    public_key  = "ssh-ed25519 AAAA"
  }
}

resource "permitio_policy_repo" "active" {
  project                 = "` + mockpermit.OtherProjectKey + `"
  key                     = "active-one"
  url                     = "git@github.com:acme/active.git"
  activate_when_validated = true
  credentials = {
    username    = "git"
    private_key = "other"
  }
}
`
	otherStored := "policy_repos/" + mockpermit.OtherProjectKey + ":policies"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project",
						mockpermit.OtherProjectKey),
					resource.TestCheckResourceAttr(address, "url",
						"ssh://git@git.example.com/acme/policies.git"),
					resource.TestCheckResourceAttr(address, "main_branch_name", "release"),
					resource.TestCheckResourceAttr(address, "activate_when_validated", "false"),
					resource.TestCheckResourceAttr(address, "credentials.username", "deploy"),
					resource.TestCheckResourceAttr(address, "credentials.public_key",
						"ssh-ed25519 AAAA"),
					m.CheckStoredJSON(otherStored, "credentials", `{"auth_type":"ssh",`+
						`"private_key":"`+privateKey+`","public_key":"ssh-ed25519 AAAA",`+
						`"username":"deploy"}`),
				),
			},
			{
				PreConfig: func() {
					m.ValidatePolicyRepos()
					m.SetStored(otherStored, map[string]any{"status": "invalid"})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "status", "invalid"),
					resource.TestCheckResourceAttr(address, "active", "false"),
					resource.TestCheckResourceAttr("permitio_policy_repo.active", "active",
						"true"),
				),
			},
		},
	})
}

// TestPolicyRepoImportThenApply imports a repository created outside Terraform,
// which leaves the private key out of the state, and checks that the next apply
// puts the configuration's key in the state without replacing the repository,
// after which a changed key replaces it.
func TestPolicyRepoImportThenApply(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	config := policiesConfig(`project = "` + mockpermit.ProjectKey + `"`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					createOutsideTerraform(t, m, mockpermit.ProjectKey, `{"key": "policies",
						"url": "git@github.com:acme/policies.git",
						"credentials": {"username": "git", "private_key": "`+privateKey+`"}}`)
				},
				Config:             config,
				ResourceName:       address,
				ImportState:        true,
				ImportStateId:      mockpermit.ProjectKey + ":policies",
				ImportStatePersist: true,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("imported %d objects, want 1", len(states))
					}
					attrs := states[0].Attributes
					if _, ok := attrs["credentials.private_key"]; ok {
						return fmt.Errorf("the import has a private key: %q", attrs)
					}
					if attrs["credentials.username"] != "git" || attrs["status"] != "pending" {
						return fmt.Errorf("the import has %q, want the repository's", attrs)
					}
					return nil
				},
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "credentials.private_key",
						privateKey),
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "status", "pending"),
					resource.TestCheckResourceAttr(address, "active", "false"),
					checkRequestCount(m, http.MethodPost, "/v2/projects/"+
						mockpermit.ProjectKey+"/repos", 1),
				),
			},
			{
				Config: strings.Replace(config, privateKey, "another key", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "credentials.private_key",
						"another key"),
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(2)),
				),
			},
		},
	})
}

// TestPolicyRepoProjectByKeyOrID creates a repository in the project that its
// project argument names by ID, and checks that naming the same project by its ID
// in another form, without a read, or by key, after a read of the repository in
// the project by key, only changes the state, while naming another project
// replaces it. It then leaves project out, which keeps the repository in the
// provider's project, named by key, without a change, and imports it by the key
// of its project and its own ID.
func TestPolicyRepoProjectByKeyOrID(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	m.SetKeyLevel(mockpermit.ProjectLevel)
	upperOtherProjectID := strings.ToUpper(mockpermit.OtherProjectID)
	repo := "/repos/" + mockpermit.ObjectID(1)
	upperPath := "/v2/projects/" + upperOtherProjectID + repo
	keyPath := "/v2/projects/" + mockpermit.OtherProjectKey + repo

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: policiesConfig(`project = "` + mockpermit.OtherProjectID + `"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project",
						mockpermit.OtherProjectID),
					checkRequestCount(m, http.MethodPost, otherReposPath, 1),
				),
			},
			{
				Config: policiesConfig(`project = "` + upperOtherProjectID + `"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "project", upperOtherProjectID),
					// The plan reads nothing; the update reads the repository.
					checkRequestCount(m, http.MethodGet, upperPath, 1),
				),
			},
			{
				Config: policiesConfig(`project = "` + mockpermit.OtherProjectKey + `"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "project",
						mockpermit.OtherProjectKey),
					resource.TestCheckResourceAttr(address, "credentials.private_key",
						privateKey),
					// Terraform plans the change twice, for the plan and for the apply,
					// and the update reads the repository once more.
					checkRequestCount(m, http.MethodGet, keyPath, 3),
					checkRequestCount(m, http.MethodPost, otherReposPath, 1),
				),
			},
			{
				Config: policiesConfig(`project = "` + mockpermit.ProjectKey + `"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(2)),
					m.CheckStored(stored),
				),
			},
			{
				Config: policiesConfig(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectKey),
			},
			{
				ResourceName:            address,
				ImportState:             true,
				ImportStateId:           mockpermit.ProjectKey + ":" + mockpermit.ObjectID(2),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"credentials.private_key"},
			},
		},
	})

	m.AssertRoutesHit(mockpermit.PolicyRepos)
}

// TestPolicyRepoProjectKeysThatDifferInDashesOrCase moves a repository between
// two projects whose keys differ only in a dash, and checks that Terraform plans
// a replacement, then names the project by a key that differs from its own only
// in case, which names no project, and checks that the apply fails: unlike IDs,
// such keys name different projects.
func TestPolicyRepoProjectKeysThatDifferInDashesOrCase(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos, mockpermit.Projects)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	config := func(project string) string {
		return `
resource "permitio_project" "dashed" {
  key  = "team-a"
  name = "Team A"
}

resource "permitio_project" "undashed" {
  key  = "teama"
  name = "Team A without a dash"
}
` + strings.Replace(policiesConfig(`project = "`+project+`"`), `key = "policies"`,
			`key = "policies"
  depends_on = [permitio_project.dashed, permitio_project.undashed]`, 1)
	}
	teamAReposPath := "/v2/projects/teama/repos"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config("team-a"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", "team-a"),
					m.CheckStored("policy_repos/team-a:policies", "projects/team-a", "projects/teama"),
				),
			},
			{
				Config: config("teama"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", "teama"),
					m.CheckStored("policy_repos/teama:policies", "projects/team-a", "projects/teama"),
					checkRequestCount(m, http.MethodPost, teamAReposPath, 1),
				),
			},
			{
				Config:      config("TeamA"),
				ExpectError: regexp.MustCompile(`Permit.io project not found`),
			},
		},
	})
}

// TestPolicyRepoProjectUnknownAtPlan names the project of a repository with a
// value made from the status of another repository, which the same apply
// replaces, so that the project is unknown at plan. Terraform plans an update,
// not a replacement: when the project turns out to be the repository's own, the
// apply changes only the state.
func TestPolicyRepoProjectUnknownAtPlan(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	other := func(key string) string {
		return `
resource "permitio_policy_repo" "other" {
  project = "` + mockpermit.ProjectKey + `"
  key     = "` + key + `"
  url     = "git@github.com:acme/other.git"
  credentials = {
    username    = "git"
    private_key = "other"
  }
}
`
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: policiesConfig(`project = "`+mockpermit.ProjectKey+`"`) + other("other"),
			},
			{
				Config: policiesConfig(`project = "${substr(permitio_policy_repo.other.status, `+
					`0, 0)}`+mockpermit.ProjectKey+`"`) + other("renamed"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(address, tfjsonpath.New("project")),
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectKey),
					m.CheckStored(stored,
						"policy_repos/"+mockpermit.ProjectKey+":renamed"),
					// The only delete is that of the replaced repository.
					func(*terraform.State) error {
						deletes := m.RequestsUnder(http.MethodDelete, "/v2/projects/")
						if len(deletes) != 1 {
							return fmt.Errorf("sent %d deletes, want 1", len(deletes))
						}
						return nil
					},
				),
			},
		},
	})
}

// TestPolicyRepoUnknownProjectFailsTheApply moves a repository to a project that
// does not exist, and checks that the plan plans an update, not a replacement, and
// that the apply fails with an error on project without changing the repository
// or its state, so that nothing is deleted.
func TestPolicyRepoUnknownProjectFailsTheApply(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	config := policiesConfig(`project = "` + mockpermit.ProjectKey + `"`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: config},
			{
				Config:             policiesConfig(`project = "missing-project"`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: policiesConfig(`project = "missing-project"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				ExpectError: regexp.MustCompile(`(?s)Permit.io project not found.*` +
					`"missing-project".*404.*stays in its project`),
			},
			{
				PreConfig: func() {
					if got := m.RequestsUnder(http.MethodDelete, "/v2/projects/"); len(got) != 0 {
						t.Errorf("the failed apply sent %d deletes, want none", len(got))
					}
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckStored(stored),
					checkRequestCount(m, http.MethodPost, "/v2/projects/"+
						mockpermit.ProjectKey+"/repos", 1),
				),
			},
		},
	})
}

// TestPolicyRepoMovesToAProjectTheApplyCreates moves a repository to a project
// that the same apply creates, named by its key, which is known at plan although
// the project does not exist yet. The plan plans an update; once the project
// exists, Terraform plans the repository again during the apply, which then
// replaces it, so Terraform fails the apply without changing the repository. The
// next apply replaces it in the new project.
func TestPolicyRepoMovesToAProjectTheApplyCreates(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Projects, mockpermit.PolicyRepos)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	moved := `
resource "permitio_project" "billing" {
  key  = "billing"
  name = "Billing"
}
` + policiesConfig(`project = permitio_project.billing.key`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: policiesConfig(`project = "` + mockpermit.ProjectKey + `"`)},
			{
				Config: moved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				ExpectError: regexp.MustCompile(`Provider produced inconsistent final plan`),
			},
			{
				PreConfig: func() {
					if got := m.RequestsUnder(http.MethodDelete, "/v2/projects/"); len(got) != 0 {
						t.Errorf("the failed apply sent %d deletes, want none", len(got))
					}
				},
				Config: moved,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", "billing"),
					m.CheckStored("projects/billing", "policy_repos/billing:policies"),
				),
			},
		},
	})
}

// TestPolicyRepoFollowsTheProviderProject manages a repository that leaves its
// project out with an organization-level API key: it is created in the project
// the provider names, replaced when the provider names another, and kept where it
// is when the provider names none.
func TestPolicyRepoFollowsTheProviderProject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ScopeLookups, mockpermit.PolicyRepos)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	t.Setenv("PERMITIO_PROJECT", mockpermit.ProjectKey)
	otherStored := "policy_repos/" + mockpermit.OtherProjectKey + ":policies"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: policiesConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectID),
					m.CheckStored(stored),
				),
			},
			{
				PreConfig: func() { t.Setenv("PERMITIO_PROJECT", mockpermit.OtherProjectKey) },
				Config:    policiesConfig(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.OtherProjectID),
					m.CheckStored(otherStored),
				),
			},
			{
				PreConfig: func() { t.Setenv("PERMITIO_PROJECT", "") },
				Config:    policiesConfig(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: m.CheckStored(otherStored),
			},
		},
	})
}

// TestPolicyRepoNeedsAProject plans a repository without a project with an
// organization-level API key and no project in the provider, and checks that the
// plan fails with an error that says where to set one.
func TestPolicyRepoNeedsAProject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	m.SetKeyLevel(mockpermit.OrganizationLevel)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config:      policiesConfig(""),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Missing Permit.io project`),
			},
		},
	})
	if got := m.RequestsUnder(http.MethodPost, "/v2/projects/"); len(got) != 0 {
		t.Errorf("the failed plan sent %d creates, want none", len(got))
	}
}

// TestPolicyRepoProjectReadErrorFailsThePlan moves a repository to a project it
// names by key, and fails the read of the repository in it, or of the project,
// that tell whether that is its own project, another one or none: the plan fails
// instead of replacing the repository.
func TestPolicyRepoProjectReadErrorFailsThePlan(t *testing.T) {
	tests := []struct {
		name, path, wantError string
	}{
		{
			name: "repository",
			path: "/v2/projects/" + mockpermit.ProjectKey + "/repos/" + mockpermit.ObjectID(1),
			wantError: `(?s)Unable to read policy repository.*403 Forbidden.*in the project "` +
				mockpermit.ProjectKey + `"`,
		},
		{
			name: "project", path: "/v2/projects/" + mockpermit.ProjectKey,
			wantError: `(?s)Unable to read project.*403 Forbidden.*before it moves\s+the\s+` +
				`policy\s+repository "policies"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.PolicyRepos)
			var stop func()

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{Config: policiesConfig(`project = "` + mockpermit.OtherProjectID + `"`)},
					{
						PreConfig: func() {
							stop = m.FailRequests(http.MethodGet, tt.path, http.StatusForbidden, 0)
						},
						Config:      policiesConfig(`project = "` + mockpermit.ProjectKey + `"`),
						ExpectError: regexp.MustCompile(tt.wantError),
					},
				},
			})
			stop()
		})
	}
}

// TestPolicyRepoAPIErrors fails the refresh of the project's active repository,
// and the read with which the update takes the repository into the state, and
// checks that each fails the apply with an error that names the repository and
// the API's status, and, for a repository that is gone since the plan, says what
// to do. The provider package's tables fail the create, the refresh of the
// repository and the delete of every resource type.
func TestPolicyRepoAPIErrors(t *testing.T) {
	byKeyPath := "/v2/projects/" + mockpermit.ProjectKey + "/repos/" + mockpermit.ObjectID(1)
	byKeyConfig := policiesConfig(`project = "` + mockpermit.ProjectKey + `"`)
	tests := []struct {
		name, method, path, config string
		status                     int
		// after is how many requests to path succeed before the fault.
		after     int
		wantError string
	}{
		{
			name: "read active", method: http.MethodGet, path: reposPath + "/active",
			config: policiesConfig(""), status: http.StatusInternalServerError,
			wantError: `Unable to read policy repository(?s).*"policies".*` +
				`500 Internal Server Error`,
		},
		{
			// The plan and the plan during the apply read the repository in the
			// project by key to tell that it is the repository's own; the update
			// reads it there a third time.
			name: "update", method: http.MethodGet, path: byKeyPath, config: byKeyConfig,
			status: http.StatusInternalServerError, after: 2,
			wantError: `Unable to update policy repository(?s).*"policies".*` +
				`500 Internal Server Error`,
		},
		{
			name: "update of a repository gone since the plan", method: http.MethodGet,
			path: byKeyPath, config: byKeyConfig, status: http.StatusNotFound, after: 2,
			wantError: `Unable to update policy repository(?s).*"policies".*404 Not Found.*` +
				`not\s+in\s+the\s+project\s+"` + mockpermit.ProjectKey + `".*Run\s+terraform\s+` +
				`plan\s+or\s+apply\s+again`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.PolicyRepos)
			m.SetKeyLevel(mockpermit.ProjectLevel)
			var stop func()

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{Config: policiesConfig("")},
					{
						PreConfig: func() {
							stop = m.FailRequests(tt.method, tt.path, tt.status, tt.after)
						},
						Config:      tt.config,
						ExpectError: regexp.MustCompile(tt.wantError),
					},
					{
						PreConfig: func() { stop() },
						Config:    policiesConfig(""),
						Check:     m.CheckStored(stored),
					},
				},
			})
		})
	}
}

// TestPolicyRepoCreateConflict creates a repository with the key of one that
// exists, and checks that the apply fails with the command that imports it.
func TestPolicyRepoCreateConflict(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	createOutsideTerraform(t, m, mockpermit.ProjectID, `{"key": "policies", "url": "u",
		"credentials": {"username": "git", "private_key": "key"}}`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored(stored),
		Steps: []resource.TestStep{
			{
				Config: policiesConfig(""),
				ExpectError: regexp.MustCompile(`(?s)Unable to create policy repository.*409.*` +
					`terraform import permitio_policy_repo.<name>\s+"` + mockpermit.ProjectID +
					`:policies"`),
			},
		},
	})
}

// TestPolicyRepoRejectsReservedKeys validates a repository with each key that
// names a route of the project's active repository, in any case, as the API
// rejects them, and checks that it fails.
func TestPolicyRepoRejectsReservedKeys(t *testing.T) {
	mockpermit.New(t)
	for _, key := range []string{"active", "disable", "Active", "DISABLE"} {
		t.Run(key, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config: strings.Replace(policiesConfig(""), `key = "policies"`,
							`key = "`+key+`"`, 1),
						PlanOnly: true,
						ExpectError: regexp.MustCompile(`(?s)none\s+of.*active.*disable.*` +
							`got:\s+"` + key + `"`),
					},
				},
			})
		})
	}
}

// TestPolicyRepoKeyForms plans a repository with keys of each character the API
// takes in a key, and checks that the plan creates it, then validates one with
// keys the API rejects, and checks that it fails.
func TestPolicyRepoKeyForms(t *testing.T) {
	mockpermit.New(t)
	withKey := func(key string) string {
		return strings.Replace(policiesConfig(""), `key = "policies"`, `key = "`+key+`"`, 1)
	}
	for _, key := range []string{"policies-eu", "policies_2", "Policies", "a", "-_-"} {
		t.Run(key, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{Config: withKey(key), PlanOnly: true, ExpectNonEmptyPlan: true},
				},
			})
		})
	}
	for _, key := range []string{"", "my policies", "team:policies", "policies.v2", "politiques-é"} {
		t.Run(key, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config:   withKey(key),
						PlanOnly: true,
						ExpectError: regexp.MustCompile(
							`must\s+hold\s+only\s+letters,\s+digits,\s+-\s+and\s+_`),
					},
				},
			})
		})
	}
}

// TestPolicyRepoURLForms plans a repository with each SSH URL form the API takes,
// and checks that the plan creates it, then validates one with each URL the API
// rejects, such as an HTTPS URL, and checks that it fails.
func TestPolicyRepoURLForms(t *testing.T) {
	mockpermit.New(t)
	withURL := func(url string) string {
		return strings.Replace(policiesConfig(""), `"git@github.com:acme/policies.git"`,
			`"`+url+`"`, 1)
	}
	for _, url := range []string{
		"git@github.com:acme/policies.git",
		"git@github.com:acme/policies",
		"git@git.example.com:group/sub-group/policies_v2.git",
		"ssh://git@git.example.com/acme/policies.git",
		"ssh://git@git.example.com:2222/acme/policies.git",
		"ssh://deploy.user@git.example.com/policies",
	} {
		t.Run(url, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{Config: withURL(url), PlanOnly: true, ExpectNonEmptyPlan: true},
				},
			})
		})
	}
	for _, url := range []string{
		"https://github.com/acme/policies.git",
		"http://git.example.com/acme/policies.git",
		"github.com:acme/policies.git",
		"git@github.com",
		"git@github.com:",
		"ssh://git.example.com/acme/policies.git",
		"ssh://git@git.example.com",
		"ssh://git@git.example.com:port/acme/policies.git",
		"git@github.com:acme/policies.git ",
	} {
		t.Run(url, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config:      withURL(url),
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(`must\s+be\s+an\s+SSH\s+URL`),
					},
				},
			})
		})
	}
}

// createOutsideTerraform creates a repository in project in the mock with body, as
// a change outside Terraform would.
func createOutsideTerraform(t *testing.T, m *mockpermit.Server, project, body string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		m.URL+"/v2/projects/"+project+"/repos", bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("creating the repository: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("creating the repository: status %d, want 200", response.StatusCode)
	}
}

// checkRequestCount checks that the mock received want requests with method and
// path so far.
func checkRequestCount(m *mockpermit.Server, method, path string,
	want int,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := len(m.Requests(method, path)); got != want {
			return fmt.Errorf("%s %s: got %d requests, want %d", method, path, got, want)
		}
		return nil
	}
}
