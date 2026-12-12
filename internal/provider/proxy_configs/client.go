package proxy_configs

import (
	"context"
	"net/http"

	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

type proxyConfigClient struct {
	client *permit.Client
	// api sends the request of update, since the SDK cannot send should_delete.
	api *apiclient.Client
}

// create creates the planned proxy config and returns it as the API returned it,
// with its mapping rules matched to the planned ones by orderMappingRules, and
// with the planned auth_secret when the API returns the secret masked.
func (c *proxyConfigClient) create(ctx context.Context, model proxyConfigModel) (proxyConfigModel, error) {
	proxyConfigCreate, err := model.toProxyConfigCreate(ctx)

	if err != nil {
		return proxyConfigModel{}, err
	}

	proxyConfig, err := c.client.Api.ProxyConfigs.Create(ctx, proxyConfigCreate)

	if err != nil {
		return proxyConfigModel{}, err
	}

	resultModel := proxyConfigModel{}
	resultModel.fromProxyConfigRead(proxyConfig, model.AuthSecret)
	resultModel.MappingRules = orderMappingRules(resultModel.MappingRules, model.MappingRules)

	return resultModel, nil
}

// read returns the proxy config with its mapping rules in the order of the rules
// in model, which the API may hold in another order, and with the auth_secret of
// model when the API returns the secret masked.
func (c *proxyConfigClient) read(ctx context.Context, model proxyConfigModel) (proxyConfigModel, error) {
	proxyConfig, err := c.client.Api.ProxyConfigs.Get(ctx, ident(model))

	if err != nil {
		return proxyConfigModel{}, err
	}

	resultModel := proxyConfigModel{}
	resultModel.fromProxyConfigRead(proxyConfig, model.AuthSecret)
	resultModel.MappingRules = orderMappingRules(resultModel.MappingRules, model.MappingRules)

	return resultModel, nil
}

// storedMappingRules returns the mapping rules of the proxy config in Permit, in
// the order Permit holds them.
func (c *proxyConfigClient) storedMappingRules(
	ctx context.Context, model proxyConfigModel,
) ([]mappingRuleModel, error) {
	proxyConfig, err := c.client.Api.ProxyConfigs.Get(ctx, ident(model))

	if err != nil {
		return nil, err
	}

	stored := proxyConfigModel{}
	stored.fromProxyConfigRead(proxyConfig, nil)

	return stored.MappingRules, nil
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
	var proxyConfig models.ProxyConfigRead
	err = c.api.Do(ctx, http.MethodPatch, c.api.FactsURL("proxy_configs", ident(plan)), patch,
		&proxyConfig)
	if err != nil {
		return proxyConfigModel{}, err
	}
	resultModel := proxyConfigModel{}
	resultModel.fromProxyConfigRead(&proxyConfig, plan.AuthSecret)
	resultModel.MappingRules = orderMappingRules(resultModel.MappingRules, plan.MappingRules)

	return resultModel, nil
}

func (c *proxyConfigClient) delete(ctx context.Context, model proxyConfigModel) error {
	return c.client.Api.ProxyConfigs.Delete(ctx, ident(model))
}

func ident(model proxyConfigModel) string {
	if model.Key.IsNull() {
		return model.Id.ValueString()
	} else {
		return model.Key.ValueString()
	}
}
