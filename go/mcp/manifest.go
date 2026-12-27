package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// ToolHints 是服务端清单提供的展示信息。工具可见性和调用授权由服务端决定。
type ToolHints struct {
	ReadOnlyHint     bool   `json:"readOnlyHint"`
	RequiresApproval bool   `json:"requiresApproval"`
	PlanOnly         bool   `json:"planOnly"`
	DangerLevel      string `json:"dangerLevel"`
	DryRunSupported  bool   `json:"dryRunSupported"`
}

// ToolManifest 保存与服务端版本对应的离线工具清单，解析后可以并发查询。
type ToolManifest struct {
	tools map[string]manifestEntry
}

type manifestEntry struct {
	schema map[string]any
	hints  ToolHints
}

// ParseToolManifest 解析 KuBuddy 服务端发布的 docs/mcp-tools.json。
// 使用部署版本对应的可信文件。缺少操作标记或包含已知错误分类的旧清单会返回错误。
func ParseToolManifest(data []byte) (*ToolManifest, error) {
	var doc struct {
		SchemaVersion   string
		ProtocolVersion string
		ToolCount       int
		Tools           []struct {
			Name        string
			InputSchema json.RawMessage
			Annotations struct{ ReadOnlyHint *bool }
			KuBuddy     struct {
				Kind             string
				RequiresApproval *bool
				PlanOnly         *bool
				DangerLevel      string
				DryRunSupported  *bool
			}
		}
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("mcp: decode tool manifest: %w", err)
	}
	if doc.SchemaVersion != "1.0" || doc.ProtocolVersion != ProtocolVersion {
		return nil, fmt.Errorf("mcp: unsupported tool manifest schema %q or protocol %q", doc.SchemaVersion, doc.ProtocolVersion)
	}
	if doc.ToolCount == 0 || doc.ToolCount != len(doc.Tools) {
		return nil, fmt.Errorf("mcp: invalid tool count %d for %d entries", doc.ToolCount, len(doc.Tools))
	}
	m := &ToolManifest{tools: make(map[string]manifestEntry, len(doc.Tools))}
	for _, t := range doc.Tools {
		if _, exists := m.tools[t.Name]; exists || t.Name == "" || strings.TrimSpace(t.Name) != t.Name {
			return nil, fmt.Errorf("mcp: duplicate or invalid tool name %q", t.Name)
		}
		schema := inputSchema(t.InputSchema)
		if schema == nil {
			return nil, fmt.Errorf("mcp: invalid input schema for %q", t.Name)
		}
		meta := t.KuBuddy
		if t.Annotations.ReadOnlyHint == nil || meta.RequiresApproval == nil || meta.PlanOnly == nil || meta.DryRunSupported == nil {
			return nil, fmt.Errorf("mcp: missing tool hints for %q", t.Name)
		}
		h := ToolHints{
			ReadOnlyHint:     *t.Annotations.ReadOnlyHint,
			RequiresApproval: *meta.RequiresApproval,
			PlanOnly:         *meta.PlanOnly,
			DangerLevel:      meta.DangerLevel,
			DryRunSupported:  *meta.DryRunSupported,
		}
		if !h.valid(t.Name, meta.Kind) {
			return nil, fmt.Errorf("mcp: inconsistent tool hints for %q", t.Name)
		}
		m.tools[t.Name] = manifestEntry{schema: schema, hints: h}
	}
	return m, nil
}

func (h ToolHints) valid(name, kind string) bool {
	if h.DangerLevel != "LOW" && h.DangerLevel != "MEDIUM" && h.DangerLevel != "HIGH" {
		return false
	}
	if (kind != "read" && kind != "write") || h.ReadOnlyHint != (kind == "read") {
		return false
	}
	if (h.PlanOnly && !h.RequiresApproval) || (h.ReadOnlyHint && h.RequiresApproval) {
		return false
	}
	// 旧版清单将这些改动计划状态的工具也标成了只读。
	switch name {
	case "create_plan", "append_step_to_plan", "finalize_plan":
		return !h.ReadOnlyHint
	case "apply_plan", "apply_plan_after_approval":
		return !h.ReadOnlyHint && h.RequiresApproval && h.DangerLevel == "HIGH"
	}
	return true
}

// Lookup 按 ListTools 返回的工具匹配提示。名称、参数结构或只读标记不匹配时，
// 调用方应保留“未知”状态，不能依据零值推断可直接执行。
func (m *ToolManifest) Lookup(tool Tool) (ToolHints, bool) {
	if m == nil {
		return ToolHints{}, false
	}
	entry, ok := m.tools[tool.Name]
	if !ok || !reflect.DeepEqual(entry.schema, inputSchema(tool.InputSchema)) {
		return ToolHints{}, false
	}
	if len(tool.Annotations) > 0 {
		var annotations struct{ ReadOnlyHint *bool }
		if json.Unmarshal(tool.Annotations, &annotations) != nil ||
			(annotations.ReadOnlyHint != nil && *annotations.ReadOnlyHint != entry.hints.ReadOnlyHint) {
			return ToolHints{}, false
		}
	}
	return entry.hints, true
}

// 忽略对象键顺序和空白，保留数字原值，避免大整数在 float64 转换中丢失精度。
func inputSchema(raw json.RawMessage) map[string]any {
	if !json.Valid(raw) {
		return nil
	}
	var schema map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&schema) != nil || schema["type"] != "object" {
		return nil
	}
	return schema
}
