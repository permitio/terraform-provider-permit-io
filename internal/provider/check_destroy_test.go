package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/terraform"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/relationship_tuples"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/user_attributes"
)

// testAccCheckDestroy asks the Permit API for every managed object in the state
// Terraform just destroyed. A 404 means the object is gone; an object that is still
// there, or any other error, fails the test.
func testAccCheckDestroy(s *terraform.State) error {
	ctx := context.Background()
	client, err := testAccPermitClient()
	if err != nil {
		return fmt.Errorf("building the client for the destroy check: %w", err)
	}
	for address, rs := range s.RootModule().Resources {
		if strings.HasPrefix(address, "data.") {
			continue
		}
		exists, err := testAccObjectExists(ctx, client, rs)
		if err != nil {
			return fmt.Errorf("checking that %s was destroyed: %w", address, err)
		}
		if exists {
			return fmt.Errorf("%s still exists in Permit after destroy", address)
		}
	}
	return nil
}

func testAccObjectExists(
	ctx context.Context, client *permit.Client, rs *terraform.ResourceState,
) (bool, error) {
	attrs := rs.Primary.Attributes
	var err error
	switch rs.Type {
	case "permitio_resource":
		return testAccSchemaObjectExists(ctx, "resources", attrs["key"])
	case "permitio_role":
		if attrs["resource"] != "" {
			return testAccSchemaObjectExists(ctx, "resources", attrs["resource"], "roles",
				attrs["key"])
		}
		return testAccSchemaObjectExists(ctx, "roles", attrs["key"])
	case "permitio_user_set", "permitio_resource_set":
		return testAccSchemaObjectExists(ctx, "condition_sets", attrs["key"])
	case "permitio_proxy_config":
		return testAccProxyConfigExists(ctx, attrs["key"])
	case "permitio_relation":
		_, err = client.ResourceRelations.Get(ctx, attrs["object_resource"], attrs["key"])
	case "permitio_user_attribute":
		return testAccSchemaObjectExists(ctx, "resources", user_attributes.UserKey, "attributes",
			attrs["key"])
	case "permitio_tenant":
		_, err = client.Tenants.Get(ctx, attrs["key"])
	case "permitio_role_derivation":
		return testAccRoleDerivationExists(ctx, client, attrs)
	case "permitio_resource_instance":
		_, err = client.ResourceInstances.Get(ctx, attrs["resource"]+":"+attrs["key"])
	case "permitio_role_assignment":
		return testAccAssignmentExists(ctx, client, testAccAssignmentKeys{
			user: attrs["user"], role: attrs["role"], tenant: attrs["tenant"],
		})
	case "permitio_resource_instance_role_assignment":
		return testAccAssignmentExists(ctx, client, testAccAssignmentKeys{
			user: attrs["user"], role: attrs["role"], tenant: attrs["tenant"],
			instance: attrs["resource"] + ":" + attrs["resource_instance"],
		})
	case "permitio_group_resource_instance_role_assignment":
		return testAccGroupRoleExists(ctx, testAccGroupRoleKeys{
			group: attrs["group"], role: attrs["role"], resource: attrs["resource"],
			instance: attrs["resource_instance"],
		})
	case "permitio_resource_action_group":
		_, err = client.ResourceActionGroups.Get(ctx, attrs["resource"], attrs["key"])
	case "permitio_user":
		_, err = client.Users.Get(ctx, attrs["key"])
	case "permitio_relationship_tuple":
		return testAccRelationshipTupleExists(ctx, attrs)
	case "permitio_group":
		return testAccGroupExists(ctx, attrs["resource_type"], attrs["key"])
	case "permitio_role_derivation_conditions":
		return testAccDerivationConditionsSet(ctx, client, attrs)
	case "permitio_elements_config":
		return testAccElementsConfigExists(ctx, attrs["key"])
	case "permitio_environment":
		return testAccEnvironmentExists(ctx, attrs["project_id"], attrs["key"])
	case "permitio_group_member":
		return testAccGroupListHas(ctx, attrs["group"], "users", "key", attrs["user"])
	case "permitio_group_nesting":
		return testAccGroupListHas(ctx, attrs["parent_group"], "children",
			"group_instance_key", attrs["child_group"])
	case "permitio_project":
		return testAccProjectExists(ctx, attrs["key"])
	case "permitio_api_key":
		return testAccAPIKeyExists(ctx, attrs["id"])
	case "permitio_policy_repo":
		return testAccPolicyRepoExists(ctx, attrs["project"], attrs["id"])
	case "permitio_condition_set_rule":
		return testAccConditionSetRuleExists(ctx, client, attrs)
	default:
		return false, fmt.Errorf("no destroy check for resource type %s", rs.Type)
	}
	return testAccExistsFromErr(err)
}

// testAccConditionSetRuleExists lists the rules of the rule's sets and permission.
// A rule that names a role or a resource is listed by the key of the set the API
// generates for it, which is the key after "__autogen_".
func testAccConditionSetRuleExists(
	ctx context.Context, client *permit.Client, attrs map[string]string,
) (bool, error) {
	setKey := func(key, flag string) string {
		if attrs[flag] == "true" && !strings.HasPrefix(key, "__autogen_") {
			return "__autogen_" + key
		}
		return key
	}
	_, action, found := strings.Cut(attrs["permission"], ":")
	if !found {
		action = attrs["permission"]
	}
	rules, err := client.ConditionSetRules.List(ctx, &permit.ConditionSetRulesListOptions{
		UserSet:     setKey(attrs["user_set"], "is_role"),
		Permission:  action,
		ResourceSet: setKey(attrs["resource_set"], "is_resource"),
	})
	if err != nil {
		return testAccExistsFromErr(err)
	}
	return len(rules.Data) > 0, nil
}

