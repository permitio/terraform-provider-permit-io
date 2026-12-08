package conditionsets

import (
	"encoding/json"
	"testing"

	"github.com/permitio/permit-golang/pkg/models"
)

// TestConditionSetDataSourceType decodes condition set answers of the Permit API
// and checks the type the permitio_condition_set data source gives each. The API
// may leave out the type of a user set, its default, and the data source must
// then say userset, as permitio_user_set assumes.
func TestConditionSetDataSourceType(t *testing.T) {
	const fields = `"key": "staff", "id": "set-id", "organization_id": "org-id",
		"project_id": "project-id", "environment_id": "env-id",
		"created_at": "2026-01-01T00:00:00Z", "updated_at": "2026-01-01T00:00:00Z",
		"name": "Staff", "conditions": {"allOf": []}`
	tests := []struct {
		name, answer, want string
	}{
		{"type left out", `{` + fields + `}`, "userset"},
		{"user set", `{` + fields + `, "type": "userset"}`, "userset"},
		{"resource set", `{` + fields + `, "type": "resourceset"}`, "resourceset"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var answer models.ConditionSetRead
			if err := json.Unmarshal([]byte(test.answer), &answer); err != nil {
				t.Fatalf("decoding the answer %s: %v", test.answer, err)
			}
			model, err := newConditionSetDataSourceModel(&answer)
			if err != nil {
				t.Fatalf("newConditionSetDataSourceModel: %v", err)
			}
			if model.Type.IsNull() || model.Type.ValueString() != test.want {
				t.Errorf("type is %s, want %q", model.Type, test.want)
			}
		})
	}
}
