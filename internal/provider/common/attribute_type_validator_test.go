package common

import (
	"strconv"
	"strings"
	"testing"

	"github.com/permitio/permit-golang/pkg/models"
)

// TestAttributeTypeValidatorDescription checks that the description lists every
// type Permit has, so the schema golden file records the rule.
func TestAttributeTypeValidatorDescription(t *testing.T) {
	v := AttributeTypeValidator{}
	description := v.Description(t.Context())
	for _, allowed := range models.AllowedAttributeTypeEnumValues {
		if !strings.Contains(description, strconv.Quote(string(allowed))) {
			t.Errorf("description %q does not list %q", description, allowed)
		}
	}
	if markdown := v.MarkdownDescription(t.Context()); markdown != description {
		t.Errorf("markdown description is %q, want the description %q", markdown, description)
	}
}
