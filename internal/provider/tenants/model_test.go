package tenants

import (
	"math"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
)

// TestTenantModelReportsAttributesItCannotEncode checks that attributes that do
// not encode as JSON give an error instead of the attributes "{}".
func TestTenantModelReportsAttributesItCannotEncode(t *testing.T) {
	_, err := tfModelFromTenantRead(models.TenantRead{
		Key:        "acme",
		Attributes: models.Attributes{"score": math.Inf(1)},
	}, tenantModel{Attributes: jsontypes.NewNormalizedNull()})

	if err == nil || !strings.Contains(err.Error(), "encoding the attributes") {
		t.Errorf("tfModelFromTenantRead = %v, want an error encoding the attributes", err)
	}
}

// TestTenantModelDescription checks the description the model takes from the
// API's answer and the description of the plan or prior state. The SDK reads a
// missing description as "", so a planned "" that the API answers with "" stays
// "", and the API's "" is otherwise null, which keeps a description the plan
// leaves out null and reports one removed out of band as gone.
func TestTenantModelDescription(t *testing.T) {
	text := "A customer"
	tests := []struct {
		name  string
		api   string
		prior types.String
		want  types.String
	}{
		{"cleared with empty string, API answers empty string", "",
			types.StringValue(""), types.StringValue("")},
		{"none in prior, API answers empty string", "", types.StringNull(),
			types.StringNull()},
		{"unknown in plan, API answers empty string", "", types.StringUnknown(),
			types.StringNull()},
		{"set out of band", text, types.StringValue(""), types.StringValue(text)},
		{"removed out of band", "", types.StringValue(text), types.StringNull()},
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
