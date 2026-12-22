package role_derivations

import (
	"testing"

	"github.com/permitio/permit-golang/v2/models"
)

// TestDerivationSettings checks how the conditions are read from a role's
// granted_to: none when no derivation has granted the role, and the API's
// defaults when granted_to has no when.
func TestDerivationSettings(t *testing.T) {
	noDirectRoles := &models.DerivationSettings{NoDirectRolesOnObject: true}
	tests := []struct {
		name      string
		grantedTo *models.DerivedRoleBlockRead
		want      *models.DerivationSettings
	}{
		{name: "never granted", grantedTo: nil, want: nil},
		{
			name: "no when", grantedTo: &models.DerivedRoleBlockRead{},
			want: &models.DerivationSettings{},
		},
		{
			name:      "when set",
			grantedTo: &models.DerivedRoleBlockRead{When: noDirectRoles},
			want:      noDirectRoles,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := derivationSettings(tt.grantedTo)

			if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Errorf("derivationSettings() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
