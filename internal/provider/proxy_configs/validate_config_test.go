package proxy_configs_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// proxyConfigFromVariables is a proxy config whose auth_secret is a whole object
// variable and whose mapping_rules a for expression over another resource builds.
// Terraform's validate walk, which plan runs too, holds both as unknown values.
const proxyConfigFromVariables = `
variable "billing_secret" {
  type = object({
    bearer  = optional(string)
    basic   = optional(string)
    headers = optional(map(string))
  })
  sensitive = true
}

variable "auth_mechanism" {
  type = string
}

resource "permitio_resource" "invoice" {
  key  = "invoice"
  name = "Invoice"
  actions = {
    read   = { name = "Read" }
    create = { name = "Create" }
  }
}

resource "permitio_proxy_config" "billing" {
  key            = "billing"
  name           = "Billing API"
  auth_mechanism = var.auth_mechanism
  auth_secret    = var.billing_secret
  mapping_rules = [
    for action in sort(keys(permitio_resource.invoice.actions)) : {
      url         = "https://billing.example.com/v1/invoices/${action}"
      http_method = "post"
      resource    = permitio_resource.invoice.key
      action      = action
    }
  ]
}
`

// TestProxyConfigFromUnknownValues validates, plans and applies a proxy config
// whose auth_secret and mapping_rules are unknown when Terraform validates it, for
// a Bearer and a Headers secret, and checks what the create sends.
func TestProxyConfigFromUnknownValues(t *testing.T) {
	tests := map[string]struct {
		secret config.Variable
		// sent is the JSON of the secret the create sends.
		sent string
	}{
		"Bearer": {
			secret: config.ObjectVariable(map[string]config.Variable{
				"bearer": config.StringVariable("example-bearer-token"),
			}),
			sent: `"example-bearer-token"`,
		},
		"Headers": {
			secret: config.ObjectVariable(map[string]config.Variable{
				"headers": config.MapVariable(map[string]config.Variable{
					"x-api-key": config.StringVariable("example-api-key"),
				}),
			}),
			sent: `{"x-api-key": "example-api-key"}`,
		},
	}
	for mechanism, tt := range tests {
		t.Run(mechanism, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.Resources, mockpermit.ProxyConfigs)
			const address = "permitio_proxy_config.billing"

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{
						Config: proxyConfigFromVariables,
						ConfigVariables: config.Variables{
							"auth_mechanism": config.StringVariable(mechanism),
							"billing_secret": tt.secret,
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(address, "mapping_rules.#", "2"),
							resource.TestCheckResourceAttr(address, "mapping_rules.0.action",
								"create"),
							resource.TestCheckResourceAttr(address, "mapping_rules.1.action",
								"read"),
							m.CheckRequests(http.MethodPost, proxyConfigsPath, `{
								"key": "billing", "name": "Billing API",
								"auth_mechanism": "`+mechanism+`", "secret": `+tt.sent+`,
								"mapping_rules": [
									{"url": "https://billing.example.com/v1/invoices/create",
									 "http_method": "post", "resource": "invoice",
									 "action": "create"},
									{"url": "https://billing.example.com/v1/invoices/read",
									 "http_method": "post", "resource": "invoice",
									 "action": "read"}]
							}`),
						),
					},
				},
			})
		})
	}
}

// TestProxyConfigChecksTheSecretOnceKnown checks that a plan still fails when the
// auth_secret from a variable lacks the secret auth_mechanism names: validate skips
// the check while the variable is unknown, and plan makes it with the value.
func TestProxyConfigChecksTheSecretOnceKnown(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ProxyConfigs)
	tests := map[string]struct {
		field, want string
	}{
		"Basic": {
			field: "bearer",
			want:  "auth_mechanism was set to `basic` but auth_secret.basic is not set",
		},
		"Bearer": {
			field: "basic",
			want:  "auth_mechanism was set to `bearer` but auth_secret.bearer is not set",
		},
		"Headers": {
			field: "bearer",
			want:  "auth_mechanism was set to `headers` but auth_secret.headers is not set",
		},
	}
	for mechanism, tt := range tests {
		t.Run(mechanism, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config: proxyConfigFromVariables,
						ConfigVariables: config.Variables{
							"auth_mechanism": config.StringVariable(mechanism),
							"billing_secret": config.ObjectVariable(map[string]config.Variable{
								tt.field: config.StringVariable("example-user:example-password"),
							}),
						},
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(regexp.QuoteMeta(tt.want)),
					},
				},
			})
		})
	}

	if requests := m.Requests(http.MethodPost, proxyConfigsPath); len(requests) != 0 {
		t.Errorf("the provider sent %d creates, want none", len(requests))
	}
}
