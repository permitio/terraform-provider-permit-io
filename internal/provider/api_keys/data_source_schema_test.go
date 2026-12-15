package api_keys

import (
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/datasourcetest"
)

// TestEnvironmentKeyDataSourceConfigDecodes checks that the
// permitio_environment_api_key data source's schema decodes into the model its
// Read uses.
func TestEnvironmentKeyDataSourceConfigDecodes(t *testing.T) {
	datasourcetest.CheckConfigDecodes(t, NewEnvironmentKeyDataSource(), &environmentKeyModel{})
}
