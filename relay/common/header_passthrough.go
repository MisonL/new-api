package common

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// 透传清单的来源归属只看头名：与这条清单来自哪份配置无关。
//
// 归属判定必须只有这一份实现：运行期的注入接线（spec §5.2）与存量拆分迁移
// （spec §5.10）都调用它，两处结论一旦分叉，同一条头名就会在"已标记"与
// "未标记"之间反复横跳。

const (
	// CodexHeaderProfileBaseCLI is the base id of the Codex CLI header profile.
	CodexHeaderProfileBaseCLI = "codex-cli"
	// CodexHeaderProfileBaseDesktop is the base id of the Codex desktop header profile.
	CodexHeaderProfileBaseDesktop = "codex-desktop"
)

// CodexPresetHeaderNames returns the lower-cased header names owned by the
// built-in passthrough presets of the given header profile base ids.
//
// 只有 Codex 系 profile 的预设归模板：透传模式只治理 codex-cli / codex-desktop，
// 别的 profile 预设里的头名归管理员手写。
func CodexPresetHeaderNames(profileBaseIDs ...string) map[string]struct{} {
	names := make(map[string]struct{})
	for _, profileBaseID := range profileBaseIDs {
		baseID := strings.TrimSpace(profileBaseID)
		if baseID == "" {
			continue
		}
		for _, header := range operation_setting.HeaderProfilePassThroughHeaders[baseID] {
			normalized := strings.ToLower(strings.TrimSpace(header))
			if normalized == "" {
				continue
			}
			names[normalized] = struct{}{}
		}
	}
	return names
}

// CodexPresetHeaderNamesForStrategy returns the preset header names of the
// Codex profiles the strategy selects.
//
// 未选中 Codex 系 profile 时返回 nil：这类渠道不参与本机制，它的 param_override
// 原样生效（spec §5.1）。
func CodexPresetHeaderNamesForStrategy(strategy *dto.HeaderProfileStrategy) map[string]struct{} {
	if strategy == nil || !strategy.Enabled {
		return nil
	}
	baseIDs := make([]string, 0, 2)
	for _, profileID := range strategy.SelectedProfileIDs {
		baseID, _, _ := strings.Cut(strings.TrimSpace(profileID), "@")
		baseID = strings.TrimSpace(baseID)
		if baseID != CodexHeaderProfileBaseCLI && baseID != CodexHeaderProfileBaseDesktop {
			continue
		}
		baseIDs = append(baseIDs, baseID)
	}
	if len(baseIDs) == 0 {
		return nil
	}
	return CodexPresetHeaderNames(baseIDs...)
}

// SplitPresetHeaderNames splits header names into the ones owned by the given
// preset set and the ones that stay with the administrator.
//
// The names keep their original spelling and order: 拆分只决定归属，不改写头名。
//
// 通配条目按字面归属、不展开：X-Codex-* 本身就是内置预设的一项，手写的
// X-Custom-* 不在预设集合内，保持 manual。
func SplitPresetHeaderNames(names []string, presetNames map[string]struct{}) (presetOwned, manualOwned []string) {
	for _, name := range names {
		normalized := strings.ToLower(strings.TrimSpace(name))
		if normalized == "" {
			continue
		}
		if _, ok := presetNames[normalized]; ok {
			presetOwned = append(presetOwned, name)
			continue
		}
		manualOwned = append(manualOwned, name)
	}
	return presetOwned, manualOwned
}

// IsConditionalRawOperation reports whether a raw operation is evaluated per
// request (a non-empty "conditions" list or a non-empty "when").
//
// 条件型操作不参与归属拆分：条件不满足时它本就不生效，把它当成模板清单会让不匹配
// 条件的请求也收到整份预设动态头，条件控制被绕过。
func IsConditionalRawOperation(raw map[string]interface{}) bool {
	if raw == nil {
		return false
	}
	if rawConditions, exists := raw["conditions"]; exists && rawConditions != nil {
		if conditions, ok := rawConditions.([]interface{}); ok {
			if len(conditions) > 0 {
				return true
			}
		} else {
			return true
		}
	}
	if rawWhen, exists := raw["when"]; exists {
		switch value := rawWhen.(type) {
		case nil:
			return false
		case string:
			return strings.TrimSpace(value) != ""
		default:
			return true
		}
	}
	return false
}

// AttributePassThroughOperation classifies one raw pass_headers operation by
// preset header-name ownership.
//
// The returned pair holds the operations the caller must write back:
//
//   - template only: the whole operation belongs to the preset;
//   - manual only: no header name of the operation belongs to the preset, so
//     the operation keeps working in every mode;
//   - both: the operation mixes preset names with the operator's own names and
//     must be split into a template part and a manual part.
//
// Both results are nil when the operation needs no attribution: it is not a
// pass_headers operation, it is conditional, or its value cannot be parsed.
//
// 归类按头名归属，不按整条操作：一条操作里可以同时有预设名与自定义头，整条判
// template 会让自定义头在任何模式下都被摘除且不再补回。
func AttributePassThroughOperation(operation map[string]interface{}, presetNames map[string]struct{}) (templateOperation, manualOperation map[string]interface{}) {
	if len(operation) == 0 || len(presetNames) == 0 {
		return nil, nil
	}
	mode, _ := operation["mode"].(string)
	if !strings.EqualFold(strings.TrimSpace(mode), "pass_headers") {
		return nil, nil
	}
	if IsConditionalRawOperation(operation) {
		return nil, nil
	}
	items, err := parseHeaderPassThroughNameItems(operation["value"])
	if err != nil {
		return nil, nil
	}
	presetOwned, manualOwned := SplitPresetHeaderNames(items, presetNames)
	if len(presetOwned) == 0 {
		// 该操作没有预设头名：它不是预设清单，清掉 template 标记后它始终生效。
		if !strings.EqualFold(strings.TrimSpace(sourceOfRawOperation(operation)), ParamOperationSourceTemplate) {
			return nil, nil
		}
		manualOperation = cloneRawParamOperation(operation)
		delete(manualOperation, "source")
		return nil, manualOperation
	}
	templateOperation = cloneRawParamOperation(operation)
	templateOperation["source"] = ParamOperationSourceTemplate
	if len(manualOwned) == 0 {
		// 整条都属于预设：只改来源标记，不动头名集合。
		return templateOperation, nil
	}
	templateOperation["value"] = presetOwned
	manualOperation = cloneRawParamOperation(operation)
	delete(manualOperation, "source")
	manualOperation["value"] = manualOwned
	return templateOperation, manualOperation
}

