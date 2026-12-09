package proxy_configs_test

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	proxyConfigsPath = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/proxy_configs"
	// The mapping rules the config starts with, as the provider sends them. The
	// first has every optional field, the second none.
	invoiceRules = `
		{"url": "https://billing.example.com/v1/invoices", "http_method": "get",
		 "resource": "invoice", "action": "read", "priority": 1,
		 "headers": {"x-tenant": "required"}},
		{"url": "https://billing.example.com/v1/invoices", "http_method": "post",
		 "resource": "invoice"}`
	// An update removes each rule the API holds before it sends the planned rules,
	// so that the API ends up with them in the planned order.
	removedInvoiceRules = `
		{"url": "https://billing.example.com/v1/invoices", "http_method": "get",
		 "resource": "invoice", "should_delete": true},
		{"url": "https://billing.example.com/v1/invoices", "http_method": "post",
		 "resource": "invoice", "should_delete": true}`
)

// TestProxyConfigCreateUpdateDestroy runs permitio_proxy_config through Terraform
// against the mock Permit API and checks the exact bodies the provider sends. The
// update changes every attribute a proxy config updates in place: name, the auth
// mechanism with its secret, from Bearer to Basic, and the mapping rules, by adding
// one. Each plan must mark the secret sensitive, so that Terraform hides it.
func TestProxyConfigCreateUpdateDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	const address = "permitio_proxy_config.billing"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_proxy_config" "billing" {
  key            = "billing"
  name           = "Billing API"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = "example-bearer-token"
  }
  mapping_rules = [
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
      action      = "read"
      priority    = 1
      headers     = { "x-tenant" = "required" }
    },
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "post"
      resource    = "invoice"
    },
  ]
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectSensitiveValue(address, tfjsonpath.New("auth_secret")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "key", "billing"),
					resource.TestCheckResourceAttr(address, "name", "Billing API"),
					resource.TestCheckResourceAttr(address, "auth_mechanism", "Bearer"),
					resource.TestCheckResourceAttr(address, "auth_secret.bearer",
						"example-bearer-token"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.basic"),
					resource.TestCheckResourceAttr(address, "mapping_rules.#", "2"),
					resource.TestCheckResourceAttr(address, "mapping_rules.0.url",
						"https://billing.example.com/v1/invoices"),
					resource.TestCheckResourceAttr(address, "mapping_rules.0.http_method", "get"),
					resource.TestCheckResourceAttr(address, "mapping_rules.0.resource", "invoice"),
					resource.TestCheckResourceAttr(address, "mapping_rules.0.action", "read"),
					resource.TestCheckResourceAttr(address, "mapping_rules.0.priority", "1"),
					resource.TestCheckResourceAttr(address, "mapping_rules.0.headers.x-tenant",
						"required"),
					resource.TestCheckResourceAttr(address, "mapping_rules.1.http_method", "post"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.1.action"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.1.priority"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.1.headers.%"),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					m.CheckRequests(http.MethodPost, proxyConfigsPath, `{
						"key": "billing",
						"name": "Billing API",
						"auth_mechanism": "Bearer",
						"secret": "example-bearer-token",
						"mapping_rules": [`+invoiceRules+`]
					}`),
				),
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
  mapping_rules = [
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
      action      = "read"
      priority    = 1
      headers     = { "x-tenant" = "required" }
    },
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "post"
      resource    = "invoice"
    },
    {
      url         = "https://billing.example.com/v1/refunds"
      http_method = "post"
      resource    = "refund"
      action      = "create"
      priority    = 2
    },
  ]
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
						plancheck.ExpectSensitiveValue(address, tfjsonpath.New("auth_secret")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "name", "Billing and refunds API"),
					resource.TestCheckResourceAttr(address, "auth_mechanism", "Basic"),
					resource.TestCheckResourceAttr(address, "auth_secret.basic",
						"example-user:example-password"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.bearer"),
					resource.TestCheckResourceAttr(address, "mapping_rules.#", "3"),
					resource.TestCheckResourceAttr(address, "mapping_rules.0.headers.x-tenant",
						"required"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.1.action"),
					resource.TestCheckResourceAttr(address, "mapping_rules.2.url",
						"https://billing.example.com/v1/refunds"),
					resource.TestCheckResourceAttr(address, "mapping_rules.2.resource", "refund"),
					resource.TestCheckResourceAttr(address, "mapping_rules.2.priority", "2"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.2.headers.%"),
					m.CheckRequests(http.MethodPatch, proxyConfigsPath+"/billing", `{
						"name": "Billing and refunds API",
						"auth_mechanism": "Basic",
						"secret": "example-user:example-password",
						"mapping_rules": [`+removedInvoiceRules+`, `+invoiceRules+`,
							{"url": "https://billing.example.com/v1/refunds",
							 "http_method": "post", "resource": "refund", "action": "create",
							 "priority": 2}]
					}`),
				),
			},
			{
				// The import reads the secret and the three rules back from the API, in
				// the order the API holds them, which the update left in the planned
				// order.
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "billing",
				ImportStateVerify: true,
			},
		},
	})

	m.AssertAllRoutesHit()
}

// TestProxyConfigEmptyHeaders creates a proxy config with a mapping rule whose
// headers are an empty map and one without headers, then adds another rule with
// empty headers. The API returns empty headers for both, and the state must keep
// each as configured, an empty map or null, so that no apply fails with an
// inconsistent result and no plan shows a change.
func TestProxyConfigEmptyHeaders(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	const address = "permitio_proxy_config.billing"
	const rules = `
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
      headers     = {}
    },
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "post"
      resource    = "invoice"
    },`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: proxyConfigWithRules(rules),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "mapping_rules.0.headers.%", "0"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.1.headers.%"),
				),
			},
			{
				Config: proxyConfigWithRules(rules + `
    {
      url         = "https://billing.example.com/v1/refunds"
      http_method = "post"
      resource    = "refund"
      headers     = {}
    },`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "mapping_rules.0.headers.%", "0"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.1.headers.%"),
					resource.TestCheckResourceAttr(address, "mapping_rules.2.headers.%", "0"),
				),
			},
		},
	})
}

// TestProxyConfigRegexURLType creates a proxy config with a mapping rule whose url
// is a regular expression and one whose url is a URL, then adds another regular
// expression rule. The provider must send url_type only for the regular expression
// rules and read it back, so that neither apply leaves a change to plan.
func TestProxyConfigRegexURLType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	const address = "permitio_proxy_config.billing"
	const rules = `
    {
      url         = "^https://billing\\.example\\.com/v1/invoices/[0-9]+$"
      url_type    = "regex"
      http_method = "get"
      resource    = "invoice"
    },
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "post"
      resource    = "invoice"
    },`
	const sentRules = `
		{"url": "^https://billing\\.example\\.com/v1/invoices/[0-9]+$", "url_type": "regex",
		 "http_method": "get", "resource": "invoice"},
		{"url": "https://billing.example.com/v1/invoices", "http_method": "post",
		 "resource": "invoice"}`
	const removedRules = `
		{"url": "^https://billing\\.example\\.com/v1/invoices/[0-9]+$",
		 "http_method": "get", "resource": "invoice", "should_delete": true},
		{"url": "https://billing.example.com/v1/invoices", "http_method": "post",
		 "resource": "invoice", "should_delete": true}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: proxyConfigWithRules(rules),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "mapping_rules.0.url_type", "regex"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.1.url_type"),
					m.CheckRequests(http.MethodPost, proxyConfigsPath, `{
						"key": "billing", "name": "Billing API", "auth_mechanism": "Bearer",
						"secret": "example-bearer-token", "mapping_rules": [`+sentRules+`]
					}`),
				),
			},
			{
				Config: proxyConfigWithRules(rules + `
    {
      url         = "^https://billing\\.example\\.com/v1/refunds/.+$"
      url_type    = "regex"
      http_method = "delete"
      resource    = "refund"
    },`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "mapping_rules.0.url_type", "regex"),
					resource.TestCheckNoResourceAttr(address, "mapping_rules.1.url_type"),
					resource.TestCheckResourceAttr(address, "mapping_rules.2.url_type", "regex"),
					m.CheckRequests(http.MethodPatch, proxyConfigsPath+"/billing", `{
						"name": "Billing API", "auth_mechanism": "Bearer",
						"secret": "example-bearer-token",
						"mapping_rules": [`+removedRules+`, `+sentRules+`,
						{"url": "^https://billing\\.example\\.com/v1/refunds/.+$",
						 "url_type": "regex", "http_method": "delete", "resource": "refund"}]
					}`),
				),
			},
		},
	})
}

