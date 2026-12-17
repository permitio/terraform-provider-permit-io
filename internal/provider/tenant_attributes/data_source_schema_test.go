package tenant_attributes

import (
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/datasourcetest"
)

// TestTenantAttributeDataSourceConfigDecodes checks that the
// permitio_tenant_attribute data source's schema decodes into the model its Read
// uses.
func TestTenantAttributeDataSourceConfigDecodes(t *testing.T) {
	datasourcetest.CheckConfigDecodes(t, NewTenantAttributeDataSource(), &tenantAttributeModel{})
}
