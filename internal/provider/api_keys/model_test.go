package api_keys

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestLabel checks that diagnostics name an API key by its name, or by its ID
// when it has none.
func TestLabel(t *testing.T) {
	tests := []struct {
		name  string
		model apiKeyModel
		want  string
	}{
		{
			name:  "named",
			model: apiKeyModel{Name: types.StringValue("ci"), Id: types.StringValue("k1")},
			want:  "ci",
		},
		{
			name:  "unnamed",
			model: apiKeyModel{Name: types.StringNull(), Id: types.StringValue("k1")},
			want:  "k1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.model.label(); got != tt.want {
				t.Errorf("label() = %q, want %q", got, tt.want)
			}
		})
	}
}