// TestProxyConfigRejectsURLType checks that a plan fails on a url_type other than
// regex, before the provider sends anything: the API takes only regex, or no
// url_type for a URL.
func TestProxyConfigRejectsURLType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)

	for _, urlType := range []string{"", "Regex", "glob"} {
		t.Run(fmt.Sprintf("%q", urlType), func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config: proxyConfigWithRules(fmt.Sprintf(`
    {
      url         = "https://billing.example.com/v1/invoices"
      url_type    = %q
      http_method = "get"
      resource    = "invoice"
    },`, urlType)),
						ExpectError: regexp.MustCompile(
							`url_type\s+value\s+must\s+be\s+one\s+of:\s+\["regex"\]`),
					},
				},
			})
		})
	}

	if requests := m.Requests(http.MethodPost, proxyConfigsPath); len(requests) != 0 {
		t.Errorf("the provider sent %d creates, want none", len(requests))
	}
}

// TestProxyConfigRejectsHTTPMethod checks that a plan fails on an http_method the
// API does not take, before the provider sends anything: the API takes only the
// lower-case methods.
func TestProxyConfigRejectsHTTPMethod(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)

	for _, method := range []string{"", "GET", "trace"} {
		t.Run(fmt.Sprintf("%q", method), func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config: proxyConfigWithRules(fmt.Sprintf(`
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = %q
      resource    = "invoice"
    },`, method)),
						ExpectError: regexp.MustCompile(`http_method\s+value\s+must\s+be\s+one\s+of:` +
							`\s+\["get"\s+"post"\s+"put"\s+"patch"\s+"delete"\s+"head"\s+"options"\]`),
					},
				},
			})
		})
	}

	if requests := m.Requests(http.MethodPost, proxyConfigsPath); len(requests) != 0 {
		t.Errorf("the provider sent %d creates, want none", len(requests))
	}
}

