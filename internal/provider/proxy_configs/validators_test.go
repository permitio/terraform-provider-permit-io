package proxy_configs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestHTTPMethodsMatchTheSpec checks that http_method takes exactly the HTTP
// methods of the vendored Permit API spec, in its order.
func TestHTTPMethodsMatchTheSpec(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "coverage", "openapi.json"))
	if err != nil {
		t.Fatalf("reading the vendored spec: %v", err)
	}
	var spec struct {
		Components struct {
			Schemas struct {
				Methods struct {
					Enum []string `json:"enum"`
				} `json:"Methods"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(content, &spec); err != nil {
		t.Fatalf("decoding the vendored spec: %v", err)
	}
	want := spec.Components.Schemas.Methods.Enum
	if len(want) == 0 {
		t.Fatal("the vendored spec has no Methods enum")
	}
	if got := httpMethods(); !slices.Equal(got, want) {
		t.Errorf("httpMethods() = %q, want the spec's %q", got, want)
	}
}
