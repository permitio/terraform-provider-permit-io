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

// TestProxyConfigRejectsValuesTheAPIDoesNotTake checks that a plan fails, before
// the provider sends anything, on a value the API does not take: a url_type other
// than regex, as the API takes only regex or no url_type for a URL; an http_method
// that is not one of the lower-case methods; an auth_mechanism the API does not
// take, in another case included; and a header of auth_secret.headers whose value
// is null.
func TestProxyConfigRejectsValuesTheAPIDoesNotTake(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	headers := `headers = { "x-api-key" = "example-api-key" }`
	type rejectCase struct {
		name, config, wantError string
	}
	var cases []rejectCase
	for _, urlType := range []string{"", "Regex", "glob"} {
		cases = append(cases, rejectCase{
			name: fmt.Sprintf("url_type %q", urlType),
			config: proxyConfigWithRules(fmt.Sprintf(`
    {
      url         = "https://billing.example.com/v1/invoices"
      url_type    = %q
      http_method = "get"
      resource    = "invoice"
    },`, urlType)),
			wantError: `url_type\s+value\s+must\s+be\s+one\s+of:\s+\["regex"\]`,
		})
	}
	for _, method := range []string{"", "GET", "trace"} {
		cases = append(cases, rejectCase{
			name: fmt.Sprintf("http_method %q", method),
			config: proxyConfigWithRules(fmt.Sprintf(`
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = %q
      resource    = "invoice"
    },`, method)),
			wantError: `http_method\s+value\s+must\s+be\s+one\s+of:` +
				`\s+\["get"\s+"post"\s+"put"\s+"patch"\s+"delete"\s+"head"\s+"options"\]`,
		})
	}
	for _, mechanism := range []string{"", "Digest", "headers", "BEARER"} {
		cases = append(cases, rejectCase{
			name:   fmt.Sprintf("auth_mechanism %q", mechanism),
			config: proxyConfigWithSecret(mechanism, headers, invoicesGet.hcl()),
			wantError: `auth_mechanism\s+must\s+be\s+Bearer,\s+Basic\s+or\s+Headers,` +
				`\s+got\s+` + mechanism,
		})
	}
	cases = append(cases, rejectCase{
		name: "null header",
		config: proxyConfigWithSecret("Headers",
			`headers = { "x-api-key" = "example-api-key", "x-tenant" = null }`,
			invoicesGet.hcl()),
		wantError: `Null\s+header\s+value(.|\n)*auth_secret.headers\["x-tenant"\]\s+is\s+null`,
	})

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{Config: c.config, ExpectError: regexp.MustCompile(c.wantError)},
				},
			})
		})
	}

	if requests := m.Requests(http.MethodPost, proxyConfigsPath); len(requests) != 0 {
		t.Errorf("the provider sent %d creates, want none", len(requests))
	}
}

