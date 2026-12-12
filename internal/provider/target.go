package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	permitConfig "github.com/permitio/permit-golang/pkg/config"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// resolveTarget returns the project and environment that the provider manages, as
// an SDK context with the API key's level, from scope, which resolveAPIKeyScope
// returned, and the project and environment settings:
//
//   - With an environment-level key, the key's project and environment. A project
//     or environment setting must name them.
//   - With a project-level key, the key's project, which a project setting must
//     name, and the environment that the environment setting names in it, or none.
//   - With an organization-level key, the project and the environment of that
//     project that the settings name, or none. An environment needs a project.
//
// A setting that is the ID of the key's own project or environment needs no read.
// For any other setting it reads the project or environment it names, by key or
// ID, so that a wrong one fails here with an error that names its setting, instead
// of every object looking deleted when the API answers 404 for the paths in it.
// With an environment-level key it reads only the key's environment, under the
// project that the project setting names, and never a project, since the API does
// not document that such a key may read its project. The context holds the IDs,
// which the API answers with, so that every later request has them in its path.
// Errors redact apiKey.
func resolveTarget(ctx context.Context, api *apiclient.Client,
	scope *permitConfig.PermitContext, settings providerSettings,
) (*permitConfig.PermitContext, diag.Diagnostics) {
	var diags diag.Diagnostics
	level := scope.APIKeyLevel
	projectID, environmentID := scope.GetProject(), scope.GetEnvironment()
	project, environment := settings.project, settings.environment

	if level == permitConfig.OrganizationAPIKeyLevel && project.value == "" &&
		environment.value != "" {
		addSettingError(&diags, "environment", environment, "Missing Permit.io project",
			fmt.Sprintf("%s is %q, but project is not set. The API key is an "+
				"organization-level key, so the provider needs the project of the "+
				"environment too. Set project in the provider block, or the %s "+
				"environment variable, to the key or ID of the environment's project.",
				environment.source, environment.value, projectEnvVar))
		return nil, diags
	}

	if project.value != "" && !inScope(project.value, projectID) {
		var ok bool
		if level == permitConfig.EnvironmentAPIKeyLevel {
			ok = checkKeyProject(ctx, api, &diags, scope, settings)
		} else {
			projectID, ok = resolveProject(ctx, api, &diags, scope, settings)
		}
		if !ok {
			return nil, diags
		}
	}

	if environment.value != "" && !inScope(environment.value, environmentID) {
		read, err := readEnvironment(ctx, api, projectID, environment.value)
		if err != nil {
			addLookupError(&diags, "environment", environment, "environment of the project "+
				projectID, err, settings.apiKey)
			return nil, diags
		}
		if environmentID != "" && !sameID(read.ID, environmentID) {
			addSettingError(&diags, "environment", environment, "Wrong Permit.io environment",
				fmt.Sprintf("%s is %q, the environment %s, but the API key is %s key of "+
					"the environment %s. Leave %s out, set it to the key's environment, or "+
					"use a key of the environment to manage.", environment.source,
					environment.value, read.ID, keyLevelName(level), environmentID,
					environment.source))
			return nil, diags
		}
		environmentID = read.ID
	}

	return permitConfig.NewPermitContext(level, projectID, environmentID), diags
}

// resolveProject returns the ID of the project that the project setting names, for
// a project-level or organization-level key with scope, and whether it is one the
// provider can manage. It adds an error to diags when it is not.
func resolveProject(ctx context.Context, api *apiclient.Client, diags *diag.Diagnostics,
	scope *permitConfig.PermitContext, settings providerSettings,
) (string, bool) {
	project, projectID := settings.project, scope.GetProject()
	read, err := readProject(ctx, api, project.value)
	if err != nil {
		addLookupError(diags, "project", project, "project", err, settings.apiKey)
		return "", false
	}
	if projectID != "" && !sameID(read.ID, projectID) {
		addWrongProjectError(diags, project, fmt.Sprintf("%s is %q, the project %s",
			project.source, project.value, read.ID), scope)
		return "", false
	}
	return read.ID, true
}

// checkKeyProject reports whether the project setting names the project of an
// environment-level key with scope, and adds an error to diags when it does not.
// It reads the key's environment under the project that the setting names: the
// API finds the environment there only when that is the environment's project.
func checkKeyProject(ctx context.Context, api *apiclient.Client, diags *diag.Diagnostics,
	scope *permitConfig.PermitContext, settings providerSettings,
) bool {
	project := settings.project
	read, err := readEnvironment(ctx, api, project.value, scope.GetEnvironment())
	if errors.Is(err, common.ErrNotFound) {
		addSettingError(diags, "project", project, "Wrong Permit.io project",
			fmt.Sprintf("%s is %q, but the API key is an environment-level key of the "+
				"environment %s in the project %s, and the Permit.io API has no such "+
				"environment in a project with this key or ID. Leave %s out, set it to the "+
				"key's project, or use a key of the project to manage.", project.source,
				project.value, scope.GetEnvironment(), scope.GetProject(), project.source))
		return false
	}
	if err != nil {
		addLookupError(diags, "project", project, "project", err, settings.apiKey)
		return false
	}
	if !sameID(read.ProjectID, scope.GetProject()) {
		addWrongProjectError(diags, project, fmt.Sprintf("%s is %q, the project %s",
			project.source, project.value, read.ProjectID), scope)
		return false
	}
	return true
}

