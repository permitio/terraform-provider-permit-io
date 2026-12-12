package proxy_configs_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// maskedSecret is what the Permit API answers in place of a proxy config's secret
// to an API key that may not update the proxy config.
const maskedSecret = "********"

// TestProxyConfigWithAMaskedSecret runs a proxy config through Terraform with an
// API key that reads every secret masked, through each auth mechanism. The create,
// each update and each refresh must keep the secret Terraform has, so that no plan
// shows a change to it, and an import, which has no secret yet, must keep the mask
// out of the state.
func TestProxyConfigWithAMaskedSecret(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	m.MaskProxyConfigSecrets()
	const address = "permitio_proxy_config.billing"
	toBasic := `{"name": "Billing API", "auth_mechanism": "Basic",
		"secret": "example-user:example-password",
		"mapping_rules": [{` + invoicesGet.fields() + `, "should_delete": true},
			{` + invoicesGet.fields() + `}]}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: proxyConfigWithRules(invoicesGet.hcl()),
				Check: resource.TestCheckResourceAttr(address, "auth_secret.bearer",
					"example-bearer-token"),
			},
			{
				Config: proxyConfigWithSecret("Basic",
					`basic = "example-user:example-password"`, invoicesGet.hcl()),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "auth_secret.basic",
						"example-user:example-password"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.bearer"),
					m.CheckRequests(http.MethodPatch, proxyConfigsPath+"/billing", toBasic),
				),
			},
			{
				Config: proxyConfigWithSecret("Headers",
					`headers = { "x-api-key" = "example-api-key" }`, invoicesGet.hcl()),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "auth_secret.headers.%", "1"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.x-api-key",
						"example-api-key"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.basic"),
					m.CheckRequests(http.MethodPatch, proxyConfigsPath+"/billing", toBasic, `{
						"name": "Billing API", "auth_mechanism": "Headers",
						"secret": {"x-api-key": "example-api-key"},
						"mapping_rules": [{`+invoicesGet.fields()+`, "should_delete": true},
							{`+invoicesGet.fields()+`}]
					}`),
				),
			},
			{
				ResourceName:            address,
				ImportState:             true,
				ImportStateId:           "billing",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"auth_secret"},
				ImportStateCheck:        checkNoSecret,
			},
		},
	})
}

// checkNoSecret checks that the imported state has no auth_secret and no mask.
func checkNoSecret(states []*terraform.InstanceState) error {
	if len(states) != 1 {
		return fmt.Errorf("imported %d objects, want 1", len(states))
	}
	for name, value := range states[0].Attributes {
		if strings.HasPrefix(name, "auth_secret") || value == maskedSecret {
			return fmt.Errorf("the imported state has %s = %q, want no auth_secret", name, value)
		}
	}
	return nil
}
