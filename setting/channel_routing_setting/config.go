package channel_routing_setting

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	ConfigName = "channel_routing_setting"

	// ModeTraditional routes requests through per-channel priority/weight.
	ModeTraditional = "traditional"
	// ModeScope routes requests through (group, model, priority) route scopes.
	ModeScope = "scope"

	maxOverrideEntries = 1000
)

// ChannelRoutingSetting selects which routing mechanism handles requests.
// DefaultMode keeps an empty value meaning "follow CHANNEL_ROUTING_V2_ENABLED"
// so existing deployments keep their behaviour until an administrator picks a
// mode explicitly. GroupModes and UserModes are JSON objects mapping a concrete
// group name or user id to a mode; user overrides win over group overrides,
// which win over the default mode.
type ChannelRoutingSetting struct {
	DefaultMode string `json:"default_mode"`
	GroupModes  string `json:"group_modes"`
	UserModes   string `json:"user_modes"`
}

var channelRoutingSetting = ChannelRoutingSetting{}

func init() {
	config.GlobalConfig.Register(ConfigName, &channelRoutingSetting)
}

// GetChannelRoutingSetting returns a snapshot that is safe to read without the
// config manager lock.
func GetChannelRoutingSetting() ChannelRoutingSetting {
	if snapshot, ok := config.SnapshotOf[ChannelRoutingSetting](ConfigName); ok {
		return snapshot
	}
	return channelRoutingSetting
}

func ValidateValue(key string, value string) error {
	_, err := NormalizeValue(key, value)
	return err
}

// NormalizeValue validates one setting field and returns its canonical form.
// Bad values are rejected before the options table is written.
func NormalizeValue(key string, value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	switch key {
	case "default_mode":
		mode := strings.ToLower(trimmed)
		if mode == "" || mode == ModeTraditional || mode == ModeScope {
			return mode, nil
		}
		return "", errors.New("路由模式必须是 traditional 或 scope")
	case "group_modes":
		return normalizeOverrideMap(key, trimmed)
	case "user_modes":
		return normalizeOverrideMap(key, trimmed)
	default:
		return "", fmt.Errorf("未知的渠道路由设置项 %q", key)
	}
}

func normalizeOverrideMap(key string, raw string) (string, error) {
	if raw == "" {
		return "{}", nil
	}
	var parsed map[string]string
	if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
		return "", fmt.Errorf("%s 必须是 JSON 对象", key)
	}
	if len(parsed) > maxOverrideEntries {
		return "", fmt.Errorf("%s 最多支持 %d 条覆盖", key, maxOverrideEntries)
	}
	canonical := make(map[string]string, len(parsed))
	for name, mode := range parsed {
		name = strings.TrimSpace(name)
		mode = strings.ToLower(strings.TrimSpace(mode))
		if name == "" {
			return "", fmt.Errorf("%s 不能包含空的名称", key)
		}
		if mode != ModeTraditional && mode != ModeScope {
			return "", fmt.Errorf("%s.%s 的模式必须是 traditional 或 scope", key, name)
		}
		if key == "user_modes" {
			id, err := strconv.Atoi(name)
			if err != nil || id <= 0 {
				return "", fmt.Errorf("user_modes 的键必须是正整数用户 ID：%q", name)
			}
		}
		canonical[name] = mode
	}
	encoded, err := common.Marshal(canonical)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// parseOverrideMap decodes a canonical override map. Invalid JSON (for example
// rows written before validation existed) is treated as empty so a bad value
// can never route traffic; the config API still surfaces the raw value.
func parseOverrideMap(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return map[string]string{}
	}
	if cached, ok := overrideCache.Load(trimmed); ok {
		return cached.(map[string]string)
	}
	var parsed map[string]string
	if err := common.UnmarshalJsonStr(trimmed, &parsed); err != nil {
		parsed = map[string]string{}
	}
	overrideCache.Store(trimmed, parsed)
	return parsed
}

var overrideCache sync.Map

// ResolveRoutingMode returns the effective mode for one request source, or ""
// when no mode is configured and the caller should fall back to the env flag.
func ResolveRoutingMode(userID int, group string) string {
	setting := GetChannelRoutingSetting()
	return resolveRoutingMode(
		setting.DefaultMode,
		parseOverrideMap(setting.UserModes),
		parseOverrideMap(setting.GroupModes),
		userID,
		group,
	)
}

func resolveRoutingMode(
	defaultMode string,
	userModes map[string]string,
	groupModes map[string]string,
	userID int,
	group string,
) string {
	if userID > 0 {
		if mode := userModes[strconv.Itoa(userID)]; mode != "" {
			return mode
		}
	}
	group = strings.TrimSpace(group)
	if group != "" {
		if mode := groupModes[group]; mode != "" {
			return mode
		}
	}
	return strings.ToLower(strings.TrimSpace(defaultMode))
}

// HasScopeOverride reports whether any group or user override selects scope
// mode. Pool data must be maintained when this is true even if the default
// mode stays traditional.
func HasScopeOverride() bool {
	setting := GetChannelRoutingSetting()
	return containsMode(parseOverrideMap(setting.GroupModes), ModeScope) ||
		containsMode(parseOverrideMap(setting.UserModes), ModeScope)
}

// HasTraditionalOverride reports whether any override keeps legacy routing
// alive. Strict legacy-write guards must stay off in that case.
func HasTraditionalOverride() bool {
	setting := GetChannelRoutingSetting()
	return containsMode(parseOverrideMap(setting.GroupModes), ModeTraditional) ||
		containsMode(parseOverrideMap(setting.UserModes), ModeTraditional)
}

func containsMode(modes map[string]string, target string) bool {
	for _, mode := range modes {
		if mode == target {
			return true
		}
	}
	return false
}

// MarshalOverrides canonicalizes a map for API responses and persistence.
func MarshalOverrides(modes map[string]string) string {
	if len(modes) == 0 {
		return "{}"
	}
	encoded, err := common.Marshal(modes)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
