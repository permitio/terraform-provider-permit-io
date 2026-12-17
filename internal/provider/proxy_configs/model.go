package proxy_configs

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
)

// allowedAuthMechanisms are the auth mechanisms the API takes, in the order the
// error about one it does not list names them. v2 has no exported list of them.
var allowedAuthMechanisms = []models.AuthMechanism{
	models.AuthMechanismBearer,
	models.AuthMechanismBasic,
	models.AuthMechanismHeaders,
}

type mappingRuleModel struct {
	Url        types.String `tfsdk:"url"`
	UrlType    types.String `tfsdk:"url_type"`
	HttpMethod types.String `tfsdk:"http_method"`
	Resource   types.String `tfsdk:"resource"`
	Action     types.String `tfsdk:"action"`
	Priority   types.Int64  `tfsdk:"priority"`
	Headers    types.Map    `tfsdk:"headers"`
}

type authSecretModel struct {
	Basic   types.String            `tfsdk:"basic"`
	Bearer  types.String            `tfsdk:"bearer"`
	Headers map[string]types.String `tfsdk:"headers"`
}

type proxyConfigModel struct {
	Id             types.String `tfsdk:"id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	EnvironmentId  types.String `tfsdk:"environment_id"`
	Key            types.String `tfsdk:"key"`
	Name           types.String `tfsdk:"name"`
	AuthMechanism  types.String `tfsdk:"auth_mechanism"`
	// AuthSecret is nil in the state of a proxy config imported with an API key
	// that reads the secret masked.
	AuthSecret   *authSecretModel   `tfsdk:"auth_secret"`
	MappingRules []mappingRuleModel `tfsdk:"mapping_rules"`
}

// maskedSecret is what the API returns in place of a proxy config's secret to an
// API key that may not update the proxy config.
const maskedSecret = "********"

// proxyConfigCreate is the body of a proxy config create.
type proxyConfigCreate struct {
	Key           string `json:"key"`
	Name          string `json:"name"`
	AuthMechanism string `json:"auth_mechanism"`
	// Secret is a string for Bearer and Basic, and an object of header values for
	// Headers.
	Secret       any                  `json:"secret"`
	MappingRules []models.MappingRule `json:"mapping_rules"`
}

// ProxyConfigRead is a proxy config as the API returns it to the create, get and
// update the provider sends. It is exported for apicoverage, which decodes the
// spec's responses of those operations into it.
type ProxyConfigRead struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organization_id"`
	ProjectID      string `json:"project_id"`
	EnvironmentID  string `json:"environment_id"`
	Key            string `json:"key"`
	Name           string `json:"name"`
	// AuthMechanism is nil when the API returns null, which means Bearer.
	AuthMechanism *string `json:"auth_mechanism"`
	// Secret is a string, an object of header values or nil; see readSecret.
	Secret       any                  `json:"secret"`
	MappingRules []models.MappingRule `json:"mapping_rules"`
}

func (model *proxyConfigModel) toProxyConfigCreate(ctx context.Context) (proxyConfigCreate, error) {
	mappingRules := make([]models.MappingRule, len(model.MappingRules))

	for i, rule := range model.MappingRules {
		mappingRules[i] = models.MappingRule{
			URL:        rule.Url.ValueString(),
			HTTPMethod: models.Methods(rule.HttpMethod.ValueString()),
			Resource:   rule.Resource.ValueString(),
			Action:     rule.Action.ValueString(),
		}

		if !rule.UrlType.IsNull() {
			mappingRules[i].URLType = models.URLType(rule.UrlType.ValueString())
		}

		if !rule.Priority.IsNull() {
			priority := int(rule.Priority.ValueInt64())
			mappingRules[i].Priority = &priority
		}

		if !rule.Headers.IsNull() {
			headers := make(map[string]string)

			for headerKey, headerValue := range rule.Headers.Elements() {
				tfValue, err := headerValue.ToTerraformValue(ctx)

				if err != nil {
					return proxyConfigCreate{}, err
				}

				var strValue string
				err = tfValue.As(&strValue)

				if err != nil {
					return proxyConfigCreate{}, err
				}

				headers[headerKey] = strValue
			}

			mappingRules[i].Headers = headers
		}
	}

	return proxyConfigCreate{
		Key:           model.Key.ValueString(),
		Name:          model.Name.ValueString(),
		AuthMechanism: model.AuthMechanism.ValueString(),
		Secret:        model.secret(),
		MappingRules:  mappingRules,
	}, nil
}

// secret returns the secret that auth_mechanism names, as the API takes it: the
// string of auth_secret.bearer or auth_secret.basic, or the header values of
// auth_secret.headers. A plan always has auth_secret, which is required.
func (model *proxyConfigModel) secret() any {
	if model.AuthSecret == nil {
		return nil
	}
	switch models.AuthMechanism(model.AuthMechanism.ValueString()) {
	case models.AuthMechanismBasic:
		return model.AuthSecret.Basic.ValueString()
	case models.AuthMechanismBearer:
		return model.AuthSecret.Bearer.ValueString()
	case models.AuthMechanismHeaders:
		headers := make(map[string]string, len(model.AuthSecret.Headers))
		for name, value := range model.AuthSecret.Headers {
			headers[name] = value.ValueString()
		}
		return headers
	}
	return nil
}

