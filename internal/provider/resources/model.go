package resources

import "time"

// ResourceRead is a resource as the API returns it. The provider reads it with this
// type rather than the SDK's model. It is exported for apicoverage, which decodes
// the spec's answers into it.
type ResourceRead struct {
	Key            string    `json:"key"`
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	ProjectID      string    `json:"project_id"`
	EnvironmentID  string    `json:"environment_id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	Name           string    `json:"name"`
	Urn            *string   `json:"urn"`
	Description    *string   `json:"description"`
	// Actions is nil when the answer has no actions.
	Actions map[string]ActionBlockRead `json:"actions"`
	// Attributes is nil when the answer has no attributes, and empty when it has an
	// empty object.
	Attributes map[string]AttributeBlockRead `json:"attributes"`
	// TypeAttributes is nil when the resource has no type attributes or null.
	TypeAttributes map[string]any `json:"type_attributes"`
}

// ActionBlockRead is an action of a resource as the API returns it.
type ActionBlockRead struct {
	ID string `json:"id"`
	// Name is nil when the API returns the action without a name.
	Name        *string `json:"name"`
	Description *string `json:"description"`
	// Attributes is nil when the action has no attributes or null.
	Attributes map[string]any `json:"attributes"`
}

// AttributeBlockRead is an attribute of a resource as the API returns it.
type AttributeBlockRead struct {
	Type        string  `json:"type"`
	Description *string `json:"description"`
}
