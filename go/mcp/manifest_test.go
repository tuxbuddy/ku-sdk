package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testManifest = `{
  "schemaVersion":"1.0","protocolVersion":"2025-03-26","toolCount":2,
  "tools":[
    {"name":"list_clusters","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true},
     "kubuddy":{"kind":"read","dangerLevel":"LOW","requiresApproval":false,"planOnly":false,"dryRunSupported":false}},
    {"name":"apply_plan","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":false},
     "kubuddy":{"kind":"write","dangerLevel":"HIGH","requiresApproval":true,"planOnly":false,"dryRunSupported":false}}
  ]
}`

func TestToolManifestWithVisibleTools(t *testing.T) {
	_, srv := newFakeMCP(t)
	tools, err := newMCPTestClient(t, srv).ListTools(t.Context())
	if err != nil || len(tools) != 2 {
		t.Fatalf("ListTools: %d tools, %v", len(tools), err)
	}
	data := []byte(testManifest)
	manifest, err := ParseToolManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	clear(data)
	read, ok := manifest.Lookup(tools[0])
	if !ok || !read.ReadOnlyHint || read.RequiresApproval {
		t.Fatalf("unexpected list_clusters hints: %+v (%v)", read, ok)
	}
	write, ok := manifest.Lookup(tools[1])
	if !ok || write.ReadOnlyHint || !write.RequiresApproval || write.DangerLevel != "HIGH" || write.PlanOnly {
		t.Fatalf("unexpected apply_plan hints: %+v (%v)", write, ok)
	}
	if len(tools[1].Annotations) != 0 {
		t.Fatal("offline annotations were written into the server response")
	}
}

func TestToolManifestRejectsInvalidOrStaleData(t *testing.T) {
	for _, tc := range []struct{ old, new string }{
		{`"schemaVersion":"1.0"`, `"schemaVersion":"2.0"`},
		{`2025-03-26`, `unknown`},
		{`"toolCount":2`, `"toolCount":1`},
		{`list_clusters`, `apply_plan`},
		{`list_clusters`, `create_plan`},
		{`list_clusters`, `append_step_to_plan`},
		{`list_clusters`, `finalize_plan`},
		{`"readOnlyHint":true`, `"readOnlyHint":false`},
		{`"readOnlyHint":true`, ``},
		{`"kind":"write"`, `"kind":"read"`},
		{`"dangerLevel":"HIGH"`, `"dangerLevel":"LOW"`},
		{`"requiresApproval":true`, `"requiresApproval":false`},
		{`"requiresApproval":true`, `"requiresApproval":null`},
		{`"planOnly":false`, `"planOnly":true`},
		{`"dryRunSupported":false`, `"dryRunSupported":0`},
		{`"inputSchema":{"type":"object"}`, `"inputSchema":null`},
	} {
		s := strings.Replace(testManifest, tc.old, tc.new, 1)
		if m, err := ParseToolManifest([]byte(s)); err == nil || m != nil {
			t.Errorf("accepted %s changed to %s", tc.old, tc.new)
		}
	}
}

func TestToolManifestLookupRequiresMatchingSchema(t *testing.T) {
	s := strings.Replace(testManifest, `{"type":"object"}`, `{"type":"object","maximum":9007199254740992}`, 1)
	m, err := ParseToolManifest([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	tool := Tool{Name: "list_clusters", InputSchema: json.RawMessage(`{ "maximum": 9007199254740992, "type": "object" }`)}
	if _, ok := m.Lookup(tool); !ok {
		t.Fatal("equivalent schema rejected")
	}
	for _, other := range []Tool{
		{Name: "unknown", InputSchema: tool.InputSchema},
		{Name: tool.Name, InputSchema: json.RawMessage(`{"type":"object","maximum":9007199254740993}`)},
		{Name: tool.Name, InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: tool.Name, InputSchema: json.RawMessage(`null`)},
		{Name: tool.Name, InputSchema: tool.InputSchema, Annotations: json.RawMessage(`{"readOnlyHint":false}`)},
		{Name: tool.Name, InputSchema: tool.InputSchema, Annotations: json.RawMessage(`{"readOnlyHint":0}`)},
	} {
		if h, ok := m.Lookup(other); ok || h != (ToolHints{}) {
			t.Errorf("unexpected hints for %+v", other)
		}
	}
}

func TestToolManifestMatchesServiceCatalog(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "spec", "mcp", "tools.json"))
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("the standalone Go module does not include the repository spec")
	}
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseToolManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Tools []Tool }
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, tool := range doc.Tools {
		tool.Annotations = nil // The v0.5.2 tools/list response omits annotations.
		if _, ok := m.Lookup(tool); !ok {
			t.Errorf("missing match for %q", tool.Name)
		}
	}
	t.Logf("matched %d declarations without wire hints", len(doc.Tools))
}