// testAccRoleDerivationExists looks for the derivation among the grants of its
// target role. The derivation is gone when the grant is missing or the role is.
func testAccRoleDerivationExists(
	ctx context.Context, client *permit.Client, attrs map[string]string,
) (bool, error) {
	role, err := client.ResourceRoles.Get(ctx, attrs["resource"], attrs["to_role"])
	if err != nil {
		return testAccExistsFromErr(err)
	}
	if role.GrantedTo == nil {
		return false, nil
	}
	for _, grant := range role.GrantedTo.UsersWithRole {
		if grant.Role == attrs["role"] && grant.OnResource == attrs["on_resource"] &&
			grant.LinkedByRelation == attrs["linked_by"] {
			return true, nil
		}
	}
	return false, nil
}

// testAccDerivationConditionsSet reports whether the conditions of the role are
// still set: destroying them sets no_direct_roles_on_object back to false, and a
// role that is gone, or that no derivation has granted, has none.
func testAccDerivationConditionsSet(
	ctx context.Context, client *permit.Client, attrs map[string]string,
) (bool, error) {
	role, err := client.ResourceRoles.Get(ctx, attrs["resource"], attrs["role"])
	if err != nil {
		return testAccExistsFromErr(err)
	}
	if role.GrantedTo == nil {
		return false, nil
	}
	return role.GrantedTo.When != nil && role.GrantedTo.When.NoDirectRolesOnObject, nil
}

// testAccAssignmentKeys names a user's role assignment by keys: in the tenant itself
// when instance is empty, or else on instance, which is resource:instance as the API
// lists it.
type testAccAssignmentKeys struct {
	user, role, tenant, instance string
}

func (k testAccAssignmentKeys) String() string {
	where := "tenant " + k.tenant
	if k.instance != "" {
		where += " on " + k.instance
	}
	return fmt.Sprintf("the assignment of role %s to user %s in %s", k.role, k.user, where)
}

// testAccFindAssignment returns the user's role assignment with these keys, and
// whether there is one. It lists the user's assignments without filtering by role or
// tenant, so that it still works once those are destroyed, and reads one page of
// 100, the most the API gives: an acceptance test's user is its own and has two
// assignments at most.
func testAccFindAssignment(
	ctx context.Context, client *permit.Client, keys testAccAssignmentKeys,
) (models.RoleAssignmentRead, bool, error) {
	assignments, err := client.RoleAssignments.List(ctx, &permit.RoleAssignmentsListOptions{
		ListOptions: permit.ListOptions{Page: 1, PerPage: 100},
		Users:       []string{keys.user},
	})
	if err != nil {
		return models.RoleAssignmentRead{}, false,
			fmt.Errorf("listing the role assignments of user %s: %w", keys.user, err)
	}
	for _, a := range assignments.Data {
		if a.User == keys.user && a.Role == keys.role && a.Tenant == keys.tenant &&
			a.ResourceInstance == keys.instance {
			return a, true, nil
		}
	}
	return models.RoleAssignmentRead{}, false, nil
}

func testAccAssignmentExists(
	ctx context.Context, client *permit.Client, keys testAccAssignmentKeys,
) (bool, error) {
	_, found, err := testAccFindAssignment(ctx, client, keys)
	if err != nil {
		return testAccExistsFromErr(err)
	}
	return found, nil
}

// testAccSchemaObjectExists asks for the schema object at the path of segments through
// the provider's own HTTP client, without decoding it: the SDK cannot decode the object
// and object_array attribute types, nor a role attribute that is not a string.
func testAccSchemaObjectExists(ctx context.Context, segments ...string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	err = api.Do(ctx, http.MethodGet, api.SchemaURL(segments...), nil, nil)
	return testAccExistsFromErr(err)
}

// testAccProxyConfigExists asks for the proxy config with this key through the
// provider's own HTTP client, as the provider reads it: the SDK cannot decode the
// secret of a Headers proxy config.
func testAccProxyConfigExists(ctx context.Context, key string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	err = api.Do(ctx, http.MethodGet, api.FactsURL("proxy_configs", key), nil, nil)
	return testAccExistsFromErr(err)
}

// testAccElementsConfigExists reads the Elements config with key key: the SDK has
// no call for it.
func testAccElementsConfigExists(ctx context.Context, key string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	err = api.Do(ctx, http.MethodGet, api.ElementsURL("config", key), nil, nil)
	return testAccExistsFromErr(err)
}

// testAccRelationshipTupleExists looks for the tuple in the list of the tuples with
// its subject, relation and object, in one page read as the provider reads it, a
// bare array or a page object: the API has no request that reads one tuple. The
// tuple is gone when the list lacks it, or answers 404 because an instance or the
// relation is gone.
func testAccRelationshipTupleExists(ctx context.Context, attrs map[string]string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	query := url.Values{
		"subject": {attrs["subject"]}, "relation": {attrs["relation"]},
		"object": {attrs["object"]}, "page": {"1"}, "per_page": {"100"},
	}
	var tuples apiclient.Page[relationship_tuples.TupleRead]
	err = api.Do(ctx, http.MethodGet, api.FactsURL("relationship_tuples")+"?"+query.Encode(),
		nil, &tuples)
	if err != nil {
		return testAccExistsFromErr(err)
	}
	for _, tuple := range tuples.Data {
		if tuple.Subject == attrs["subject"] && tuple.Relation == attrs["relation"] &&
			tuple.Object == attrs["object"] {
			return true, nil
		}
	}
	return false, nil
}

// testAccGroupRoleKeys names a group's role on a resource instance by keys.
type testAccGroupRoleKeys struct {
	group, role, resource, instance string
}

