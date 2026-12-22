package groups

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// groupClient sends the group requests through apiclient. The SDK has a call for each
// of them. The provider keeps its own so that hasMember and findChild can use
// apiclient.WalkPages, which stops after MaxPages: the SDK's AllUsers and AllChildren
// have no page limit, and its ListUsers and ListChildren read one page.
type groupClient struct {
	api *apiclient.Client
}

// create creates the group in body. The API answers without the group's ID.
//
// The API adds the group's resource type and the type's member role when they are
// missing. When two groups of a type without them are created at once, as
// Terraform creates the groups of a configuration, both requests try to add them,
// and the one that loses answers 409 and changes nothing. So create sends a
// request that answers 409 once more, and that one finds the type and the role. A
// group that exists answers 409 again.
func (c *groupClient) create(ctx context.Context, body groupCreate) error {
	err := c.api.Do(ctx, http.MethodPost, c.api.SchemaURL("groups"), body, nil)
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode() != http.StatusConflict {
		return err
	}
	return c.api.Do(ctx, http.MethodPost, c.api.SchemaURL("groups"), body, nil)
}

// read returns the group of resource type resourceType with key key.
func (c *groupClient) read(ctx context.Context, resourceType, key string) (groupRead, error) {
	var group groupRead
	err := c.api.Do(ctx, http.MethodGet,
		c.api.SchemaURL("groups", "direct", groupIdent(resourceType, key)), nil, &group)
	return group, err
}

// delete deletes the group of resource type resourceType with key key, with its
// members and its links to other groups.
func (c *groupClient) delete(ctx context.Context, resourceType, key string) error {
	return c.api.Do(ctx, http.MethodDelete,
		c.api.SchemaURL("groups", groupIdent(resourceType, key)), nil, nil)
}

// groupIdent names a group in a request path as "resource_type:key". The API takes
// a key alone as a group of the resource type group, so the path always names the
// type.
func groupIdent(resourceType, key string) string {
	return resourceType + ":" + key
}

// tenantKey returns the key of the tenant with key or ID keyOrID.
func (c *groupClient) tenantKey(ctx context.Context, keyOrID string) (string, error) {
	var tenant struct {
		Key string `json:"key"`
	}
	err := c.api.Do(ctx, http.MethodGet, c.api.FactsURL("tenants", keyOrID), nil, &tenant)
	if err != nil {
		return "", err
	}
	if tenant.Key == "" {
		return "", errors.New("the API answered without the tenant's key")
	}
	return tenant.Key, nil
}

// maxListPages bounds how many pages hasMember and findChild read, so that an API
// that keeps answering with full pages cannot keep a refresh listing forever. It
// allows 100,000 users or children of one group.
const maxListPages = 1000

// listPerPage is the largest page size the group users and children lists accept.
const listPerPage = 100

// addMember makes the user with key user a member of the group of the resource
// type group with key group. The API requires a tenant and ignores it, so tenant
// is the group's.
func (c *groupClient) addMember(ctx context.Context, group, user, tenant string) error {
	return c.api.Do(ctx, http.MethodPut, c.api.SchemaURL("groups", group, "users", user),
		memberBody{Tenant: tenant}, nil)
}

// removeMember removes the user with key user from the group with key group. The
// API answers success when the user is not a member.
func (c *groupClient) removeMember(ctx context.Context, group, user, tenant string) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.SchemaURL("groups", group, "users", user),
		memberBody{Tenant: tenant}, nil)
}

// hasMember walks the users of the group with key group once and reports whether
// the user with key or ID user is one of them.
func (c *groupClient) hasMember(ctx context.Context, group, user string) (bool, error) {
	list := apiclient.List{
		URL: c.api.SchemaURL("groups", group, "users"), PerPage: listPerPage,
		MaxPages: maxListPages,
	}
	found, err := apiclient.WalkPages(ctx, c.api, list, func(item listedMember) bool {
		return item.Key == user || item.ID == user
	})
	if err != nil {
		return false, fmt.Errorf("list users of group %q: %w", group, err)
	}
	return found, nil
}

// findMember reports, as hasMember does, whether the user with key or ID user is a
// member of the group with key group. The pages are not a snapshot of the users:
// a user removed during the walk shifts later users onto pages already read. A
// miss gets one more walk before the user counts as no member.
func (c *groupClient) findMember(ctx context.Context, group, user string) (bool, error) {
	found, err := c.hasMember(ctx, group, user)
	if err == nil && !found {
		found, err = c.hasMember(ctx, group, user)
	}
	return found, err
}

// addChild makes the group with key child a child of the group with key parent.
// The API answers 409 when it already is, which includes a retry of a PUT that
// the API applied before the attempt failed.
func (c *groupClient) addChild(ctx context.Context, parent, child string) error {
	return c.api.Do(ctx, http.MethodPut, c.api.SchemaURL("groups", parent, "assign_group"),
		childBody{Key: child}, nil)
}

// removeChild undoes addChild.
func (c *groupClient) removeChild(ctx context.Context, parent, child string) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.SchemaURL("groups", parent, "assign_group"),
		childBody{Key: child}, nil)
}

// findChild walks the children of the group with key parent and reports whether
// the group of the resource type group with key or ID child is one of them. A miss
// gets one more walk, as in findMember.
func (c *groupClient) findChild(ctx context.Context, parent, child string) (bool, error) {
	list := apiclient.List{
		URL: c.api.SchemaURL("groups", parent, "children"), PerPage: listPerPage,
		MaxPages: maxListPages,
	}
	isChild := func(item groupRead) bool {
		return (item.Key == child || item.ID == child) &&
			item.resourceType() == defaultResourceType
	}
	found, err := apiclient.WalkPages(ctx, c.api, list, isChild)
	if err == nil && !found {
		found, err = apiclient.WalkPages(ctx, c.api, list, isChild)
	}
	if err != nil {
		return false, fmt.Errorf("list children of group %q: %w", parent, err)
	}
	return found, nil
}
