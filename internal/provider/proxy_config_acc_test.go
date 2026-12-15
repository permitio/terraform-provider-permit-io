package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/proxy_configs"
)

// testAccMappingRule is a proxy config mapping rule as the acceptance test writes it
// and as it expects Permit to store it.
type testAccMappingRule struct {
	url, method, resource, action string
}

// TestAccProxyConfigMappingRules checks against the Permit API that an update of a
// proxy config's mapping rules, which removes every prior rule and then adds the
// planned ones in one request, leaves Permit with exactly the planned rules in the
// planned order: after a reorder with a changed http_method, after a rule is removed,
// another inserted in the middle and a kept rule's action changed, after all but one
// are removed, and after all are removed. The provider's Update and Read return the
// rules in the planned and state order, so only this check, not the apply or the empty
// plan after each step, catches Permit holding them in another order.
func TestAccProxyConfigMappingRules(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	resourceKey := testID + "-invoice"
	proxyKey := testID + "-billing"
	const (
		address        = "permitio_proxy_config.billing"
		invoices       = "https://billing.example.com/v1/invoices"
		invoiceArchive = "https://billing.example.com/v1/invoices/archive"
	)
	a := testAccMappingRule{invoices, "get", resourceKey, "read"}
	b := testAccMappingRule{invoices, "post", resourceKey, "write"}
	bPut := testAccMappingRule{invoices, "put", resourceKey, "write"}
	c := testAccMappingRule{invoiceArchive, "get", resourceKey, "read"}
	cWrite := testAccMappingRule{invoiceArchive, "get", resourceKey, "write"}
	d := testAccMappingRule{invoiceArchive, "delete", resourceKey, "write"}

	config := func(rules ...testAccMappingRule) string {
		var ruleBlocks strings.Builder
		for _, rule := range rules {
			fmt.Fprintf(&ruleBlocks, `
				{
					url         = %q
					http_method = %q
					resource    = permitio_resource.invoice.key
					action      = %q
				},`, rule.url, rule.method, rule.action)
		}
		return providerConfig + fmt.Sprintf(`
			resource "permitio_resource" "invoice" {
				key  = %q
				name = "Invoice"
				actions = {
					read  = { name = "Read" }
					write = { name = "Write" }
				}
			}
			resource "permitio_proxy_config" "billing" {
				key            = %q
				name           = "Billing API"
				auth_mechanism = "Bearer"
				auth_secret = {
					bearer = "tfacc-not-a-real-token"
				}
				mapping_rules = [%s
				]
			}`, resourceKey, proxyKey, ruleBlocks.String())
	}
	updateStep := func(rules ...testAccMappingRule) resource.TestStep {
		return resource.TestStep{
			Config: config(rules...),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
				},
			},
			Check: testAccCheckProxyConfigRules(proxyKey, rules),
		}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config(a, b, c),
				Check:  testAccCheckProxyConfigRules(proxyKey, []testAccMappingRule{a, b, c}),
			},
			{
				// The import reads the secret back from Permit, and the rules in the
				// order Permit holds them, which the create left in the planned order.
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     proxyKey,
				ImportStateVerify: true,
			},
			updateStep(c, a, bPut),
			updateStep(cWrite, d, bPut),
			updateStep(d),
			updateStep(),
		},
	})
}

// testAccCheckProxyConfigRules reads the proxy config with this key as the provider
// does, through its own HTTP client, which reads the secret of every auth mechanism,
// and fails unless Permit holds exactly the rules want, in that order.
func testAccCheckProxyConfigRules(key string, want []testAccMappingRule) resource.TestCheckFunc {
	return func(*terraform.State) error {
		ctx := context.Background()
		api, err := testAccAPIClient(ctx)
		if err != nil {
			return fmt.Errorf("building the client to read proxy config %s: %w", key, err)
		}
		var proxyConfig proxy_configs.ProxyConfigRead
		err = api.Do(ctx, http.MethodGet, api.FactsURL("proxy_configs", key), nil, &proxyConfig)
		if err != nil {
			return fmt.Errorf("reading proxy config %s: %w", key, err)
		}
		got := make([]testAccMappingRule, 0, len(proxyConfig.MappingRules))
		for _, rule := range proxyConfig.MappingRules {
			action := ""
			if rule.Action != nil {
				action = *rule.Action
			}
			got = append(got, testAccMappingRule{
				rule.Url, string(rule.HttpMethod), rule.Resource, action,
			})
		}
		if !slices.Equal(got, want) {
			return fmt.Errorf("proxy config %s has the mapping rules %+v in Permit, want %+v",
				key, got, want)
		}
		return nil
	}
}

// TestAccProxyConfigHeaders checks against the Permit API that a proxy config with
// Headers authentication can be created, read back with its headers, imported,
// updated with other headers, switched to Bearer and back to Headers in place, and
// destroyed, with no change left to plan after each step. The API returns the
// Headers secret as an object of header values to an API key that may update the
// proxy config, which the import reads back in full.
func TestAccProxyConfigHeaders(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	resourceKey := testID + "-invoice"
	proxyKey := testID + "-billing"
	const address = "permitio_proxy_config.billing"

	config := func(mechanism, secret string) string {
		return providerConfig + fmt.Sprintf(`
			resource "permitio_resource" "invoice" {
				key  = %q
				name = "Invoice"
				actions = {
					read = { name = "Read" }
				}
			}
			resource "permitio_proxy_config" "billing" {
				key            = %q
				name           = "Billing API"
				auth_mechanism = %q
				auth_secret = {
					%s
				}
				mapping_rules = [
					{
						url         = "https://billing.example.com/v1/invoices"
						http_method = "get"
						resource    = permitio_resource.invoice.key
						action      = "read"
					},
				]
			}`, resourceKey, proxyKey, mechanism, secret)
	}
	updateStep := func(
		mechanism, secret string, checks ...resource.TestCheckFunc,
	) resource.TestStep {
		return resource.TestStep{
			Config: config(mechanism, secret),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
				},
			},
			Check: resource.ComposeAggregateTestCheckFunc(checks...),
		}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config("Headers", `headers = {
					"x-api-key" = "tfacc-not-a-real-key"
					"x-tenant"  = "tfacc"
				}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "auth_mechanism", "Headers"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.%", "2"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.x-api-key",
						"tfacc-not-a-real-key"),
					resource.TestCheckResourceAttr(address, "auth_secret.headers.x-tenant",
						"tfacc"),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     proxyKey,
				ImportStateVerify: true,
			},
			updateStep("Headers", `headers = { "x-api-key" = "tfacc-rotated-key" }`,
				resource.TestCheckResourceAttr(address, "auth_secret.headers.%", "1"),
				resource.TestCheckResourceAttr(address, "auth_secret.headers.x-api-key",
					"tfacc-rotated-key"),
			),
			updateStep("Bearer", `bearer = "tfacc-not-a-real-token"`,
				resource.TestCheckResourceAttr(address, "auth_mechanism", "Bearer"),
				resource.TestCheckNoResourceAttr(address, "auth_secret.headers.%"),
			),
			updateStep("Headers", `headers = { "x-api-key" = "tfacc-not-a-real-key" }`,
				resource.TestCheckResourceAttr(address, "auth_mechanism", "Headers"),
				resource.TestCheckNoResourceAttr(address, "auth_secret.bearer"),
			),
		},
	})
}