// testAccGroupRoleExists looks for the role on the resource instance among the roles
// of the group, in one page: an acceptance test's group is its own and has one role.
// The role is gone when it is missing or the group is. The SDK has no groups API, so
// the request goes through the provider's own client, as the provider's do.
func testAccGroupRoleExists(ctx context.Context, keys testAccGroupRoleKeys) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	var page struct {
		Data []struct {
			Key      string `json:"key"`
			Resource struct {
				Key string `json:"key"`
			} `json:"resource"`
			ResourceInstance struct {
				Key string `json:"key"`
			} `json:"resource_instance"`
		} `json:"data"`
	}
	err = api.Do(ctx, http.MethodGet,
		api.SchemaURL("groups", keys.group, "roles")+"?page=1&per_page=100", nil, &page)
	if err != nil {
		return testAccExistsFromErr(
			fmt.Errorf("listing the roles of group %s: %w", keys.group, err))
	}
	for _, role := range page.Data {
		if role.Key == keys.role && role.Resource.Key == keys.resource &&
			role.ResourceInstance.Key == keys.instance {
			return true, nil
		}
	}
	return false, nil
}

// testAccGroupExists asks for the group of this resource type with this key
// through the provider's own client, as the provider reads it.
func testAccGroupExists(ctx context.Context, resourceType, key string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	err = api.Do(ctx, http.MethodGet,
		api.SchemaURL("groups", "direct", resourceType+":"+key), nil, nil)
	return testAccExistsFromErr(err)
}

// testAccEnvironmentExists reads the environment with key key in the project with
// ID projectID.
func testAccEnvironmentExists(ctx context.Context, projectID, key string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	err = api.Do(ctx, http.MethodGet, api.ProjectsURL(projectID, "envs", key), nil, nil)
	return testAccExistsFromErr(err)
}

// testAccAPIKeyExists reads the API key with ID id.
func testAccAPIKeyExists(ctx context.Context, id string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	err = api.Do(ctx, http.MethodGet, api.APIKeysURL(id), nil, nil)
	return testAccExistsFromErr(err)
}

// testAccGroupListHas looks for an item whose field is value in the first page of
// list, the users or the children of group: an acceptance test's group is its own
// and has few of either. The item is gone when it is missing or the group is.
func testAccGroupListHas(ctx context.Context, group, list, field, value string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	var page struct {
		Data []map[string]any `json:"data"`
	}
	err = api.Do(ctx, http.MethodGet,
		api.SchemaURL("groups", group, list)+"?page=1&per_page=100", nil, &page)
	if err != nil {
		return testAccExistsFromErr(fmt.Errorf("listing the %s of group %s: %w", list, group,
			err))
	}
	for _, item := range page.Data {
		if item[field] == value {
			return true, nil
		}
	}
	return false, nil
}

// testAccProjectExists reads the project with key key.
func testAccProjectExists(ctx context.Context, key string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	err = api.Do(ctx, http.MethodGet, api.ProjectsURL(key), nil, nil)
	return testAccExistsFromErr(err)
}

// testAccPolicyRepoExists reads the policy repository with ID id in project.
func testAccPolicyRepoExists(ctx context.Context, project, id string) (bool, error) {
	api, err := testAccAPIClient(ctx)
	if err != nil {
		return false, err
	}
	err = api.Do(ctx, http.MethodGet, api.ProjectsURL(project, "repos", id), nil, nil)
	return testAccExistsFromErr(err)
}

func testAccExistsFromErr(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	if common.IsNotFoundErr(err) {
		return false, nil
	}
	return false, err
}

// fakeScopeJSON is the API key scope the offline fakes answer with, so SDK calls
// resolve project "proj" and environment "env".
const fakeScopeJSON = `{"organization_id":"org","project_id":"proj","environment_id":"env"}`

type fakeReply struct {
	status int
	body   string
}

// newFakePermitAPI starts a fake Permit API and points testAccPermitClient at it. It
// answers the scope call, replies to other requests from replies or with 404, and
// returns a function listing the other requests it got as "METHOD /path".
func newFakePermitAPI(t *testing.T, replies map[string]fakeReply) func() []string {
	t.Helper()
	var (
		mu       sync.Mutex
		requests []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v2/api-key/scope" {
			_, _ = io.WriteString(w, fakeScopeJSON)
			return
		}
		request := r.Method + " " + r.URL.Path
		mu.Lock()
		requests = append(requests, request)
		mu.Unlock()
		reply, ok := replies[request]
		if !ok {
			reply = fakeReply{status: http.StatusNotFound, body: `{"detail":"not found"}`}
		}
		w.WriteHeader(reply.status)
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(server.Close)
	t.Setenv("PERMITIO_API_URL", server.URL)
	t.Setenv("PERMITIO_API_KEY", "fake-key")
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Sorted(slices.Values(requests))
	}
}

func testState(resources map[string]*terraform.ResourceState) *terraform.State {
	return &terraform.State{
		Modules: []*terraform.ModuleState{{Path: []string{"root"}, Resources: resources}},
	}
}

func testResourceState(resourceType string, attrs map[string]string) *terraform.ResourceState {
	return &terraform.ResourceState{
		Type:    resourceType,
		Primary: &terraform.InstanceState{Attributes: attrs},
	}
}

