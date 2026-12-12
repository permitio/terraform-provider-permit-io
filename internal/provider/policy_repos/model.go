package policy_repos

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// policyRepoModel is the state of a permitio_policy_repo.
type policyRepoModel struct {
	Id                    types.String `tfsdk:"id"`
	Project               types.String `tfsdk:"project"`
	Key                   types.String `tfsdk:"key"`
	Url                   types.String `tfsdk:"url"`
	MainBranchName        types.String `tfsdk:"main_branch_name"`
	ActivateWhenValidated types.Bool   `tfsdk:"activate_when_validated"`
	// Credentials is nil in the state of an imported repository before its first
	// read.
	Credentials *credentialsModel `tfsdk:"credentials"`
	Status      types.String      `tfsdk:"status"`
	Active      types.Bool        `tfsdk:"active"`
}

// credentialsModel is the SSH credentials of a policy repository.
type credentialsModel struct {
	Username   types.String `tfsdk:"username"`
	PrivateKey types.String `tfsdk:"private_key"`
	PublicKey  types.String `tfsdk:"public_key"`
}

// repoRef returns how the requests name the repository: by the ID the API gave,
// or else, before the first read of an imported repository, by the key or ID that
// the import ID gave.
func (m policyRepoModel) repoRef() string {
	if id := m.Id.ValueString(); id != "" {
		return id
	}
	return m.Key.ValueString()
}

// privateKey returns the private key that the state or plan m has, or null when it
// has no credentials.
func (m policyRepoModel) privateKey() types.String {
	if m.Credentials == nil {
		return types.StringNull()
	}
	return m.Credentials.PrivateKey
}

// policyRepoCreate is the body of the request that creates a policy repository.
type policyRepoCreate struct {
	Key                   string         `json:"key"`
	URL                   string         `json:"url"`
	MainBranchName        string         `json:"main_branch_name"`
	ActivateWhenValidated bool           `json:"activate_when_validated"`
	Credentials           sshCredentials `json:"credentials"`
}

// sshCredentials is the credentials of a create body. The API's only auth type,
// ssh, is its default, so the body leaves it out, and a public key left out of the
// configuration too.
type sshCredentials struct {
	Username   string  `json:"username"`
	PrivateKey string  `json:"private_key"`
	PublicKey  *string `json:"public_key,omitempty"`
}

// PolicyRepoRead is a policy repository as the API returns it. The API masks the
// private key, so it is left out. It is exported for apicoverage, which decodes
// the spec's answers into it.
type PolicyRepoRead struct {
	ID                    string `json:"id"`
	Key                   string `json:"key"`
	URL                   string `json:"url"`
	MainBranchName        string `json:"main_branch_name"`
	ActivateWhenValidated bool   `json:"activate_when_validated"`
	Status                string `json:"status"`
	Credentials           struct {
		Username  string  `json:"username"`
		PublicKey *string `json:"public_key"`
	} `json:"credentials"`
}

// toModel returns the model of the repository the API answered with. project is
// the project argument of the plan or the prior state, which the API does not
// return: the configuration may name the project by key or by ID. privateKey is
// the private key of the plan or the prior state, as the API masks it. active
// says whether the repository is the active one of its project.
func (r PolicyRepoRead) toModel(project, privateKey types.String, active bool) policyRepoModel {
	publicKey := types.StringPointerValue(r.Credentials.PublicKey)
	if publicKey.ValueString() == "" {
		publicKey = types.StringNull()
	}
	return policyRepoModel{
		Id:                    types.StringValue(r.ID),
		Project:               project,
		Key:                   types.StringValue(r.Key),
		Url:                   types.StringValue(r.URL),
		MainBranchName:        types.StringValue(r.MainBranchName),
		ActivateWhenValidated: types.BoolValue(r.ActivateWhenValidated),
		Credentials: &credentialsModel{
			Username:   types.StringValue(r.Credentials.Username),
			PrivateKey: privateKey,
			PublicKey:  publicKey,
		},
		Status: types.StringValue(r.Status),
		Active: types.BoolValue(active),
	}
}