// TestProxyConfigHeadersAuth runs a proxy config with Headers authentication
// through Terraform against the mock Permit API and checks the exact bodies the
// provider sends: the create and each update send auth_secret.headers as an object
// of header values. The steps change the headers, import the proxy config, which
// reads the headers back, detect a header changed outside Terraform, switch to
// Bearer and back to Headers in place, and destroy it.
func TestProxyConfigHeadersAuth(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	const address = "permitio_proxy_config.billing"
	const rule = `
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
    },`
	const sentRule = `{"url": "https://billing.example.com/v1/invoices",
		"http_method": "get", "resource": "invoice"}`
	const removedRule = `{"url": "https://billing.example.com/v1/invoices",
		"http_method": "get", "resource": "invoice", "should_delete": true}`
	headers := func(hcl string) string {
		return proxyConfigWithSecret("Headers", "headers = {"+hcl+"}", rule)
	}
	// patch returns the body of an update to this auth mechanism and secret.
	patch := func(mechanism, secret string) string {
		return `{"name": "Billing API", "auth_mechanism": "` + mechanism + `",
			"secret": ` + secret + `, "mapping_rules": [` + removedRule + `, ` + sentRule + `]}`
	}
	rotated := patch("Headers", `{"x-api-key": "rotated-api-key", "x-region": "eu"}`)
	toBearer := patch("Bearer", `"example-bearer-token"`)
	toHeaders := patch("Headers", `{"x-api-key": "example-api-key"}`)
	// updates checks that the updates sent so far have the bodies in want.
	updates := func(want ...string) resource.TestCheckFunc {
		return m.CheckRequests(http.MethodPatch, proxyConfigsPath+"/billing", want...)
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: headers(`
      "x-api-key" = "example-api-key"
      "x-tenant"  = "acme"
    `),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectSensitiveValue(address, tfjsonpath.New("auth_secret")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "auth_mechanism", "Headers"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.%", "2"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.x-api-key",
						"example-api-key"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.x-tenant",
						"acme"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.bearer"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.basic"),
					m.CheckRequests(http.MethodPost, proxyConfigsPath, `{
						"key": "billing", "name": "Billing API", "auth_mechanism": "Headers",
						"secret": {"x-api-key": "example-api-key", "x-tenant": "acme"},
						"mapping_rules": [`+sentRule+`]
					}`),
				),
			},
			{
				Config: headers(`
      "x-api-key" = "rotated-api-key"
      "x-region"  = "eu"
    `),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "auth_secret.headers.%", "2"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.x-api-key",
						"rotated-api-key"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.x-region",
						"eu"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.headers.x-tenant"),
					updates(rotated),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "billing",
				ImportStateVerify: true,
			},
			{
				// A header changed outside Terraform shows as a change to apply.
				PreConfig: func() {
					m.SetStored("proxy_configs/billing", map[string]any{
						"secret": map[string]any{"x-api-key": "changed-outside"},
					})
				},
				Config: headers(`
      "x-api-key" = "rotated-api-key"
      "x-region"  = "eu"
    `),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: updates(rotated, rotated),
			},
			{
				Config: proxyConfigWithRules(rule),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "auth_mechanism", "Bearer"),
					resource.TestCheckResourceAttr(address, "auth_secret.bearer",
						"example-bearer-token"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.headers.%"),
					updates(rotated, rotated, toBearer),
				),
			},
			{
				Config: headers(`"x-api-key" = "example-api-key"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "auth_mechanism", "Headers"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.x-api-key",
						"example-api-key"),
					resource.TestCheckNoResourceAttr(address, "auth_secret.bearer"),
					updates(rotated, rotated, toBearer, toHeaders),
				),
			},
		},
	})

	m.AssertAllRoutesHit()
}

// proxyConfigWithRules returns the configuration of a Bearer proxy config with the
// mapping rules in rules, written as the elements of an HCL list.
func proxyConfigWithRules(rules string) string {
	return proxyConfigWithSecret("Bearer", `bearer = "example-bearer-token"`, rules)
}

// proxyConfigWithSecret returns the configuration of a proxy config with this
// auth_mechanism, the auth_secret attribute secret, written in HCL, and the
// mapping rules in rules, written as the elements of an HCL list.
func proxyConfigWithSecret(mechanism, secret, rules string) string {
	return `
resource "permitio_proxy_config" "billing" {
  key            = "billing"
  name           = "Billing API"
  auth_mechanism = "` + mechanism + `"
  auth_secret = {
    ` + secret + `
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

// TestProxyConfigActionRejectsEmpty checks that a plan refuses a mapping rule
// whose action is the empty string, before the provider sends anything. The API
// treats an empty action as none, so it has no use; the v2 SDK would also drop it
// from the request, leaving the plan's "" against a null read. An omitted action
// still plans, so the validator does not break the common case.
func TestProxyConfigActionRejectsEmpty(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ProxyConfigs)
	rule := func(action string) string {
		return proxyConfigWithRules(fmt.Sprintf(`
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
      action      = %q
    },`, action))
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{{
			Config:      rule(""),
			ExpectError: regexp.MustCompile(`action\s+string\s+length\s+must\s+be\s+at\s+least\s+1`),
		}},
	})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{{
			Config:             rule("read"),
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		}},
	})

	if requests := m.Requests(http.MethodPost, proxyConfigsPath); len(requests) != 0 {
		t.Errorf("the provider sent %d creates, want none", len(requests))
	}
}