func TestCheckDestroy(t *testing.T) {
	const (
		resourceGet    = "GET /v2/schema/proj/env/resources/tfacc-1-doc"
		globalRoleGet  = "GET /v2/schema/proj/env/roles/tfacc-1-admin"
		fileRoleGet    = "GET /v2/schema/proj/env/resources/tfacc-1-file/roles/tfacc-1-reader"
		userSetGet     = "GET /v2/schema/proj/env/condition_sets/tfacc-1-users"
		resSetGet      = "GET /v2/schema/proj/env/condition_sets/tfacc-1-docs"
		proxyGet       = "GET /v2/facts/proj/env/proxy_configs/tfacc-1-proxy"
		relationGet    = "GET /v2/schema/proj/env/resources/tfacc-1-file/relations/tfacc-1-parent"
		attributeGet   = "GET /v2/schema/proj/env/resources/__user/attributes/tfacc_1_attr"
		tenantGet      = "GET /v2/facts/proj/env/tenants/tfacc-1-acme"
		toRoleGet      = "GET /v2/schema/proj/env/resources/tfacc-1-file/roles/tfacc-1-admin"
		instanceGet    = "GET /v2/facts/proj/env/resource_instances/tfacc-1-doc:tfacc-1-readme"
		assignments    = "GET /v2/facts/proj/env/role_assignments"
		groupRoles     = "GET /v2/schema/proj/env/groups/tfacc-1-team/roles"
		actionGroup    = "GET /v2/schema/proj/env/resources/tfacc-1-doc/action_groups/tfacc-1-editors"
		userGet        = "GET /v2/facts/proj/env/users/tfacc-1-alice"
		tuples         = "GET /v2/facts/proj/env/relationship_tuples"
		groupGet       = "GET /v2/schema/proj/env/groups/direct/tfacc-1-type:tfacc-1-team"
		conditionsGet  = "GET /v2/schema/proj/env/resources/tfacc-1-file/roles/tfacc-1-editor"
		environmentGet = "GET /v2/projects/tfacc-1-project-id/envs/tfacc-1-staging"
		projectGet     = "GET /v2/projects/tfacc-1-billing"
		elementsGet    = "GET /v2/elements/proj/env/config/tfacc-1-users"
		teamUsers      = "GET /v2/schema/proj/env/groups/tfacc-1-team/users"
		teamChildren   = "GET /v2/schema/proj/env/groups/tfacc-1-team/children"
		apiKeyGet      = "GET /v2/api-key/tfacc-1-key" //nolint:gosec // G101: a request, not a key.
		policyRepoGet  = "GET /v2/projects/tfacc-1-project/repos/tfacc-1-repo-id"
		setRules       = "GET /v2/facts/proj/env/set_rules"
	)
	state := testState(map[string]*terraform.ResourceState{
		"permitio_resource.doc": testResourceState("permitio_resource",
			map[string]string{"key": "tfacc-1-doc"}),
		"permitio_role.global": testResourceState("permitio_role",
			map[string]string{"key": "tfacc-1-admin"}),
		"permitio_role.reader": testResourceState("permitio_role",
			map[string]string{"key": "tfacc-1-reader", "resource": "tfacc-1-file"}),
		"permitio_user_set.users": testResourceState("permitio_user_set",
			map[string]string{"key": "tfacc-1-users"}),
		"permitio_resource_set.docs": testResourceState("permitio_resource_set",
			map[string]string{"key": "tfacc-1-docs"}),
		"permitio_proxy_config.proxy": testResourceState("permitio_proxy_config",
			map[string]string{"key": "tfacc-1-proxy"}),
		"permitio_relation.parent": testResourceState("permitio_relation", map[string]string{
			"key": "tfacc-1-parent", "subject_resource": "tfacc-1-folder",
			"object_resource": "tfacc-1-file",
		}),
		"permitio_user_attribute.attr": testResourceState("permitio_user_attribute",
			map[string]string{"key": "tfacc_1_attr"}),
		"permitio_tenant.acme": testResourceState("permitio_tenant",
			map[string]string{"key": "tfacc-1-acme"}),
		"permitio_role_derivation.derive": testResourceState("permitio_role_derivation",
			map[string]string{
				"resource": "tfacc-1-file", "to_role": "tfacc-1-admin",
				"role": "tfacc-1-folder-admin", "on_resource": "tfacc-1-folder",
				"linked_by": "tfacc-1-parent",
			}),
		"permitio_resource_instance.readme": testResourceState("permitio_resource_instance",
			map[string]string{"key": "tfacc-1-readme", "resource": "tfacc-1-doc"}),
		"permitio_role_assignment.reader": testResourceState("permitio_role_assignment",
			map[string]string{
				"user": "tfacc-1-alice", "role": "tfacc-1-reader", "tenant": "tfacc-1-acme",
			}),
		"permitio_resource_instance_role_assignment.reader": testResourceState(
			"permitio_resource_instance_role_assignment", map[string]string{
				"user": "tfacc-1-alice", "role": "tfacc-1-reader", "tenant": "tfacc-1-acme",
				"resource": "tfacc-1-doc", "resource_instance": "tfacc-1-readme",
			}),
		"permitio_group_resource_instance_role_assignment.team": testResourceState(
			"permitio_group_resource_instance_role_assignment", map[string]string{
				"group": "tfacc-1-team", "role": "tfacc-1-reader", "tenant": "tfacc-1-acme",
				"resource": "tfacc-1-doc", "resource_instance": "tfacc-1-readme",
			}),
		"permitio_resource_action_group.editors": testResourceState(
			"permitio_resource_action_group",
			map[string]string{"key": "tfacc-1-editors", "resource": "tfacc-1-doc"}),
		"permitio_user.alice": testResourceState("permitio_user",
			map[string]string{"key": "tfacc-1-alice"}),
		"permitio_relationship_tuple.parent": testResourceState(
			"permitio_relationship_tuple", map[string]string{
				"subject": "tfacc-1-folder:tfacc-1-top", "relation": "tfacc-1-parent",
				"object": "tfacc-1-doc:tfacc-1-readme",
			}),
		"permitio_group.team": testResourceState("permitio_group",
			map[string]string{
				"key": "tfacc-1-team", "tenant": "tfacc-1-acme", "resource_type": "tfacc-1-type",
			}),
		"permitio_role_derivation_conditions.editor": testResourceState(
			"permitio_role_derivation_conditions",
			map[string]string{"resource": "tfacc-1-file", "role": "tfacc-1-editor"}),
		"permitio_elements_config.users": testResourceState("permitio_elements_config",
			map[string]string{"key": "tfacc-1-users"}),
		"permitio_environment.staging": testResourceState("permitio_environment",
			map[string]string{
				"key": "tfacc-1-staging", "project": "tfacc-1-project",
				"project_id": "tfacc-1-project-id",
			}),
		"permitio_group_member.alice": testResourceState("permitio_group_member",
			map[string]string{"group": "tfacc-1-team", "user": "tfacc-1-alice"}),
		"permitio_group_nesting.team_ops": testResourceState("permitio_group_nesting",
			map[string]string{"parent_group": "tfacc-1-team", "child_group": "tfacc-1-ops"}),
		"permitio_project.billing": testResourceState("permitio_project",
			map[string]string{"key": "tfacc-1-billing"}),
		"permitio_api_key.ci": testResourceState("permitio_api_key",
			map[string]string{"id": "tfacc-1-key", "name": "tfacc-1-ci"}),
		"permitio_policy_repo.policies": testResourceState("permitio_policy_repo",
			map[string]string{
				"project": "tfacc-1-project", "key": "tfacc-1-policies", "id": "tfacc-1-repo-id",
			}),
		"permitio_condition_set_rule.admins_read_docs": testResourceState(
			"permitio_condition_set_rule", map[string]string{
				"user_set": "tfacc-1-admin", "permission": "tfacc-1-doc:read",
				"resource_set": "tfacc-1-docs", "is_role": "true", "is_resource": "false",
			}),
		"data.permitio_user_attribute.lookup": testResourceState("permitio_user_attribute",
			map[string]string{"key": "tfacc_1_lookup"}),
	})
	toRoleGranting := func(role, onResource, linkedBy string) map[string]fakeReply {
		body := fmt.Sprintf(`{"key":"tfacc-1-admin","granted_to":{"users_with_role":[`+
			`{"role":%q,"on_resource":%q,"linked_by_relation":%q}]}}`,
			role, onResource, linkedBy)
		return map[string]fakeReply{toRoleGet: {http.StatusOK, body}}
	}
	aliceAssignments := func(rows ...string) map[string]fakeReply {
		return map[string]fakeReply{
			assignments: {http.StatusOK, "[" + strings.Join(rows, ",") + "]"},
		}
	}
	tupleList := func(rows ...string) map[string]fakeReply {
		return map[string]fakeReply{
			tuples: {http.StatusOK, "[" + strings.Join(rows, ",") + "]"},
		}
	}
	editorWhen := func(grantedTo string) map[string]fakeReply {
		return map[string]fakeReply{conditionsGet: {
			http.StatusOK, `{"key":"tfacc-1-editor","granted_to":` + grantedTo + `}`,
		}}
	}
	teamRoles := func(roles ...string) map[string]fakeReply {
		return map[string]fakeReply{
			groupRoles: {http.StatusOK, `{"data":[` + strings.Join(roles, ",") + `]}`},
		}
	}

	tests := []struct {
		name    string
		replies map[string]fakeReply
		wantErr string
	}{
		{name: "every object answers 404"},
		{
			name:    "an object that still exists fails",
			replies: map[string]fakeReply{resourceGet: {http.StatusOK, `{"key":"tfacc-1-doc"}`}},
			wantErr: "permitio_resource.doc still exists",
		},
		{
			// The SDK cannot decode the object and object_array attribute types, so the
			// check must not read resources, condition sets or user attributes through it.
			name: "a resource with an object attribute that still exists fails",
			replies: map[string]fakeReply{resourceGet: {http.StatusOK,
				`{"key":"tfacc-1-doc","attributes":{"meta":{"type":"object"}}}`}},
			wantErr: "permitio_resource.doc still exists",
		},
		{
			name: "a resource set on a resource with an object attribute that still exists fails",
			replies: map[string]fakeReply{resSetGet: {http.StatusOK, `{"key":"tfacc-1-docs",` +
				`"type":"resourceset","resource":{"key":"tfacc-1-doc",` +
				`"attributes":{"meta":{"type":"object"}}}}`}},
			wantErr: "permitio_resource_set.docs still exists",
		},
		{
			name: "a user attribute of type object_array that still exists fails",
			replies: map[string]fakeReply{attributeGet: {http.StatusOK,
				`{"key":"tfacc_1_attr","type":"object_array"}`}},
			wantErr: "permitio_user_attribute.attr still exists",
		},
		{
			// The SDK reads a role's attributes as strings only.
			name: "a role with a number attribute that still exists fails",
			replies: map[string]fakeReply{globalRoleGet: {http.StatusOK,
				`{"key":"tfacc-1-admin","attributes":{"quota":9}}`}},
			wantErr: "permitio_role.global still exists",
		},
		{
			name:    "a resource role that still exists fails",
			replies: map[string]fakeReply{fileRoleGet: {http.StatusOK, `{"key":"tfacc-1-reader"}`}},
			wantErr: "permitio_role.reader still exists",
		},
		{
			name:    "a relation that still exists fails",
			replies: map[string]fakeReply{relationGet: {http.StatusOK, `{"key":"tfacc-1-parent"}`}},
			wantErr: "permitio_relation.parent still exists",
		},
		{
			name:    "an error reading a resource is not a 404",
			replies: map[string]fakeReply{resourceGet: {http.StatusInternalServerError, `{}`}},
			wantErr: "checking that permitio_resource.doc was destroyed",
		},
		{
			name:    "an error reading a condition set is not a 404",
			replies: map[string]fakeReply{userSetGet: {http.StatusInternalServerError, `{}`}},
			wantErr: "checking that permitio_user_set.users was destroyed",
		},
		{
			name:    "a server error is not a 404",
			replies: map[string]fakeReply{globalRoleGet: {http.StatusInternalServerError, `{}`}},
			wantErr: "checking that permitio_role.global was destroyed",
		},
		{
			name:    "an auth error is not a 404",
			replies: map[string]fakeReply{attributeGet: {http.StatusUnauthorized, `{}`}},
			wantErr: "checking that permitio_user_attribute.attr was destroyed",
		},
		{
			name: "an action group that still exists fails",
			replies: map[string]fakeReply{
				actionGroup: {http.StatusOK, `{"key":"tfacc-1-editors"}`},
			},
			wantErr: "permitio_resource_action_group.editors still exists",
		},
		{
			name:    "a user that still exists fails",
			replies: map[string]fakeReply{userGet: {http.StatusOK, `{"key":"tfacc-1-alice"}`}},
			wantErr: "permitio_user.alice still exists",
		},
		{
			name: "a relationship tuple that still exists fails",
			replies: tupleList(tupleRow("tfacc-1-folder:tfacc-1-top", "tfacc-1-parent",
				"tfacc-1-doc:tfacc-1-readme")),
			wantErr: "permitio_relationship_tuple.parent still exists",
		},
		{
			name: "a relationship tuple listed in a page object that still exists fails",
			replies: map[string]fakeReply{tuples: {http.StatusOK, `{"data":[` +
				tupleRow("tfacc-1-folder:tfacc-1-top", "tfacc-1-parent",
					"tfacc-1-doc:tfacc-1-readme") + `],"total_count":1}`}},
			wantErr: "permitio_relationship_tuple.parent still exists",
		},
		{
			name: "tuples of another subject, relation or object pass",
			replies: tupleList(
				tupleRow("tfacc-1-folder:tfacc-1-other", "tfacc-1-parent",
					"tfacc-1-doc:tfacc-1-readme"),
				tupleRow("tfacc-1-folder:tfacc-1-top", "tfacc-1-owner",
					"tfacc-1-doc:tfacc-1-readme"),
				tupleRow("tfacc-1-folder:tfacc-1-top", "tfacc-1-parent",
					"tfacc-1-doc:tfacc-1-other"),
			),
		},
		{
			name:    "an empty list of tuples passes",
			replies: tupleList(),
		},
		{
			name:    "an error listing tuples is not a 404",
			replies: map[string]fakeReply{tuples: {http.StatusInternalServerError, `{}`}},
			wantErr: "checking that permitio_relationship_tuple.parent was destroyed",
		},
		{
			name: "conditions still set fail",
			replies: editorWhen(
				`{"users_with_role":[],"when":{"no_direct_roles_on_object":true}}`),
			wantErr: "permitio_role_derivation_conditions.editor still exists",
		},
		{
			name: "conditions set back to the default pass",
			replies: editorWhen(
				`{"users_with_role":[],"when":{"no_direct_roles_on_object":false}}`),
		},
		{
			name:    "a role no derivation granted passes",
			replies: editorWhen("null"),
		},
		{
			name: "an error reading the conditions' role is not a 404",
			replies: map[string]fakeReply{
				conditionsGet: {http.StatusInternalServerError, `{}`},
			},
			wantErr: "checking that permitio_role_derivation_conditions.editor was destroyed",
		},
		{
			name:    "a tenant that still exists fails",
			replies: map[string]fakeReply{tenantGet: {http.StatusOK, `{"key":"tfacc-1-acme"}`}},
			wantErr: "permitio_tenant.acme still exists",
		},
		{
			name: "a derivation still granted on its target role fails",
			replies: toRoleGranting(
				"tfacc-1-folder-admin", "tfacc-1-folder", "tfacc-1-parent"),
			wantErr: "permitio_role_derivation.derive still exists",
		},
		{
			name:    "a grant of another role passes",
			replies: toRoleGranting("tfacc-1-other", "tfacc-1-folder", "tfacc-1-parent"),
		},
		{
			name: "a grant on another resource passes",
			replies: toRoleGranting(
				"tfacc-1-folder-admin", "tfacc-1-other", "tfacc-1-parent"),
		},
		{
			name: "a grant through another relation passes",
			replies: toRoleGranting(
				"tfacc-1-folder-admin", "tfacc-1-folder", "tfacc-1-other"),
		},
		{
			name: "a target role granted to no one passes",
			replies: map[string]fakeReply{
				toRoleGet: {http.StatusOK, `{"key":"tfacc-1-admin"}`},
			},
		},
		{
			name: "an error reading the target role is not a 404",
			replies: map[string]fakeReply{
				toRoleGet: {http.StatusInternalServerError, `{}`},
			},
			wantErr: "checking that permitio_role_derivation.derive was destroyed",
		},
		{
			// The SDK cannot decode a Headers secret, so the check must not read the
			// proxy config through it.
			name: "a Headers proxy config that still exists fails",
			replies: map[string]fakeReply{proxyGet: {http.StatusOK, `{"key":"tfacc-1-proxy",` +
				`"auth_mechanism":"Headers","secret":{"x-api-key":"example-key"}}`}},
			wantErr: "permitio_proxy_config.proxy still exists",
		},
		{
			name:    "an Elements config that still exists fails",
			replies: map[string]fakeReply{elementsGet: {http.StatusOK, `{"key":"tfacc-1-users"}`}},
			wantErr: "permitio_elements_config.users still exists",
		},
		{
			name:    "an error reading an Elements config is not a 404",
			replies: map[string]fakeReply{elementsGet: {http.StatusInternalServerError, `{}`}},
			wantErr: "checking that permitio_elements_config.users was destroyed",
		},
		{
			name:    "an error reading a proxy config is not a 404",
			replies: map[string]fakeReply{proxyGet: {http.StatusInternalServerError, `{}`}},
			wantErr: "checking that permitio_proxy_config.proxy was destroyed",
		},
		{
			name:    "a resource instance that still exists fails",
			replies: map[string]fakeReply{instanceGet: {http.StatusOK, `{"key":"tfacc-1-readme"}`}},
			wantErr: "permitio_resource_instance.readme still exists",
		},
		{
			name: "a tenant-level assignment that still exists fails",
			replies: aliceAssignments(
				assignmentRow("tfacc-1-alice", "tfacc-1-reader", "tfacc-1-acme", "")),
			wantErr: "permitio_role_assignment.reader still exists",
		},
		{
			// The assignment on the instance is not the tenant-level one, so only the
			// resource instance role assignment still exists.
			name: "an assignment on the instance that still exists fails",
			replies: aliceAssignments(assignmentRow(
				"tfacc-1-alice", "tfacc-1-reader", "tfacc-1-acme", "tfacc-1-doc:tfacc-1-readme")),
			wantErr: "permitio_resource_instance_role_assignment.reader still exists",
		},
		{
			name: "assignments of another user, role, tenant or instance pass",
			replies: aliceAssignments(
				assignmentRow("tfacc-1-bob", "tfacc-1-reader", "tfacc-1-acme", ""),
				assignmentRow("tfacc-1-alice", "tfacc-1-writer", "tfacc-1-acme", ""),
				assignmentRow("tfacc-1-alice", "tfacc-1-reader", "tfacc-1-other", ""),
				assignmentRow("tfacc-1-alice", "tfacc-1-reader", "tfacc-1-acme",
					"tfacc-1-doc:tfacc-1-other"),
				assignmentRow("tfacc-1-alice", "tfacc-1-reader", "tfacc-1-acme",
					"tfacc-1-other:tfacc-1-readme"),
			),
		},
		{
			name:    "an empty page of assignments passes",
			replies: aliceAssignments(),
		},
		{
			name:    "an empty assignment list passes",
			replies: map[string]fakeReply{assignments: {http.StatusOK, `[]`}},
		},
		{
			name: "an error listing assignments is not a 404",
			replies: map[string]fakeReply{
				assignments: {http.StatusInternalServerError, `{}`},
			},
			wantErr: "listing the role assignments of user tfacc-1-alice",
		},
		{
			name:    "a group role that still exists fails",
			replies: teamRoles(groupRole("tfacc-1-reader", "tfacc-1-doc", "tfacc-1-readme")),
			wantErr: "permitio_group_resource_instance_role_assignment.team still exists",
		},
		{
			name: "group roles of another role, resource or instance pass",
			replies: teamRoles(
				groupRole("tfacc-1-writer", "tfacc-1-doc", "tfacc-1-readme"),
				groupRole("tfacc-1-reader", "tfacc-1-other", "tfacc-1-readme"),
				groupRole("tfacc-1-reader", "tfacc-1-doc", "tfacc-1-other"),
			),
		},
		{
			name: "an error listing group roles is not a 404",
			replies: map[string]fakeReply{
				groupRoles: {http.StatusInternalServerError, `{}`},
			},
			wantErr: "checking that permitio_group_resource_instance_role_assignment.team " +
				"was destroyed",
		},
		{
			name: "a group that still exists fails",
			replies: map[string]fakeReply{
				groupGet: {http.StatusOK, `{"group_instance_key":"tfacc-1-team"}`},
			},
			wantErr: "permitio_group.team still exists",
		},
		{
			name: "an error reading a group is not a 404",
			replies: map[string]fakeReply{
				groupGet: {http.StatusInternalServerError, `{}`},
			},
			wantErr: "checking that permitio_group.team was destroyed",
		},
		{
			name: "an environment that still exists fails",
			replies: map[string]fakeReply{
				environmentGet: {http.StatusOK, `{"key":"tfacc-1-staging"}`},
			},
			wantErr: "permitio_environment.staging still exists",
		},
		{
			name: "an error reading an environment is not a 404",
			replies: map[string]fakeReply{
				environmentGet: {http.StatusForbidden, `{}`},
			},
			wantErr: "checking that permitio_environment.staging was destroyed",
		},
		{
			name: "a group member that still exists fails",
			replies: map[string]fakeReply{teamUsers: {http.StatusOK,
				`{"data":[{"id":"u1","key":"tfacc-1-bob"},{"id":"u2","key":"tfacc-1-alice"}]}`}},
			wantErr: "permitio_group_member.alice still exists",
		},
		{
			name: "other users of the group pass",
			replies: map[string]fakeReply{teamUsers: {http.StatusOK,
				`{"data":[{"id":"u1","key":"tfacc-1-bob"}]}`}},
		},
		{
			name: "an error listing the group's users is not a 404",
			replies: map[string]fakeReply{
				teamUsers: {http.StatusInternalServerError, `{}`},
			},
			wantErr: "listing the users of group tfacc-1-team",
		},
		{
			name: "a group nesting that still exists fails",
			replies: map[string]fakeReply{teamChildren: {http.StatusOK,
				`{"data":[{"group_instance_key":"tfacc-1-ops"}]}`}},
			wantErr: "permitio_group_nesting.team_ops still exists",
		},
		{
			name: "other children of the group pass",
			replies: map[string]fakeReply{teamChildren: {http.StatusOK,
				`{"data":[{"group_instance_key":"tfacc-1-sales"}]}`}},
		},
		{
			name: "an error listing the group's children is not a 404",
			replies: map[string]fakeReply{
				teamChildren: {http.StatusInternalServerError, `{}`},
			},
			wantErr: "listing the children of group tfacc-1-team",
		},
		{
			name: "a project that still exists fails",
			replies: map[string]fakeReply{
				projectGet: {http.StatusOK, `{"key":"tfacc-1-billing"}`},
			},
			wantErr: "permitio_project.billing still exists",
		},
		{
			name: "an error reading a project is not a 404",
			replies: map[string]fakeReply{
				projectGet: {http.StatusForbidden, `{}`},
			},
			wantErr: "checking that permitio_project.billing was destroyed",
		},
		{
			name: "an API key that still exists fails",
			replies: map[string]fakeReply{
				apiKeyGet: {http.StatusOK, `{"id":"tfacc-1-key"}`},
			},
			wantErr: "permitio_api_key.ci still exists",
		},
		{
			name: "an error reading an API key is not a 404",
			replies: map[string]fakeReply{
				apiKeyGet: {http.StatusForbidden, `{}`},
			},
			wantErr: "checking that permitio_api_key.ci was destroyed",
		},
		{
			name: "a policy repository that still exists fails",
			replies: map[string]fakeReply{
				policyRepoGet: {http.StatusOK, `{"key":"tfacc-1-policies"}`},
			},
			wantErr: "permitio_policy_repo.policies still exists",
		},
		{
			name: "an error reading a policy repository is not a 404",
			replies: map[string]fakeReply{
				policyRepoGet: {http.StatusForbidden, `{}`},
			},
			wantErr: "checking that permitio_policy_repo.policies was destroyed",
		},
		{
			name: "a condition set rule that is still listed fails",
			replies: map[string]fakeReply{setRules: {http.StatusOK, `[{"id":"tfacc-1-rule",` +
				`"key":"k","user_set":"__autogen_tfacc-1-admin","permission":"tfacc-1-doc:read",` +
				`"resource_set":"tfacc-1-docs","organization_id":"org","project_id":"proj",` +
				`"environment_id":"env","created_at":"2026-01-01T00:00:00Z",` +
				`"updated_at":"2026-01-01T00:00:00Z"}]`}},
			wantErr: "permitio_condition_set_rule.admins_read_docs still exists",
		},
		{
			name:    "an empty list of condition set rules passes",
			replies: map[string]fakeReply{setRules: {http.StatusOK, `[]`}},
		},
		{
			name:    "an error listing condition set rules is not a 404",
			replies: map[string]fakeReply{setRules: {http.StatusInternalServerError, `{}`}},
			wantErr: "checking that permitio_condition_set_rule.admins_read_docs was destroyed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := newFakePermitAPI(t, tt.replies)

			err := testAccCheckDestroy(state)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("testAccCheckDestroy() = %v, want an error containing %q",
						err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("testAccCheckDestroy() = %v, want nil", err)
			}
			want := slices.Sorted(slices.Values([]string{
				resourceGet, globalRoleGet, fileRoleGet, userSetGet, resSetGet,
				proxyGet, relationGet, attributeGet, tenantGet, toRoleGet, instanceGet,
				assignments, assignments, groupRoles, actionGroup, userGet, tuples,
				groupGet, conditionsGet, environmentGet,
				elementsGet, teamUsers, teamChildren, projectGet, apiKeyGet, policyRepoGet,
				setRules,
			}))
			if got := requests(); !slices.Equal(got, want) {
				t.Errorf("requests = %q, want one lookup per managed object %q", got, want)
			}
		})
	}
}

