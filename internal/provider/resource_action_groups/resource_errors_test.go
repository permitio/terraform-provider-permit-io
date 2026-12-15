package resource_action_groups

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// TestErrorDetailsAddAdviceOnlyForTheirStatus checks that a failed create gives the
// import command only for a 409, and that a failed delete says to remove the
// roles' grants only for a client error that is not about the API key: a server
// error, a network error or a refused key is not fixed by editing roles.
func TestErrorDetailsAddAdviceOnlyForTheirStatus(t *testing.T) {
	group := actionGroupModel{
		Resource: types.StringValue("document"),
		Key:      types.StringValue("editors"),
	}
	statusErr := func(status int) error {
		return common.NewAPIStatusError(status, []byte(`{"message":"refused"}`), "")
	}
	const importAdvice = `terraform import permitio_resource_action_group.<name> ` +
		`"document:editors"`
	const grantAdvice = "If a role grants it, remove the group's key"
	tests := []struct {
		name       string
		detail     func(actionGroupModel, error) string
		err        error
		advice     string
		wantAdvice bool
	}{
		{"create 409", createErrorDetail, statusErr(http.StatusConflict), importAdvice, true},
		{"create 422", createErrorDetail, statusErr(http.StatusUnprocessableEntity),
			importAdvice, false},
		{"create network error", createErrorDetail, errors.New("connection refused"),
			importAdvice, false},
		{"delete 400", deleteErrorDetail, statusErr(http.StatusBadRequest), grantAdvice, true},
		{"delete 409", deleteErrorDetail, statusErr(http.StatusConflict), grantAdvice, true},
		{"delete 422", deleteErrorDetail, statusErr(http.StatusUnprocessableEntity),
			grantAdvice, true},
		{"delete 499", deleteErrorDetail, statusErr(499), grantAdvice, true},
		{"delete 401", deleteErrorDetail, statusErr(http.StatusUnauthorized), grantAdvice,
			false},
		{"delete 403", deleteErrorDetail, statusErr(http.StatusForbidden), grantAdvice, false},
		{"delete 500", deleteErrorDetail, statusErr(http.StatusInternalServerError),
			grantAdvice, false},
		{"delete 399", deleteErrorDetail, statusErr(399), grantAdvice, false},
		{"delete network error", deleteErrorDetail, errors.New("connection refused"),
			grantAdvice, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			detail := tt.detail(group, tt.err)

			if !strings.Contains(detail, `"document:editors"`) {
				t.Errorf("detail = %q, want it to name the group", detail)
			}
			if got := strings.Contains(detail, tt.advice); got != tt.wantAdvice {
				t.Errorf("detail = %q, has %q = %v, want %v", detail, tt.advice, got,
					tt.wantAdvice)
			}
		})
	}
}
