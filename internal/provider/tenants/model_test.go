package tenants

import (
	"math"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/pkg/models"
)

// TestTenantModelReportsAttributesItCannotEncode checks that attributes that do
// not encode as JSON give an error instead of the attributes "{}".
func TestTenantModelReportsAttributesItCannotEncode(t *testing.T) {
	_, err := tfModelFromTenantRead(models.TenantRead{
		Key:        "acme",
		Attributes: map[string]interface{}{"score": math.Inf(1)},
	}, tenantModel{Attributes: jsontypes.NewNormalizedNull()})

	if err == nil || !strings.Contains(err.Error(), "encoding the attributes") {
		t.Errorf("tfModelFromTenantRead = %v, want an error encoding the attributes", err)
	}
}

// TestTenantModelDescription checks the description the model takes from the
// API's answer and the description of the plan or prior state: a planned "" that
// the API answers with no description stays "", and every other answer is kept
// as the API gave it.
func TestTenantModelDescription(t *testing.T) {
	empty := ""
	text := "A customer"
	tests := []struct {
		name  string
		api   *string
		prior types.String
		want  types.String
	}{
		{"cleared with empty string, API answers null", nil, types.StringValue(""),
			types.StringValue("")},
		{"cleared with empty string, API answers empty string", &empty,
			types.StringValue(""), types.StringValue("")},
		{"none in prior, API answers null", nil, types.StringNull(), types.StringNull()},
		{"unknown in plan, API answers null", nil, types.StringUnknown(),
			types.StringNull()},
		{"none in prior, API answers empty string", &empty, types.StringNull(),
			types.StringValue("")},
		{"set out of band", &text, types.StringValue(""), types.StringValue(text)},
		{"removed out of band", nil, types.StringValue(text), types.StringNull()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tfModelFromTenantRead(models.TenantRead{
				Key:         "acme",
				Description: tt.api,
			}, tenantModel{Description: tt.prior, Attributes: jsontypes.NewNormalizedNull()})
			if err != nil {
				t.Fatalf("tfModelFromTenantRead: %v", err)
			}
			if !got.Description.Equal(tt.want) {
				t.Errorf("description = %v, want %v", got.Description, tt.want)
			}
		})
	}
}
