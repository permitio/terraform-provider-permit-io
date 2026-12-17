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
	_, err := tfModelFromTenantRead(tenantRead{TenantRead: models.TenantRead{
		Key:        "acme",
		Attributes: models.Attributes{"score": math.Inf(1)},
	}}, tenantModel{Attributes: jsontypes.NewNormalizedNull()})

	if err == nil || !strings.Contains(err.Error(), "encoding the attributes") {
		t.Errorf("tfModelFromTenantRead = %v, want an error encoding the attributes", err)
	}
}

// TestTenantModelDescription checks the description the model takes from the
// API's answer and the description of the plan or prior state. An answer of "" is
// kept, so a description of "" survives an import, where prior is null; an answer
// of null stays null, except that a planned "" is kept when the API answers with
// none.
func TestTenantModelDescription(t *testing.T) {
	text := "A customer"
	empty := ""
	tests := []struct {
		name  string
		api   *string
		prior types.String
		want  types.String
	}{
		{"empty string, no prior (import)", &empty, types.StringNull(),
			types.StringValue("")},
		{"empty string, planned empty string", &empty, types.StringValue(""),
			types.StringValue("")},
		{"none, planned empty string", nil, types.StringValue(""), types.StringValue("")},
		{"none, no prior", nil, types.StringNull(), types.StringNull()},
		{"none, unknown in plan", nil, types.StringUnknown(), types.StringNull()},
		{"set out of band", &text, types.StringValue(""), types.StringValue(text)},
		{"removed out of band", nil, types.StringValue(text), types.StringNull()},
		{"emptied out of band", &empty, types.StringValue(text), types.StringValue("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tfModelFromTenantRead(tenantRead{
				TenantRead:  models.TenantRead{Key: "acme"},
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
