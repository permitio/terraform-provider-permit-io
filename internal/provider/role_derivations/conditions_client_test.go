package role_derivations

import (
	"context"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestConditionsClientRequestsReachTheirRoutes checks that each request the
// conditions client sends reaches the mock's route for it.
func TestConditionsClientRequestsReachTheirRoutes(t *testing.T) {
	client := func(url string) conditionsClient {
		return conditionsClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.RoleDerivationConditions,
		map[string]func(ctx context.Context, url string){
			"role_derivations.readConditions (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.readConditions(ctx, "file", "editor")
			},
			"role_derivations.putConditions (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.putConditions(ctx, "file", "editor", DerivationSettings{})
			},
		})
}

// TestDerivedRoleSettings checks how the conditions are read from a role's
// granted_to: none when no derivation has granted the role, and the API's
// defaults when granted_to has no when.
func TestDerivedRoleSettings(t *testing.T) {
	type block = struct {
		When *DerivationSettings `json:"when"`
	}
	tests := []struct {
		name string
		role DerivedRoleRead
		want *DerivationSettings
	}{
		{name: "never granted", role: DerivedRoleRead{}, want: nil},
		{
			name: "no when", role: DerivedRoleRead{GrantedTo: &block{}},
			want: &DerivationSettings{},
		},
		{
			name: "when set",
			role: DerivedRoleRead{GrantedTo: &block{
				When: &DerivationSettings{NoDirectRolesOnObject: true},
			}},
			want: &DerivationSettings{NoDirectRolesOnObject: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.role.settings()

			if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Errorf("settings() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
