package elements_configs

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// levelsOf returns roles_to_levels holding levels.
func levelsOf(t *testing.T, levels map[string][]string) types.Map {
	t.Helper()
	value, diags := types.MapValueFrom(t.Context(), levelSetType, levels)
	if diags.HasError() {
		t.Fatalf("building roles_to_levels %v: %v", levels, diags)
	}
	return value
}

// webhookOf returns a webhook with url and token, or a null token for "".
func webhookOf(t *testing.T, url, token string) types.Object {
	t.Helper()
	bearer := types.StringNull()
	if token != "" {
		bearer = types.StringValue(token)
	}
	value, diags := types.ObjectValueFrom(t.Context(), webhookAttributeTypes,
		webhookModel{URL: types.StringValue(url), BearerToken: bearer})
	if diags.HasError() {
		t.Fatalf("building the webhook: %v", diags)
	}
	return value
}

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	model := elementsConfigModel{
		Key:           types.StringValue("users"),
		Name:          types.StringValue("Users"),
		ElementsType:  types.StringValue("audit_log"),
		Settings:      jsontypes.NewNormalizedNull(),
		RolesToLevels: types.MapNull(levelSetType),
		Webhook:       types.ObjectNull(webhookAttributeTypes),
	}
	client := func(url string) elementsConfigClient {
		return elementsConfigClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.ElementsConfigs,
		map[string]func(ctx context.Context, url string){
			"elements_configs.create (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.create(ctx, model)
			},
			"elements_configs.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, "users", model)
			},
			"elements_configs.update (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.update(ctx, model, model)
			},
			"elements_configs.delete (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.delete(ctx, "users")
			},
		})
}

// TestRequestFields checks the fields a request sends: {} for settings and roles
// left out, the webhook with a null bearer token when the configuration has none,
// no webhook without one, and an error for settings that are not a JSON object.
func TestRequestFields(t *testing.T) {
	plan := elementsConfigModel{
		Name:               types.StringValue("Users"),
		ElementsType:       types.StringValue("user_management"),
		Settings:           jsontypes.NewNormalizedNull(),
		EmailNotifications: types.BoolValue(true),
		RolesToLevels:      types.MapNull(levelSetType),
		Webhook:            webhookOf(t, "https://hooks.example.com", ""),
	}
	fields, err := requestFields(t.Context(), plan, types.MapNull(levelSetType))
	if err != nil {
		t.Fatalf("requestFields() error = %v", err)
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("encoding the fields: %v", err)
	}
	const want = `{"name":"Users","elements_type":"user_management","settings":{},` +
		`"email_notifications":true,"roles_to_levels":{},` +
		`"webhook":{"url":"https://hooks.example.com","bearer_token":null}}`
	if string(encoded) != want {
		t.Errorf("requestFields() encodes as %s, want %s", encoded, want)
	}

	plan.Webhook = types.ObjectNull(webhookAttributeTypes)
	plan.Settings = jsontypes.NewNormalizedValue(`{"rows": 9007199254740993}`)
	fields, err = requestFields(t.Context(), plan, types.MapNull(levelSetType))
	if err != nil {
		t.Fatalf("requestFields() error = %v", err)
	}
	encoded, _ = json.Marshal(fields)
	if strings.Contains(string(encoded), "webhook") ||
		!strings.Contains(string(encoded), `"settings":{"rows":9007199254740993}`) {
		t.Errorf("requestFields() without a webhook encodes as %s, want no webhook and "+
			"the exact number", encoded)
	}

	plan.Settings = jsontypes.NewNormalizedValue(`[1]`)
	if _, err := requestFields(t.Context(), plan, types.MapNull(levelSetType)); err == nil {
		t.Error("requestFields() succeeded, want an error for settings [1]")
	}
}

