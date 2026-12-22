package proxy_configs

import (
	"context"
	"fmt"
	"net/http"

	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

type proxyConfigClient struct {
	client *permit.Client
	// api sends the create, read and update requests. The SDK refuses to send a Headers
	// secret that has no header or has an empty header value, which the provider accepts.
	// The read goes the same way, since all three answers are decoded into
	// ProxyConfigRead.
	api *apiclient.Client
}

// create creates the planned proxy config and returns it as the API returned it,
// with its mapping rules matched to the planned ones by orderMappingRules, and
// with the planned auth_secret when the API returns the secret masked.
func (c *proxyConfigClient) create(ctx context.Context, model proxyConfigModel) (proxyConfigModel, error) {
	body, err := model.toProxyConfigCreate(ctx)
	if err != nil {
		return proxyConfigModel{}, err
	}
	var proxyConfig ProxyConfigRead
	err = c.api.Do(ctx, http.MethodPost, c.api.FactsURL("proxy_configs"), body, &proxyConfig)
	if err != nil {
		return proxyConfigModel{}, err
	}
	return fromAPI(&proxyConfig, model)
}

// read returns the proxy config with its mapping rules in the order of the rules
// in model, which the API may hold in another order, and with the auth_secret of
// model when the API returns the secret masked, and whether the API did.
func (c *proxyConfigClient) read(
	ctx context.Context, model proxyConfigModel,
) (proxyConfigModel, bool, error) {
	proxyConfig, err := c.get(ctx, model)
	if err != nil {
		return proxyConfigModel{}, false, err
	}
	read, err := fromAPI(proxyConfig, model)
	return read, proxyConfig.secretMasked(), err
}

// storedMappingRules returns the mapping rules of the proxy config in Permit, in
// the order Permit holds them.
func (c *proxyConfigClient) storedMappingRules(
	ctx context.Context, model proxyConfigModel,
) ([]mappingRuleModel, error) {
	proxyConfig, err := c.get(ctx, model)
	if err != nil {
		return nil, err
	}
	stored := proxyConfigModel{}
	if err := stored.fromProxyConfigRead(proxyConfig, nil); err != nil {
		return nil, fmt.Errorf("reading the proxy config the API returned: %w", err)
	}
	return stored.MappingRules, nil
}

// get returns the proxy config that model names by key or ID, as the API returns
// it.
func (c *proxyConfigClient) get(
	ctx context.Context, model proxyConfigModel,
) (*ProxyConfigRead, error) {
	var proxyConfig ProxyConfigRead
	err := c.api.Do(ctx, http.MethodGet, c.api.FactsURL("proxy_configs", ident(model)), nil,
		&proxyConfig)
	if err != nil {
		return nil, err
	}
	return &proxyConfig, nil
}

// update sends the planned proxy config to the API, with should_delete for each
// mapping rule in stored, the rules Permit holds, before the planned rules, and
// returns the result with its mapping rules in the planned order, and with the
// planned auth_secret when the API returns the secret masked.
func (c *proxyConfigClient) update(
	ctx context.Context, plan proxyConfigModel, stored []mappingRuleModel,
) (proxyConfigModel, error) {
	patch, err := plan.toProxyConfigPatch(ctx, stored)
	if err != nil {
		return proxyConfigModel{}, err
	}
	// The body always carries the secret; see proxyConfigPatch.
	var proxyConfig ProxyConfigRead
	err = c.api.Do(ctx, http.MethodPatch, c.api.FactsURL("proxy_configs", ident(plan)), patch,
		&proxyConfig)
	if err != nil {
		return proxyConfigModel{}, err
	}
	return fromAPI(&proxyConfig, plan)
}

// fromAPI returns the proxy config the API returned, with its mapping rules in the
// order of the rules in want, and with the auth_secret of want when the API
// returns the secret masked.
func fromAPI(proxyConfig *ProxyConfigRead, want proxyConfigModel) (proxyConfigModel, error) {
	resultModel := proxyConfigModel{}
	if err := resultModel.fromProxyConfigRead(proxyConfig, want.AuthSecret); err != nil {
		return proxyConfigModel{}, fmt.Errorf("reading the proxy config the API returned: %w", err)
	}
	resultModel.MappingRules = orderMappingRules(resultModel.MappingRules, want.MappingRules)
	return resultModel, nil
}

func (c *proxyConfigClient) delete(ctx context.Context, model proxyConfigModel) error {
	return c.client.ProxyConfigs.Delete(ctx, ident(model))
}

func ident(model proxyConfigModel) string {
	if model.Key.IsNull() {
		return model.Id.ValueString()
	} else {
		return model.Key.ValueString()
	}
}