// assignmentRow is a role assignment as the API lists it: on instance, written
// resource:instance, or in the tenant itself when instance is empty.
func assignmentRow(user, role, tenant, instance string) string {
	resourceInstance := ""
	if instance != "" {
		resourceInstance = fmt.Sprintf(`"resource_instance":%q,`, instance)
	}
	return fmt.Sprintf(`{"id":"tfacc-1-assignment","user":%q,"role":%q,"tenant":%q,%s`+
		`"user_id":"u","role_id":"r","tenant_id":"t","organization_id":"org",`+
		`"project_id":"proj","environment_id":"env","created_at":"2026-01-01T00:00:00Z"}`,
		user, role, tenant, resourceInstance)
}

// tupleRow is a relationship tuple as the API lists it.
func tupleRow(subject, relation, object string) string {
	return fmt.Sprintf(`{"id":"tfacc-1-tuple","subject":%q,"relation":%q,"object":%q,`+
		`"tenant":"tfacc-1-acme"}`, subject, relation, object)
}

// groupRole is a role of a group on a resource instance as the API lists it.
func groupRole(role, resource, instance string) string {
	return fmt.Sprintf(`{"key":%q,"resource":{"key":%q},"resource_instance":{"key":%q}}`,
		role, resource, instance)
}

// TestCheckDestroyFailsWithoutSendingRequests checks that the destroy check fails
// before it sends a request: on an object of a type it does not know, rather than
// passing it unchecked, and when it cannot build its client.
func TestCheckDestroyFailsWithoutSendingRequests(t *testing.T) {
	tests := []struct {
		name, resourceType, timeout, want string
	}{
		{
			name: "unknown type", resourceType: "permitio_unknown",
			want: "no destroy check for resource type permitio_unknown",
		},
		{
			name: "malformed timeout", resourceType: "permitio_resource", timeout: "soon",
			want: "building the client for the destroy check",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := newFakePermitAPI(t, nil)
			if tt.timeout != "" {
				t.Setenv("PERMITIO_TIMEOUT", tt.timeout)
			}
			state := testState(map[string]*terraform.ResourceState{
				tt.resourceType + ".a": testResourceState(tt.resourceType,
					map[string]string{"key": "tfacc-1-a"}),
			})

			err := testAccCheckDestroy(state)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("testAccCheckDestroy() = %v, want an error containing %q", err, tt.want)
			}
			if got := requests(); len(got) != 0 {
				t.Errorf("requests = %q, want none", got)
			}
		})
	}
}
