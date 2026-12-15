package elements_configs

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// unconfiguredLevel is the permission level of a role that an Elements config
// shows at no level. A request sends a role there to take it off its level, since
// the API only adds roles to levels and moves them between levels.
const unconfiguredLevel = "UNCONFIGURED"

// configurableLevels are the permission levels a configuration can give a role.
var configurableLevels = []string{"LEVEL_1", "LEVEL_2", "LEVEL_3", "LEVEL_4", "HIDDEN"}

// levelSetType is the type of a level's roles in roles_to_levels.
var levelSetType = types.SetType{ElemType: types.StringType}

// requestLevels returns the roles of planned, the roles_to_levels of the plan, by
// level, as a request sends them: {} when the configuration has none, since the
// API requires the field. Each role in prior, the roles_to_levels of the state,
// that planned does not have is sent at UNCONFIGURED.
func requestLevels(ctx context.Context, planned, prior types.Map) (map[string][]string, error) {
	levels, err := roleKeysByLevel(ctx, planned)
	if err != nil {
		return nil, err
	}
	priorLevels, err := roleKeysByLevel(ctx, prior)
	if err != nil {
		return nil, err
	}
	kept := map[string]bool{}
	for _, roles := range levels {
		for _, role := range roles {
			kept[role] = true
		}
	}
	var removed []string
	for _, roles := range priorLevels {
		for _, role := range roles {
			if !kept[role] {
				removed = append(removed, role)
			}
		}
	}
	if len(removed) > 0 {
		slices.Sort(removed)
		levels[unconfiguredLevel] = slices.Compact(removed)
	}
	return levels, nil
}

// roleKeysByLevel returns the role keys of roles_to_levels by level, each list
// sorted. It is empty for a null or unknown map.
func roleKeysByLevel(ctx context.Context, levels types.Map) (map[string][]string, error) {
	keys := map[string][]string{}
	if levels.IsNull() || levels.IsUnknown() {
		return keys, nil
	}
	if diags := levels.ElementsAs(ctx, &keys, false); diags.HasError() {
		return nil, fmt.Errorf("reading roles_to_levels: %v", diags)
	}
	for _, roles := range keys {
		slices.Sort(roles)
	}
	return keys, nil
}

// levelsValue returns the roles the API answered with, by level, as the value of
// roles_to_levels, whose plan or prior state is prior. UNCONFIGURED and levels
// without roles are left out. A key that a level lists more than once, as roles of
// different resources can have the same key, is kept once. It is null when no role
// has a level, unless prior is an empty map, so that an attribute left out of the
// configuration stays null.
func levelsValue(ctx context.Context, answered map[string][]LevelRole, prior types.Map) (
	types.Map, error,
) {
	keys := map[string][]string{}
	for level, roles := range answered {
		if level == unconfiguredLevel || len(roles) == 0 {
			continue
		}
		for _, role := range roles {
			keys[level] = append(keys[level], role.Key)
		}
		slices.Sort(keys[level])
		keys[level] = slices.Compact(keys[level])
	}
	if len(keys) == 0 && (prior.IsNull() || prior.IsUnknown()) {
		return types.MapNull(levelSetType), nil
	}
	levels, diags := types.MapValueFrom(ctx, levelSetType, keys)
	if diags.HasError() {
		return types.Map{}, fmt.Errorf("encoding roles_to_levels: %v", diags)
	}
	return levels, nil
}

// oneLevelPerRole rejects a roles_to_levels that gives a role more than one level,
// which the API would not keep: it would move the role to one of them. Unknown and
// null values, and unknown roles, pass.
type oneLevelPerRole struct{}

func (oneLevelPerRole) Description(context.Context) string {
	return "each role must be at one level at most"
}

func (v oneLevelPerRole) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (oneLevelPerRole) ValidateMap(_ context.Context, request validator.MapRequest,
	response *validator.MapResponse,
) {
	if request.ConfigValue.IsNull() || request.ConfigValue.IsUnknown() {
		return
	}
	levelsOf := map[string][]string{}
	for level, roles := range request.ConfigValue.Elements() {
		set, ok := roles.(types.Set)
		if !ok || set.IsNull() || set.IsUnknown() {
			continue
		}
		for _, role := range set.Elements() {
			if key, ok := knownString(role); ok {
				levelsOf[key] = append(levelsOf[key], level)
			}
		}
	}
	for _, role := range slices.Sorted(maps.Keys(levelsOf)) {
		levels := levelsOf[role]
		if len(levels) < 2 {
			continue
		}
		slices.Sort(levels)
		response.Diagnostics.AddAttributeError(request.Path, "Role at more than one level",
			fmt.Sprintf("The role %q is at %s. A role has one level in an Elements "+
				"configuration: list it under one of them.", role, strings.Join(levels, " and ")))
	}
}

// knownString returns the text of value when it is a known string.
func knownString(value attr.Value) (string, bool) {
	text, ok := value.(types.String)
	if !ok || text.IsNull() || text.IsUnknown() {
		return "", false
	}
	return text.ValueString(), true
}
