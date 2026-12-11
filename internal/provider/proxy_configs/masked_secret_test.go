package proxy_configs_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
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
// API key that reads every secret masked. The create, the update and each refresh
// must keep the secret Terraform has, so that no plan shows a change to it, and an
// import, which has no secret yet, must keep the mask out of the state.
func TestProxyConfigWithAMaskedSecret(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	maskSecrets(t, m)
	const address = "permitio_proxy_config.billing"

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
				Config: `
resource "permitio_proxy_config" "billing" {
  key            = "billing"
  name           = "Billing and refunds API"
  auth_mechanism = "Basic"
  auth_secret = {
    basic = "example-user:example-password"
  }
  mapping_rules = [` + invoicesGet.hcl() + `
  ]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "auth_secret.basic",
						"example-user:example-password"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.bearer"),
					m.CheckRequests(http.MethodPatch, proxyConfigsPath+"/billing", `{
						"name": "Billing and refunds API", "auth_mechanism": "Basic",
						"secret": "example-user:example-password",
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

// maskSecrets puts a proxy in front of the mock that answers every proxy config
// request with the secret masked, as the Permit API answers an API key that may
// not update the proxy config, and points the provider at the proxy.
func maskSecrets(t *testing.T, m *mockpermit.Server) {
	t.Helper()
	target, err := url.Parse(m.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(response *http.Response) error {
		if !strings.HasPrefix(response.Request.URL.Path, proxyConfigsPath) ||
			response.StatusCode != http.StatusOK {
			return nil
		}
		body, err := io.ReadAll(response.Body)
		if err != nil {
			return err
		}
		if err := response.Body.Close(); err != nil {
			return err
		}
		var config map[string]any
		if err := json.Unmarshal(body, &config); err != nil {
			return fmt.Errorf("decoding the proxy config %s: %w", body, err)
		}
		config["secret"] = maskedSecret
		masked, err := json.Marshal(config)
		if err != nil {
			return err
		}
		response.Body = io.NopCloser(bytes.NewReader(masked))
		response.ContentLength = int64(len(masked))
		response.Header.Set("Content-Length", strconv.Itoa(len(masked)))
		return nil
	}
	server := httptest.NewServer(proxy)
	t.Cleanup(server.Close)
	t.Setenv("PERMITIO_API_URL", server.URL)
}
