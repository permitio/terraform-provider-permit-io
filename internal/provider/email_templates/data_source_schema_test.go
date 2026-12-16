package email_templates

import (
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/datasourcetest"
)

// TestEmailTemplateDataSourceConfigDecodes checks that the permitio_email_template
// data source's schema decodes into the model its Read uses.
func TestEmailTemplateDataSourceConfigDecodes(t *testing.T) {
	datasourcetest.CheckConfigDecodes(t, NewEmailTemplateDataSource(), &emailTemplateModel{})
}