// sourceOfRawOperation returns the source marker of a raw operation.
func sourceOfRawOperation(operation map[string]interface{}) string {
	source, _ := operation["source"].(string)
	return source
}

// AttributePassThroughOperations classifies the passthrough operations of a raw operation
// list by preset header-name ownership.
//
// Every pass_headers operation whose header names are all owned by the preset becomes a
// single source=template operation. A mixed operation is split into a source=template
// operation holding the preset-owned names and a source=manual operation holding the
// remaining names; the split never adds or removes a header name.
//
// Operations that are not passthrough operations, that are conditional, or that own no preset
// header name are returned unchanged. The order of the returned list follows the input order,
// and a split operation contributes its template part before its manual part.
//
// 运行期接线与存量迁移都调用它：两处判定必须逐字一致，否则同一条头名会在
// "已标记"与"未标记"之间反复横跳。
func AttributePassThroughOperations(operations []interface{}, presetNames map[string]struct{}) []interface{} {
	if len(presetNames) == 0 || len(operations) == 0 {
		return operations
	}
	attributed := make([]interface{}, 0, len(operations))
	for _, rawOperation := range operations {
		operation, isMap := rawOperation.(map[string]interface{})
		if !isMap {
			attributed = append(attributed, rawOperation)
			continue
		}
		templateOperation, manualOperation := AttributePassThroughOperation(operation, presetNames)
		switch {
		case templateOperation == nil && manualOperation == nil:
			attributed = append(attributed, rawOperation)
		case templateOperation == nil:
			attributed = append(attributed, manualOperation)
		case manualOperation == nil:
			attributed = append(attributed, templateOperation)
		default:
			attributed = append(attributed, templateOperation, manualOperation)
		}
	}
	return attributed
}

// PassThroughNameCovered reports whether a header name is covered by a
// pass_headers name list.
//
// A trailing wildcard entry ("x-codex-*") covers every name with that prefix,
// mirroring how pass_headers forwards request headers: the built-in Codex preset
// relies on that wildcard to keep working when the client adds new dynamic
// headers.
func PassThroughNameCovered(headerName string, names []string) bool {
	passed := make(map[string]struct{}, len(names))
	patterns := make([]string, 0, len(names))
	for _, name := range names {
		normalized := normalizeHeaderContextKey(name)
		if normalized == "" {
			continue
		}
		if isPassThroughPattern(normalized) {
			patterns = append(patterns, passThroughPatternPrefix(normalized))
			continue
		}
		passed[normalized] = struct{}{}
	}
	return passThroughNameMatches(normalizeHeaderContextKey(headerName), passed, patterns)
}

// cloneRawParamOperation copies a raw operation so that rewriting its source or
// value never mutates the map it came from.
func cloneRawParamOperation(operation map[string]interface{}) map[string]interface{} {
	cloned := make(map[string]interface{}, len(operation)+1)
	for key, value := range operation {
		cloned[key] = value
	}
	return cloned
}

// parseHeaderPassThroughNameItems walks a pass_headers value and returns the
// header name items it carries, in their original spelling and order.
//
// The accepted shapes are exactly the ones parseHeaderPassThroughNames
// accepts: a comma separated string, a stringified JSON array or object, an
// array, or an object with the headers / names / header keys. Items are
// returned before normalisation so that a caller splitting a list by ownership
// can keep the spelling the operator wrote.
func parseHeaderPassThroughNameItems(value interface{}) ([]string, error) {
	switch raw := value.(type) {
	case nil:
		return nil, fmt.Errorf("pass_headers value is required")
	case string:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, fmt.Errorf("pass_headers value is required")
		}
		if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
			var parsed interface{}
			if err := common.UnmarshalJsonStr(trimmed, &parsed); err == nil {
				return parseHeaderPassThroughNameItems(parsed)
			}
		}
		return strings.Split(trimmed, ","), nil
	case []interface{}:
		items := make([]string, 0, len(raw))
		for _, item := range raw {
			items = append(items, fmt.Sprintf("%v", item))
		}
		return items, nil
	case []string:
		items := make([]string, 0, len(raw))
		items = append(items, raw...)
		return items, nil
	case map[string]interface{}:
		items := make([]string, 0, 8)
		for _, key := range []string{"headers", "names", "header"} {
			sub, exists := raw[key]
			if !exists {
				continue
			}
			subItems, err := parseHeaderPassThroughNameItems(sub)
			if err != nil {
				// 单个键解析失败不影响其它键，和既有解析器的口径一致。
				continue
			}
			items = append(items, subItems...)
		}
		return items, nil
	default:
		return nil, fmt.Errorf("pass_headers value must be string, array or object")
	}
}