// TestRequestLevels checks that a role of the state that the plan leaves out is
// sent at UNCONFIGURED, and a role the plan moves to another level is not.
func TestRequestLevels(t *testing.T) {
	tests := []struct {
		name           string
		planned, prior types.Map
		want           map[string][]string
	}{
		{
			name:    "create",
			planned: levelsOf(t, map[string][]string{"LEVEL_1": {"b", "a"}}),
			prior:   types.MapNull(levelSetType),
			want:    map[string][]string{"LEVEL_1": {"a", "b"}},
		},
		{
			name:    "a role moved and roles removed",
			planned: levelsOf(t, map[string][]string{"HIDDEN": {"a"}}),
			prior: levelsOf(t, map[string][]string{
				"LEVEL_1": {"a", "c"}, "LEVEL_2": {"b"},
			}),
			want: map[string][]string{"HIDDEN": {"a"}, "UNCONFIGURED": {"b", "c"}},
		},
		{
			name:    "every role removed",
			planned: types.MapNull(levelSetType),
			prior:   levelsOf(t, map[string][]string{"LEVEL_1": {"a"}}),
			want:    map[string][]string{"UNCONFIGURED": {"a"}},
		},
		{
			name:    "nothing",
			planned: types.MapNull(levelSetType),
			prior:   types.MapNull(levelSetType),
			want:    map[string][]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := requestLevels(t.Context(), tt.planned, tt.prior)
			if err != nil {
				t.Fatalf("requestLevels() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("requestLevels() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestLevelsValue checks that the roles the API answers with leave out
// UNCONFIGURED and levels without roles, and are null when no role has a level,
// unless the prior value is an empty map, and that a key a level lists twice is
// kept once rather than failing the read.
func TestLevelsValue(t *testing.T) {
	answered := map[string][]LevelRole{
		"LEVEL_1": {{Key: "b"}, {Key: "a"}}, "UNCONFIGURED": {{Key: "c"}}, "HIDDEN": {},
	}
	got, err := levelsValue(t.Context(), answered, types.MapNull(levelSetType))
	if err != nil {
		t.Fatalf("levelsValue() error = %v", err)
	}
	if want := levelsOf(t, map[string][]string{"LEVEL_1": {"a", "b"}}); !got.Equal(want) {
		t.Errorf("levelsValue() = %v, want %v", got, want)
	}

	unconfigured := map[string][]LevelRole{"UNCONFIGURED": {{Key: "c"}}}
	got, _ = levelsValue(t.Context(), unconfigured, types.MapNull(levelSetType))
	if !got.IsNull() {
		t.Errorf("levelsValue() with a null prior = %v, want null", got)
	}
	empty := levelsOf(t, map[string][]string{})
	got, _ = levelsValue(t.Context(), unconfigured, empty)
	if !got.Equal(empty) {
		t.Errorf("levelsValue() with an empty prior = %v, want an empty map", got)
	}

	repeated := map[string][]LevelRole{
		"LEVEL_1": {{Key: "reviewer"}, {Key: "admin"}, {Key: "reviewer"}},
		"LEVEL_2": {{Key: "reviewer"}},
	}
	got, err = levelsValue(t.Context(), repeated, types.MapNull(levelSetType))
	if err != nil {
		t.Fatalf("levelsValue() with a key listed twice at a level: error = %v", err)
	}
	want := levelsOf(t, map[string][]string{
		"LEVEL_1": {"admin", "reviewer"}, "LEVEL_2": {"reviewer"},
	})
	if !got.Equal(want) {
		t.Errorf("levelsValue() with a key listed twice at a level = %v, want %v", got, want)
	}
}

// TestSettingsValue checks which value of the settings attribute the API's settings
// give for each prior value.
func TestSettingsValue(t *testing.T) {
	tests := []struct {
		name     string
		answered string
		prior    jsontypes.Normalized
		want     jsontypes.Normalized
	}{
		{
			name:     "booleans stored as numbers keep the prior value",
			answered: `{"a": 1, "b": 0, "c": "x", "d": 5, "e": null}`,
			prior:    jsontypes.NewNormalizedValue(`{"a": true, "b": false, "c": "x", "d": 5}`),
			want:     jsontypes.NewNormalizedValue(`{"a": true, "b": false, "c": "x", "d": 5}`),
		},
		{
			name:     "booleans returned as booleans keep the prior value",
			answered: `{"a": true}`,
			prior:    jsontypes.NewNormalizedValue(`{"a": true}`),
			want:     jsontypes.NewNormalizedValue(`{"a": true}`),
		},
		{
			name:     "a changed value is the API's",
			answered: `{"a": 0}`,
			prior:    jsontypes.NewNormalizedValue(`{"a": true}`),
			want:     jsontypes.NewNormalizedValue(`{"a":0}`),
		},
		{
			name:     "an added setting is the API's",
			answered: `{"a": 1, "b": "x"}`,
			prior:    jsontypes.NewNormalizedValue(`{"a": true}`),
			want:     jsontypes.NewNormalizedValue(`{"a":1,"b":"x"}`),
		},
		{
			name:     "a removed setting is the API's",
			answered: `{"a": 1}`,
			prior:    jsontypes.NewNormalizedValue(`{"a": true, "b": "x"}`),
			want:     jsontypes.NewNormalizedValue(`{"a":1}`),
		},
		{
			name:     "no prior value",
			answered: `{"a": 1}`,
			prior:    jsontypes.NewNormalizedNull(),
			want:     jsontypes.NewNormalizedValue(`{"a":1}`),
		},
		{
			name:     "only nulls and no prior value",
			answered: `{"a": null}`,
			prior:    jsontypes.NewNormalizedNull(),
			want:     jsontypes.NewNormalizedNull(),
		},
		{
			name:     "none and an empty prior value",
			answered: `null`,
			prior:    jsontypes.NewNormalizedValue(`{}`),
			want:     jsontypes.NewNormalizedValue(`{}`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var answered map[string]any
			if err := json.Unmarshal([]byte(tt.answered), &answered); err != nil {
				t.Fatalf("decoding %s: %v", tt.answered, err)
			}
			got, err := settingsValue(answered, tt.prior)
			if err != nil {
				t.Fatalf("settingsValue() error = %v", err)
			}
			if !got.Equal(tt.want) {
				t.Errorf("settingsValue() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestSettingsValidator checks the errors of the settings validator for each kind
// of value, and that it leaves settings that are not an object, unknown or null to
// the other validators.
func TestSettingsValidator(t *testing.T) {
	tests := []struct {
		settings jsontypes.Normalized
		want     []string
	}{
		{jsontypes.NewNormalizedValue(`{"a": "x", "b": 10, "c": true, "d": 1e3, "e": "1a"}`),
			nil},
		{jsontypes.NewNormalizedValue(`{"a": "12", "b": "-1_000", "c": " ٣ "}`), []string{
			`The setting "a" is "12", a string of digits`,
			`The setting "b" is "-1_000", a string of digits`,
			`The setting "c" is " ٣ ", a string of digits`,
		}},
		{jsontypes.NewNormalizedValue(`{"a": 1.5, "b": null, "c": [], "d": {}}`), []string{
			`The setting "a" is 1.5, which Permit does not store`,
			`The setting "b" is null`, `The setting "c" is a list`, `The setting "d" is an object`,
		}},
		{jsontypes.NewNormalizedValue(`[1]`), nil},
		{jsontypes.NewNormalizedUnknown(), nil},
		{jsontypes.NewNormalizedNull(), nil},
	}
	for _, tt := range tests {
		request := validator.StringRequest{
			Path: path.Root("settings"), ConfigValue: tt.settings.StringValue,
		}
		var response validator.StringResponse
		settingsValidator{}.ValidateString(t.Context(), request, &response)
		var got []string
		for _, diagnostic := range response.Diagnostics.Errors() {
			got = append(got, diagnostic.Detail())
		}
		if len(got) != len(tt.want) {
			t.Errorf("settings %s: errors %q, want %d errors", tt.settings, got, len(tt.want))
			continue
		}
		for i, want := range tt.want {
			if !strings.HasPrefix(got[i], want) {
				t.Errorf("settings %s: error %q, want it to start with %q", tt.settings,
					got[i], want)
			}
		}
	}
}

// TestOneLevelPerRole checks that the validator names each role at more than one
// level, and passes a role at one level, unknown roles and unknown and null maps.
func TestOneLevelPerRole(t *testing.T) {
	unknownRole, diags := types.SetValue(types.StringType,
		[]attr.Value{types.StringUnknown(), types.StringValue("a")})
	if diags.HasError() {
		t.Fatal(diags)
	}
	withUnknown, diags := types.MapValue(levelSetType, map[string]attr.Value{
		"LEVEL_1": unknownRole, "LEVEL_2": types.SetUnknown(types.StringType),
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	tests := []struct {
		levels types.Map
		want   []string
	}{
		{levelsOf(t, map[string][]string{
			"LEVEL_1": {"a", "b", "c"}, "LEVEL_2": {"b"}, "HIDDEN": {"a", "b"},
		}), []string{
			`The role "a" is at HIDDEN and LEVEL_1.`,
			`The role "b" is at HIDDEN and LEVEL_1 and LEVEL_2.`,
		}},
		{levelsOf(t, map[string][]string{"LEVEL_1": {"a"}, "LEVEL_2": {"b"}}), nil},
		{withUnknown, nil},
		{types.MapUnknown(levelSetType), nil},
		{types.MapNull(levelSetType), nil},
	}
	for _, tt := range tests {
		request := validator.MapRequest{Path: path.Root("roles_to_levels"), ConfigValue: tt.levels}
		var response validator.MapResponse
		oneLevelPerRole{}.ValidateMap(t.Context(), request, &response)
		var got []string
		for _, diagnostic := range response.Diagnostics.Errors() {
			got = append(got, diagnostic.Detail())
		}
		if len(got) != len(tt.want) || !slices.EqualFunc(got, tt.want, strings.HasPrefix) {
			t.Errorf("roles_to_levels %s: errors %q, want %q", tt.levels, got, tt.want)
		}
	}
}

// TestWebhookValue checks that the webhook the API answers with keeps the bearer
// token of the prior value, has none without one, and is null when the API has no
// webhook.
func TestWebhookValue(t *testing.T) {
	answered := ConfigRead{Webhook: &WebhookRead{URL: "https://new.example.com"}}
	got, err := answered.webhookValue(t.Context(), webhookOf(t, "https://old.example.com", "t"))
	if err != nil {
		t.Fatalf("webhookValue() error = %v", err)
	}
	if want := webhookOf(t, "https://new.example.com", "t"); !got.Equal(want) {
		t.Errorf("webhookValue() = %v, want %v", got, want)
	}
	got, _ = answered.webhookValue(t.Context(), types.ObjectNull(webhookAttributeTypes))
	if want := webhookOf(t, "https://new.example.com", ""); !got.Equal(want) {
		t.Errorf("webhookValue() without a prior webhook = %v, want %v", got, want)
	}
	got, _ = ConfigRead{}.webhookValue(t.Context(), webhookOf(t, "https://old.example.com", "t"))
	if !got.IsNull() {
		t.Errorf("webhookValue() without a webhook = %v, want null", got)
	}
}