// addWrongProjectError adds the error that the project setting is not the project
// of the API key with scope. found says what the setting names.
func addWrongProjectError(diags *diag.Diagnostics, project setting, found string,
	scope *permitConfig.PermitContext,
) {
	addSettingError(diags, "project", project, "Wrong Permit.io project",
		fmt.Sprintf("%s, but the API key is %s key of the project %s. Leave %s out, set "+
			"it to the key's project, or use a key of the project to manage.", found,
			keyLevelName(scope.APIKeyLevel), scope.GetProject(), project.source))
}

// apiObject is the part of a project or an environment that the provider reads.
type apiObject struct {
	ID string `json:"id"`
	// ProjectID is the ID of an environment's project.
	ProjectID string `json:"project_id"`
}

// readProject reads the project whose key or ID is project.
func readProject(ctx context.Context, api *apiclient.Client, project string) (apiObject, error) {
	var read apiObject
	err := api.Do(ctx, http.MethodGet, api.ProjectsURL(project), nil, &read)
	return read, err
}

// readEnvironment reads the environment whose key or ID is environment, in the
// project whose key or ID is project.
func readEnvironment(
	ctx context.Context, api *apiclient.Client, project, environment string,
) (apiObject, error) {
	var read apiObject
	err := api.Do(ctx, http.MethodGet, api.ProjectsURL(project, "envs", environment), nil,
		&read)
	return read, err
}

// inScope reports whether value, a project or environment setting, is the ID
// scopeID of the API key's own project or environment.
func inScope(value, scopeID string) bool {
	return scopeID != "" && sameID(value, scopeID)
}

// sameID reports whether a and b are the same Permit ID. The API sends IDs as 32
// lower-case hex digits, and takes them with the dashes of a UUID too, in any case.
func sameID(a, b string) bool {
	return strings.EqualFold(strings.ReplaceAll(a, "-", ""), strings.ReplaceAll(b, "-", ""))
}

// keyLevelName returns the level of an API key with its article, such as "a
// project-level".
func keyLevelName(level permitConfig.APIKeyLevel) string {
	switch level {
	case permitConfig.EnvironmentAPIKeyLevel:
		return "an environment-level"
	case permitConfig.ProjectAPIKeyLevel:
		return "a project-level"
	default:
		return "an organization-level"
	}
}

// addSettingError adds an error about s, the setting of the argument attribute: on
// the argument when the provider block sets it, else without a path, since an
// environment variable sets it.
func addSettingError(diags *diag.Diagnostics, attribute string, s setting,
	summary, detail string,
) {
	if s.source == attribute {
		diags.AddAttributeError(path.Root(attribute), summary, detail)
		return
	}
	diags.AddError(summary, detail)
}

// addLookupError adds the error of reading the object, such as "project", that s,
// the setting of the argument attribute, names, which failed with err. The API
// answers 404 for an object that does not exist or that the API key cannot read.
// apiKey is redacted.
func addLookupError(diags *diag.Diagnostics, attribute string, s setting, object string,
	err error, apiKey string,
) {
	if errors.Is(err, common.ErrNotFound) {
		addSettingError(diags, attribute, s, "Permit.io "+attribute+" not found",
			fmt.Sprintf("%s is %q, but the Permit.io API has no %s with this key or ID "+
				"that the API key can read. Set %s to the key or ID of the %s to manage.",
				s.source, s.value, object, s.source, attribute))
		return
	}
	hint := scopeErrorHint(err)
	var statusErr *common.APIStatusError
	if errors.As(err, &statusErr) && (statusErr.StatusCode() == http.StatusUnauthorized ||
		statusErr.StatusCode() == http.StatusForbidden) {
		hint = "The Permit.io API did not let the API key read the " + attribute + ". Check " +
			s.source + ": an API key reads only its own organization, project or " +
			"environment and what is in it."
	}
	addSettingError(diags, attribute, s, "Unable to read the Permit.io "+attribute,
		common.RedactCredentials(
			common.APIErrorDetail("read", "the Permit.io "+object, s.value, err), apiKey)+
			"\n\n"+hint)
}
