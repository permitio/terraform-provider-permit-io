package mockpermit

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// apiIDForm is the form in which the Permit API sends every ID: a UUID written as
// 32 lower-case hex digits, without dashes.
var apiIDForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// dashedID returns id, 32 hex digits, with the dashes of a UUID, which the API
// also takes.
func dashedID(id string) string {
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// TestIDsHaveTheAPIForm checks that every ID the fake sends, in the scope and in
// the objects it creates, nested ones included, has the API's form.
func TestIDsHaveTheAPIForm(t *testing.T) {
	for name, id := range map[string]string{
		"OrganizationID": OrganizationID, "ProjectID": ProjectID,
		"EnvironmentID": EnvironmentID, "OtherProjectID": OtherProjectID,
		"OtherEnvironmentID": OtherEnvironmentID, "UserResourceID": UserResourceID,
		"TenantResourceID": TenantResourceID,
		"ObjectID(1)":      ObjectID(1), "ObjectID(999999999999)": ObjectID(999999999999),
	} {
		if !apiIDForm.MatchString(id) {
			t.Errorf("%s = %q, want 32 lower-case hex digits", name, id)
		}
	}

	m := New(t, Resources)
	created := send(t, m, http.MethodPost, resourcesPath, `{"key": "document",
		"name": "Document", "actions": {"read": {"name": "Read"}},
		"attributes": {"owner": {"type": "string"}}}`, http.StatusOK)
	checked := wantIDFields(t, "the created resource", created)
	if checked < 6 {
		t.Errorf("DID NOT RUN: checked %d ID fields of the created resource, want at least 6",
			checked)
	}
}

// wantIDFields fails the test for every field of value, at any depth, that is
// named id or ends in _id and does not have the API's form, and returns how many
// such fields it checked.
func wantIDFields(t *testing.T, where string, value any) int {
	t.Helper()
	checked := 0
	switch value := value.(type) {
	case map[string]any:
		for field, inner := range value {
			id, isString := inner.(string)
			if isString && (field == "id" || strings.HasSuffix(field, "_id")) {
				checked++
				if !apiIDForm.MatchString(id) {
					t.Errorf("%s: %s = %q, want 32 lower-case hex digits", where, field, id)
				}
				continue
			}
			checked += wantIDFields(t, where+"."+field, inner)
		}
	case []any:
		for _, inner := range value {
			checked += wantIDFields(t, where, inner)
		}
	}
	return checked
}

// TestPathTakesAnIDInEitherForm checks that the fake, as the API does, finds an
// object named in a path by its ID with or without the dashes of a UUID, in any
// case, and finds nothing for the ID of no object.
func TestPathTakesAnIDInEitherForm(t *testing.T) {
	m := New(t, Resources, ResourceRelations)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "file", "name": "File",
		"actions": {}}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "folder", "name": "Folder",
		"actions": {}}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath+"/file/relations",
		`{"key": "parent", "name": "Parent", "subject_resource": "folder"}`, http.StatusOK)

	for _, form := range []func(string) string{
		func(id string) string { return id },
		dashedID,
		strings.ToUpper,
		func(id string) string { return strings.ToUpper(dashedID(id)) },
	} {
		file, relation := form(ObjectID(1)), form(ObjectID(3))
		wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/"+file, "", http.StatusOK),
			`{"key": "file"}`)
		wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/"+file+"/relations/"+relation,
			"", http.StatusOK), `{"key": "parent"}`)
		send(t, m, http.MethodGet, resourcesPath+"/"+form(ObjectID(9)), "", http.StatusNotFound)
	}
}