// TestProxyConfigRejectsHeadersAuth checks that a plan with Headers authentication
// fails with a message that says so, before the provider sends anything: the API
// returns a Headers secret as an object of header values, which the SDK cannot
// read, so the provider could never read such a proxy config back.
func TestProxyConfigRejectsHeadersAuth(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_proxy_config" "billing" {
  key            = "billing"
  name           = "Billing API"
  auth_mechanism = "Headers"
  auth_secret = {
    headers = { "x-api-key" = "example-api-key" }
  }
  mapping_rules = [
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
    },
  ]
}
`,
				ExpectError: regexp.MustCompile(`Headers\s+authentication\s+is\s+not\s+supported\s+yet;` +
					`\s+use\s+Bearer\s+or\s+Basic`),
			},
		},
	})

	if requests := m.Requests(http.MethodPost, proxyConfigsPath); len(requests) != 0 {
		t.Errorf("the provider sent %d creates, want none", len(requests))
	}
}

// proxyConfigWithRules returns the configuration of a Bearer proxy config with the
// mapping rules in rules, written as the elements of an HCL list.
func proxyConfigWithRules(rules string) string {
	return `
resource "permitio_proxy_config" "billing" {
  key            = "billing"
  name           = "Billing API"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = "example-bearer-token"
  }
  mapping_rules = [` + rules + `
  ]
}
`
}

// TestProxyConfigPriorityIsAnInt32 checks that a plan refuses a mapping rule
// priority outside the int32 range the API takes, before the provider sends
// anything, and plans the range's two ends.
func TestProxyConfigPriorityIsAnInt32(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	rule := func(priority int64) string {
		return proxyConfigWithRules(fmt.Sprintf(`
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
      priority    = %d
    },`, priority))
	}

	for _, priority := range []int64{math.MaxInt32 + 1, math.MinInt32 - 1, math.MaxInt64} {
		t.Run(fmt.Sprintf("refuses %d", priority), func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{{
					Config: rule(priority),
					ExpectError: regexp.MustCompile(`priority\s+value\s+must\s+be\s+between\s+` +
						`-2147483648\s+and\s+2147483647`),
				}},
			})
		})
	}
	for _, priority := range []int64{math.MaxInt32, math.MinInt32} {
		t.Run(fmt.Sprintf("plans %d", priority), func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{{
					Config:             rule(priority),
					PlanOnly:           true,
					ExpectNonEmptyPlan: true,
				}},
			})
		})
	}

	if requests := m.Requests(http.MethodPost, proxyConfigsPath); len(requests) != 0 {
		t.Errorf("the provider sent %d creates, want none", len(requests))
	}
}
