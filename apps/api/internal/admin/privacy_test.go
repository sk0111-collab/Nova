package admin

import (
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
)

// TestAdminRoutesAndSchemasNeverExposePrivateMessageData is P11-T7. It scans
// the live chi route table and every documented 2xx admin response schema.
// Together these prove there is no hidden or documented surface that can
// return E2EE envelopes, ciphertext, or private conversation content.
func TestAdminRoutesAndSchemasNeverExposePrivateMessageData(t *testing.T) {
	expected := map[string]bool{
		"POST /auth/login":                 true,
		"POST /auth/mfa/verify":            true,
		"POST /auth/totp/confirm":          true,
		"GET /dashboard":                   true,
		"GET /users":                       true,
		"GET /users/{id}":                  true,
		"POST /users/{id}/suspend":         true,
		"POST /users/{id}/reinstate":       true,
		"POST /users/{id}/revoke-sessions": true,
		"GET /reports":                     true,
		"GET /reports/{id}":                true,
		"POST /reports/{id}/resolve":       true,
		"DELETE /posts/{id}":               true,
		"DELETE /comments/{id}":            true,
		"GET /security/events":             true,
		"GET /audit-logs":                  true,
		"POST /admins":                     true,
	}

	found := map[string]bool{}
	router, ok := NewHandler(nil).(chi.Routes)
	if !ok {
		t.Fatal("admin handler does not expose a chi route table")
	}
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		found[method+" "+route] = true
		return nil
	}); err != nil {
		t.Fatalf("walk admin route table: %v", err)
	}
	for key := range expected {
		if !found[key] {
			t.Errorf("expected admin route %q is not registered", key)
		}
	}
	for key := range found {
		if !expected[key] {
			t.Errorf("unexpected admin route %q would need privacy review", key)
		}
		for _, fragment := range forbiddenRouteFragments {
			if strings.Contains(strings.ToLower(key), fragment) {
				t.Errorf("admin route %q contains private-message fragment %q", key, fragment)
			}
		}
	}

	document := loadAdminOpenAPI(t)
	documented := map[string]bool{}
	for _, path := range document.Paths.InMatchingOrder() {
		if !strings.HasPrefix(path, "/v1/admin") {
			continue
		}
		item := document.Paths.Find(path)
		if item == nil {
			continue
		}
		for method := range item.Operations() {
			documented[method+" "+path] = true
		}
	}
	for key := range found {
		method, localPath, ok := strings.Cut(key, " ")
		if !ok || !documented[method+" /v1/admin"+localPath] {
			t.Errorf("registered admin route %q has no matching OpenAPI operation", key)
		}
	}
	for key := range documented {
		method, path, ok := strings.Cut(key, " ")
		if !ok || !found[method+" "+strings.TrimPrefix(path, "/v1/admin")] {
			t.Errorf("documented admin route %q is not registered", key)
		}
	}

	counts := schemaAuditCounts{}
	for _, path := range document.Paths.InMatchingOrder() {
		if !strings.HasPrefix(path, "/v1/admin") {
			continue
		}
		item := document.Paths.Find(path)
		if item == nil {
			continue
		}
		for method, operation := range item.Operations() {
			auditAdminResponses(t, path, method, operation, &counts)
		}
	}
	t.Logf(
		"admin privacy scan: %d registered routes, %d documented operations, %d response schemas, %d closed objects, %d properties checked",
		len(found), len(documented), counts.schemas, counts.objects, counts.properties,
	)
}

var forbiddenRouteFragments = []string{
	"envelope",
	"ciphertext",
	"plaintext",
	"conversation",
	"attachment",
	"private_key",
	"private-key",
}

var forbiddenResponseProperties = []string{
	"ciphertext",
	"envelope",
	"plaintext",
	"private_key",
	"body_json",
	"recipient_device_id",
	"sender_device_id",
}

type schemaAuditCounts struct {
	schemas    int
	objects    int
	properties int
}

func loadAdminOpenAPI(t *testing.T) *openapi3.T {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate admin privacy test source")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "openapi", "openapi.yaml")
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false
	document, err := loader.LoadFromFile(path)
	if err != nil {
		t.Fatalf("load admin OpenAPI document %s: %v", path, err)
	}
	return document
}

func auditAdminResponses(
	t *testing.T,
	path, method string,
	operation *openapi3.Operation,
	counts *schemaAuditCounts,
) {
	t.Helper()
	if operation == nil || operation.Responses == nil {
		t.Errorf("admin operation %s %s has no responses", method, path)
		return
	}
	checked := 0
	for _, status := range operation.Responses.Keys() {
		if !strings.HasPrefix(status, "2") {
			continue
		}
		ref := operation.Responses.Value(status)
		if ref == nil || ref.Value == nil {
			t.Errorf("admin operation %s %s response %s is unresolved", method, path, status)
			continue
		}
		media, ok := ref.Value.Content["application/json"]
		if !ok || media == nil || media.Schema == nil || media.Schema.Value == nil {
			t.Errorf("admin operation %s %s response %s has no JSON schema", method, path, status)
			continue
		}
		checked += 1
		where := fmt.Sprintf("%s %s %s", method, path, status)
		walkAdminSchema(t, where, media.Schema.Value, counts, map[*openapi3.Schema]bool{})
	}
	if checked == 0 {
		t.Errorf("admin operation %s %s has no successful JSON response to audit", method, path)
	}
}

func walkAdminSchema(
	t *testing.T,
	where string,
	schema *openapi3.Schema,
	counts *schemaAuditCounts,
	visited map[*openapi3.Schema]bool,
) {
	t.Helper()
	if schema == nil || visited[schema] {
		return
	}
	visited[schema] = true
	counts.schemas += 1

	if schema.Type.Is("object") {
		counts.objects += 1
		switch {
		case len(schema.Properties) > 0:
			if schema.AdditionalProperties.Has == nil || *schema.AdditionalProperties.Has {
				t.Errorf("%s: object schema with properties must set additionalProperties: false", where)
			}
			for name, property := range schema.Properties {
				counts.properties += 1
				normalized := strings.ToLower(name)
				for _, forbidden := range forbiddenResponseProperties {
					if strings.Contains(normalized, forbidden) {
						t.Errorf("%s: response property %q exposes private-message field %q", where, name, forbidden)
					}
				}
				if property != nil {
					walkAdminSchema(t, where+"."+name, property.Value, counts, visited)
				}
			}
		case schema.AdditionalProperties.Schema == nil:
			description := strings.ToLower(schema.Description)
			if !strings.Contains(description, "non-secret") {
				t.Errorf("%s: free-form object must document that it contains only non-secret metadata", where)
			}
		}
	}

	for _, ref := range schema.OneOf {
		if ref != nil {
			walkAdminSchema(t, where+".oneOf", ref.Value, counts, visited)
		}
	}
	for _, ref := range schema.AnyOf {
		if ref != nil {
			walkAdminSchema(t, where+".anyOf", ref.Value, counts, visited)
		}
	}
	for _, ref := range schema.AllOf {
		if ref != nil {
			walkAdminSchema(t, where+".allOf", ref.Value, counts, visited)
		}
	}
	if schema.Not != nil {
		walkAdminSchema(t, where+".not", schema.Not.Value, counts, visited)
	}
	if schema.Items != nil {
		walkAdminSchema(t, where+"[]", schema.Items.Value, counts, visited)
	}
	if schema.AdditionalProperties.Schema != nil {
		walkAdminSchema(t, where+".additionalProperties", schema.AdditionalProperties.Schema.Value, counts, visited)
	}
}