// proxyConfigPatch is the body of a proxy config update. It always has the secret
// and the auth_mechanism: the API takes a missing auth_mechanism as Bearer, the
// spec's default, and whether it accepts an update without the secret, which the
// spec marks optional, is unconfirmed. The API merges the mapping rules of an
// update into the stored ones by url and http_method, in the order sent: it
// removes the stored rule with the pair of a removedMappingRule, replaces the
// stored rule with the pair of any other rule in its place or adds that rule at
// the end, and keeps every stored rule the update does not name.
type proxyConfigPatch struct {
	Name          string `json:"name"`
	AuthMechanism string `json:"auth_mechanism"`
	Secret        any    `json:"secret"`
	// MappingRules holds a removedMappingRule for each rule the API holds and then
	// a models.MappingRule for each planned rule, so the API ends up with the
	// planned rules in the planned order. It is never nil: the API rejects null.
	MappingRules []any `json:"mapping_rules"`
}

// removedMappingRule asks the API to remove the stored mapping rule with this url
// and http_method. The API requires a resource on every rule, even one it removes.
type removedMappingRule struct {
	Url          string `json:"url"`
	HttpMethod   string `json:"http_method"`
	Resource     string `json:"resource"`
	ShouldDelete bool   `json:"should_delete"`
}

// toProxyConfigPatch returns the update that makes the proxy config with the
// mapping rules in stored, the rules the API holds, the planned one: the planned
// name, auth mechanism and secret, a removedMappingRule for each url and
// http_method in stored, and then the planned mapping rules. The API removes every
// stored rule and then adds each planned one at the end, so one request leaves it
// with exactly the planned rules in the planned order.
func (model *proxyConfigModel) toProxyConfigPatch(
	ctx context.Context, stored []mappingRuleModel,
) (proxyConfigPatch, error) {
	created, err := model.toProxyConfigCreate(ctx)

	if err != nil {
		return proxyConfigPatch{}, err
	}

	rules := make([]any, 0, len(stored)+len(created.MappingRules))
	removed := map[mappingRuleKey]bool{}
	for _, rule := range stored {
		key := rule.key()
		if removed[key] {
			continue
		}
		removed[key] = true
		rules = append(rules, removedMappingRule{
			Url:          key.url,
			HttpMethod:   key.httpMethod,
			Resource:     rule.Resource.ValueString(),
			ShouldDelete: true,
		})
	}
	for _, rule := range created.MappingRules {
		rules = append(rules, rule)
	}

	return proxyConfigPatch{
		Name:          created.Name,
		AuthMechanism: created.AuthMechanism,
		Secret:        created.Secret,
		MappingRules:  rules,
	}, nil
}

// mappingRuleKey is what the API identifies a mapping rule by: its url and
// http_method.
type mappingRuleKey struct {
	url, httpMethod string
}

func (rule mappingRuleModel) key() mappingRuleKey {
	return mappingRuleKey{url: rule.Url.ValueString(), httpMethod: rule.HttpMethod.ValueString()}
}

// orderMappingRules returns rules, as the API returned them, in the order of the
// same rules in want, matched by url and http_method, followed by the rules want
// does not have, in the API's order. An update leaves the API with the planned
// order, but a change made outside Terraform can leave it with another. The state
// keeps the configuration's order, and a rule only the API has goes at the end,
// where the next plan removes it. The API returns a rule without headers with an
// empty map, which fromProxyConfigRead reads as null, so a rule whose match in
// want has an empty map of headers gets an empty map. The API treats an empty
// action as none and returns none, so a rule whose match in want has an action
// of "" gets "".
func orderMappingRules(rules, want []mappingRuleModel) []mappingRuleModel {
	used := make([]bool, len(rules))
	ordered := make([]mappingRuleModel, 0, len(rules))
	for _, wanted := range want {
		for i, rule := range rules {
			if !used[i] && rule.key() == wanted.key() {
				used[i] = true
				if rule.Headers.IsNull() && !wanted.Headers.IsNull() &&
					!wanted.Headers.IsUnknown() && len(wanted.Headers.Elements()) == 0 {
					rule.Headers = types.MapValueMust(types.StringType, map[string]attr.Value{})
				}
				if rule.Action.IsNull() && !wanted.Action.IsNull() &&
					!wanted.Action.IsUnknown() && wanted.Action.ValueString() == "" {
					rule.Action = types.StringValue("")
				}
				ordered = append(ordered, rule)
				break
			}
		}
	}
	for i, rule := range rules {
		if !used[i] {
			ordered = append(ordered, rule)
		}
	}
	return ordered
}

