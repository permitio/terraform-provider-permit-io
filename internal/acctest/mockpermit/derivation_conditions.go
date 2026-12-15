package mockpermit

import (
	"net/http"
)

const derivationConditionsPattern = implicitGrantsPattern + "/conditions"

// grantedToField is the field of a stored resource role that holds the conditions
// of the derivations that grant it, as {"when": {...}}. The first derivation that
// grants the role sets it, and it stays when the role's derivations are deleted,
// as the API keeps them; it goes with the role. roleRead shows it as the role's
// granted_to, with the role's ID as the API shows the ID of the derivations' own
// object.
const grantedToField = "granted_to"

// RoleDerivationConditions serves the requests permitio_role_derivation_conditions
// sends itself: it reads a resource role, as ResourceRoles.Get does, and sets the
// conditions of the derivations that grant the role. The API keeps those
// conditions only for a role that a derivation granted; setting them on any other
// role fails with a server error, as the API reads conditions it does not have.
var RoleDerivationConditions = Routes{
	{"GET " + resourceRolePattern, "role_derivations.readConditions (HTTP)", (*Server).getRole},
	{
		"PUT " + derivationConditionsPattern, "role_derivations.putConditions (HTTP)",
		(*Server).putDerivationConditions,
	},
}

func (s *Server) putDerivationConditions(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "no_direct_roles_on_object") {
		return
	}
	noDirectRoles, isBool := body["no_direct_roles_on_object"].(bool)
	if _, given := body["no_direct_roles_on_object"]; given && !isBool {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"no_direct_roles_on_object must be a boolean")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _, role, ok := s.pathRole(w, r)
	if !ok {
		return
	}
	block, derived := role[grantedToField].(map[string]any)
	if !derived {
		s.writeError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR",
			"the role has no derivation")
		return
	}
	when := map[string]any{"no_direct_roles_on_object": noDirectRoles}
	block["when"] = when
	s.writeJSON(w, http.StatusOK, when)
}
