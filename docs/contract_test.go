package docs_test

import (
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/moonrill/go-backend-template/docs"

	"go.yaml.in/yaml/v3"
)

type schema struct {
	Required   []string
	Properties map[string]map[string]any
}

type contract struct {
	Paths       map[string]map[string]any
	Definitions map[string]schema
	Components  struct{ Schemas map[string]schema }
}

func parseContract(t *testing.T, raw []byte) contract {
	t.Helper()
	var spec contract
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

func responseCodes(spec contract, prefix string) map[string][]string {
	codes := make(map[string][]string)
	for path, item := range spec.Paths {
		for method, value := range item {
			if method == "parameters" {
				continue
			}
			op := value.(map[string]any)
			codes[method+" "+prefix+path] = slices.Sorted(maps.Keys(op["responses"].(map[string]any)))
		}
	}
	return codes
}

func TestAPIContracts(t *testing.T) {
	raw, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	swagger := parseContract(t, []byte(docs.SwaggerInfo.ReadDoc()))
	openapi := parseContract(t, raw)
	if !maps.EqualFunc(responseCodes(swagger, "/api"), responseCodes(openapi, ""), slices.Equal[[]string]) {
		t.Error("Swagger and OpenAPI paths or response codes differ")
	}
	for name, dto := range swagger.Definitions {
		if !strings.HasPrefix(name, "auth.") && !strings.HasPrefix(name, "users.") {
			continue
		}
		_, target, _ := strings.Cut(name, ".")
		switch target {
		case "UserResponse":
			target = "User"
		case "UserSuccessResponse":
			target = "UserSingleResponse"
		}
		other, ok := openapi.Components.Schemas[target]
		slices.Sort(dto.Required)
		slices.Sort(other.Required)
		if !ok || !slices.Equal(dto.Required, other.Required) || len(dto.Properties) != len(other.Properties) {
			t.Errorf("%s: schema missing or fields differ", name)
		}
		for field, prop := range dto.Properties {
			actual, ok := other.Properties[field]
			if !ok || prop["x-nullable"] != actual["nullable"] {
				t.Errorf("%s.%s: field missing or nullability differs", name, field)
			}
			for _, key := range []string{"type", "format", "enum", "default", "minLength", "maxLength", "example"} {
				if _, exists := prop[key]; exists && !reflect.DeepEqual(prop[key], actual[key]) {
					t.Errorf("%s.%s: %s differs", name, field, key)
				}
			}
		}
	}
}