// secretMasked reports whether the API returned the secret masked, as it does to
// an API key that may not update the proxy config.
func (read *ProxyConfigRead) secretMasked() bool {
	secret, ok := read.Secret.(string)
	return ok && secret == maskedSecret
}

// fromProxyConfigRead sets the model to the proxy config the API returned. When
// the API returns the secret masked, the model keeps known, the auth_secret that
// Terraform has, which is nil when Terraform has none. When the API returns no
// secret, the model has no auth_secret, so the next plan sends the secret. It fails
// when the API returns an auth mechanism the provider does not know, or a secret
// whose form does not fit the auth mechanism.
func (model *proxyConfigModel) fromProxyConfigRead(
	read *ProxyConfigRead, known *authSecretModel,
) error {
	model.Id = types.StringValue(read.ID)
	model.OrganizationId = types.StringValue(read.OrganizationID)
	model.ProjectId = types.StringValue(read.ProjectID)
	model.EnvironmentId = types.StringValue(read.EnvironmentID)
	model.Key = types.StringValue(read.Key)
	model.Name = types.StringValue(read.Name)
	// A response without auth_mechanism has the API's default, Bearer.
	authMechanism := models.AuthMechanismBearer
	if read.AuthMechanism != nil {
		authMechanism = models.AuthMechanism(*read.AuthMechanism)
	}
	if !authMechanism.Known() {
		return fmt.Errorf("the API returned the auth_mechanism %q, which is not one of %q",
			authMechanism, allowedAuthMechanisms)
	}
	model.AuthMechanism = types.StringValue(string(authMechanism))

	secret, err := readSecret(authMechanism, read.Secret, known)
	if err != nil {
		return err
	}
	model.AuthSecret = secret

	resultRules := make([]mappingRuleModel, len(read.MappingRules))

	for i, rule := range read.MappingRules {
		resultRules[i] = mappingRuleModel{
			Url:        types.StringValue(rule.URL),
			HttpMethod: types.StringValue(string(rule.HTTPMethod)),
			Resource:   types.StringValue(rule.Resource),
		}

		if rule.URLType == models.URLTypeRegex {
			resultRules[i].UrlType = types.StringValue(string(models.URLTypeRegex))
		} else {
			resultRules[i].UrlType = types.StringNull()
		}

		if rule.Action != "" {
			resultRules[i].Action = types.StringValue(rule.Action)
		} else {
			resultRules[i].Action = types.StringNull()
		}

		if rule.Priority != nil {
			priority := int64(*rule.Priority)
			resultRules[i].Priority = types.Int64Value(priority)
		} else {
			resultRules[i].Priority = types.Int64Null()
		}

		if len(rule.Headers) > 0 {
			headers := make(map[string]attr.Value)

			for headerKey, headerValue := range rule.Headers {
				headers[headerKey] = types.StringValue(headerValue)
			}

			resultRules[i].Headers = types.MapValueMust(types.StringType, headers)
		} else {
			resultRules[i].Headers = types.MapNull(types.StringType)
		}
	}

	model.MappingRules = resultRules
	return nil
}

// readSecret returns the auth_secret of a proxy config with mechanism whose
// secret the API returned as secret, decoded from JSON: a string for Bearer and
// Basic, and an object of header values for Headers. It returns known when the API
// returns the secret masked, as it does to an API key that may not update the
// proxy config, and nil when the API returns it null or not at all, as for a
// proxy config that has no secret. Its errors never quote the secret.
func readSecret(
	mechanism models.AuthMechanism, secret any, known *authSecretModel,
) (*authSecretModel, error) {
	switch value := secret.(type) {
	case nil:
		return nil, nil
	case string:
		if value == maskedSecret {
			return known, nil
		}
		switch mechanism {
		case models.AuthMechanismBasic:
			return &authSecretModel{Basic: types.StringValue(value)}, nil
		case models.AuthMechanismBearer:
			return &authSecretModel{Bearer: types.StringValue(value)}, nil
		}
	case map[string]any:
		if mechanism != models.AuthMechanismHeaders {
			break
		}
		headers := make(map[string]types.String, len(value))
		for name, headerValue := range value {
			text, ok := headerValue.(string)
			if !ok {
				return nil, fmt.Errorf("the API returned the Headers secret with a value of "+
					"header %q that is not a string", name)
			}
			headers[name] = types.StringValue(text)
		}
		return &authSecretModel{Headers: headers}, nil
	}
	return nil, fmt.Errorf("the API returned a secret of the wrong form for the auth_mechanism "+
		"%s, which takes %s", mechanism, secretForm(mechanism))
}

// secretForm says what form of secret the API takes for mechanism.
func secretForm(mechanism models.AuthMechanism) string {
	if mechanism == models.AuthMechanismHeaders {
		return "an object of header values"
	}
	return "a string"
}
