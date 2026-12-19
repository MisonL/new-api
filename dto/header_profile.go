package dto

import (
	"fmt"
	"math/rand"
	"net/textproto"
	"strings"
)

type HeaderProfileScope string

const (
	HeaderProfileScopeBuiltin HeaderProfileScope = "builtin"
	HeaderProfileScopeUser    HeaderProfileScope = "user"
)

type HeaderProfileCategory string

const (
	HeaderProfileCategoryBrowser     HeaderProfileCategory = "browser"
	HeaderProfileCategoryAICodingCLI HeaderProfileCategory = "ai_coding_cli"
	HeaderProfileCategoryAPISDK      HeaderProfileCategory = "api_sdk"
	HeaderProfileCategoryCustom      HeaderProfileCategory = "custom"
)

type HeaderProfileMode string

const (
	HeaderProfileModeFixed      HeaderProfileMode = "fixed"
	HeaderProfileModeRoundRobin HeaderProfileMode = "round_robin"
	HeaderProfileModeRandom     HeaderProfileMode = "random"
)

type HeaderProfile struct {
	ID                  string                    `json:"id,omitempty"`
	Name                string                    `json:"name,omitempty"`
	Category            HeaderProfileCategory     `json:"category,omitempty"`
	Scope               HeaderProfileScope        `json:"scope,omitempty"`
	Headers             map[string]string         `json:"headers,omitempty"`
	ReadOnly            bool                      `json:"readonly,omitempty"`
	Description         string                    `json:"description,omitempty"`
	PassthroughRequired bool                      `json:"passthrough_required,omitempty"`
	VersionMeta         *HeaderProfileVersionMeta `json:"version_meta,omitempty"`
}

type HeaderProfileVersionMeta struct {
	BaseProfileID string `json:"base_profile_id,omitempty"`
	PackageName   string `json:"package_name,omitempty"`
	Source        string `json:"source,omitempty"`
	Version       string `json:"version,omitempty"`
	Platform      string `json:"platform,omitempty"`
}

// HeaderProfilePassthroughMode decides what the channel does with the real
// client's Codex dynamic request headers (session id, thread id, turn metadata,
// window id and every x-codex-* header) when a header identity profile is in
// use. It is deliberately separate from the profile itself: choosing a profile
// fixes the client identity, and this mode decides whether the incoming dynamic
// headers are forwarded alongside it.
type HeaderProfilePassthroughMode string

const (
	// HeaderProfilePassthroughModeNone sends only the profile's static headers.
	HeaderProfilePassthroughModeNone HeaderProfilePassthroughMode = "none"
	// HeaderProfilePassthroughModePassthrough always forwards the preset dynamic
	// headers and requires them to reach the upstream intact.
	HeaderProfilePassthroughModePassthrough HeaderProfilePassthroughMode = "passthrough"
	// HeaderProfilePassthroughModeAuto keeps the channel's existing behaviour:
	// a channel that already had a forwarding configuration keeps forwarding, a
	// channel without one does not. Rows stored before this field existed carry
	// the empty string, which GetPassthroughMode resolves to auto.
	HeaderProfilePassthroughModeAuto HeaderProfilePassthroughMode = "auto"
)

type HeaderProfileStrategy struct {
	Enabled            bool                         `json:"enabled,omitempty"`
	Mode               HeaderProfileMode            `json:"mode,omitempty"`
	PassthroughMode    HeaderProfilePassthroughMode `json:"passthrough_mode,omitempty"`
	SelectedProfileIDs []string                     `json:"selected_profile_ids,omitempty"`
	Profiles           []HeaderProfile              `json:"profiles,omitempty"`
}

// GetPassthroughMode returns the effective mode. A nil strategy, an unset value
// and an unrecognized value all resolve to auto: an upgrade must not silently
// switch every existing Codex channel from forwarding to not forwarding.
func (s *HeaderProfileStrategy) GetPassthroughMode() HeaderProfilePassthroughMode {
	if s == nil {
		return HeaderProfilePassthroughModeAuto
	}
	switch s.PassthroughMode {
	case HeaderProfilePassthroughModeNone, HeaderProfilePassthroughModePassthrough:
		return s.PassthroughMode
	default:
		return HeaderProfilePassthroughModeAuto
	}
}

const (
	BuiltinCodexCLIUserAgent      = "codex-tui/0.142.4 (Mac OS 15.7.3; aarch64) ghostty/1.3.1 (codex-tui; 0.142.4)"
	BuiltinCodexCLIOriginator     = "codex-tui"
	BuiltinCodexDesktopUserAgent  = "Codex Desktop/0.142.4 (Mac OS 15.7.3; aarch64) unknown (Codex Desktop; 26.623.70822)"
	BuiltinCodexDesktopOriginator = "Codex Desktop"
	BuiltinClaudeCodeUserAgent    = "claude-cli/2.1.197 (external, sdk-cli)"
	BuiltinQwenCodeUserAgent      = "QwenCode/0.19.3 (darwin; arm64)"
	BuiltinDroidCLIUserAgent      = "factory-cli/0.161.0"
	BuiltinAgyUserAgent           = "antigravity/cli/1.0.14 (aidev_client; os_type=darwin; arch=amd64)"
	HeaderProfileLatestVersion    = "latest"
	HeaderProfilePlatformMacOSX64 = "macos-x64"
)

var ResolveNpmCLILatestVersion func(packageName string) (string, bool)

var builtinAICodingCLIPackageNames = map[string]string{
	"codex-cli":   "@openai/codex",
	"claude-code": "@anthropic-ai/claude-code",
	"gemini-cli":  "@google/gemini-cli",
	"qwen-code":   "@qwen-code/qwen-code",
	"droid":       "droid",
}

var BuiltinHeaderProfiles = []HeaderProfile{
	{
		ID:       "chrome-macos",
		Name:     "Chrome macOS",
		Category: HeaderProfileCategoryBrowser,
		Scope:    HeaderProfileScopeBuiltin,
		ReadOnly: true,
		Headers: map[string]string{
			"Accept":             "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
			"Accept-Language":    "en-US,en;q=0.9",
			"Sec-CH-UA":          "\"Google Chrome\";v=\"151\", \"Chromium\";v=\"151\", \"Not.A/Brand\";v=\"24\"",
			"Sec-CH-UA-Mobile":   "?0",
			"Sec-CH-UA-Platform": "\"macOS\"",
			"Sec-CH-UA-Arch":     "\"arm\"",
			"Sec-CH-UA-Bitness":  "\"64\"",
			"User-Agent":         "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.7922.138 Safari/537.36",
		},
	},
	newBuiltinCodexCLIHeaderProfile(),
	newBuiltinCodexDesktopHeaderProfile(),
	newBuiltinCLIHeaderProfile(
		"claude-code",
		"Claude Code",
		map[string]string{
			"User-Agent": BuiltinClaudeCodeUserAgent,
		},
		"默认使用 Claude Code npm latest 版本套用既有客户端 UA 格式；清单暂不可用时保留内置快照。此模板仅固定客户端身份。X-Claude-Code-Session-Id、Anthropic-Version、Anthropic-Beta、X-Stainless-* 等动态头需在高级参数覆盖中显式选择 Claude Code 请求头透传模板。",
		false,
	),
	newBuiltinCLIHeaderProfile(
		"gemini-cli",
		"Gemini CLI",
		map[string]string{
			"User-Agent": "GeminiCLI/0.49.0/gemini-3.1-pro-preview (darwin; arm64; terminal)",
		},
		"默认使用 Gemini CLI npm latest 版本套用既有客户端 UA 格式；清单暂不可用时保留内置快照。此模板仅固定客户端身份。x-goog-api-client 等动态头需在高级参数覆盖中显式选择 Gemini CLI 请求头透传模板。",
		false,
	),
	newBuiltinCLIHeaderProfile(
		"qwen-code",
		"Qwen Code",
		map[string]string{
			"User-Agent": BuiltinQwenCodeUserAgent,
		},
		"默认使用 Qwen Code npm latest 版本套用既有客户端 UA 格式；清单暂不可用时保留内置快照。此模板仅固定客户端身份。x-stainless-* 动态头需在高级参数覆盖中显式选择 Qwen Code 请求头透传模板。",
		false,
	),
	newBuiltinCLIHeaderProfile(
		"droid",
		"Droid CLI",
		map[string]string{
			"User-Agent": BuiltinDroidCLIUserAgent,
		},
		"默认使用 Droid CLI npm latest 版本套用既有客户端 UA 格式；清单暂不可用时保留内置快照。此模板仅固定客户端身份。X-Stainless-* 动态头需在高级参数覆盖中显式选择 Droid CLI 请求头透传模板。",
		false,
	),
	{
		ID:          "agy",
		Name:        "Antigravity CLI",
		Category:    HeaderProfileCategoryAICodingCLI,
		Scope:       HeaderProfileScopeBuiltin,
		ReadOnly:    true,
		Description: "固定请求头静态快照来自 Antigravity CLI 原始请求身份；此模板仅固定客户端身份。若后续确认需要动态头，应基于真实客户端抓包在高级参数覆盖中手动配置 pass_headers。",
		Headers: map[string]string{
			"User-Agent": BuiltinAgyUserAgent,
		},
	},
	{
		ID:       "postman-runtime",
		Name:     "Postman Runtime",
		Category: HeaderProfileCategoryAPISDK,
		Scope:    HeaderProfileScopeBuiltin,
		ReadOnly: true,
		Headers: map[string]string{
			"Accept":        "*/*",
			"Cache-Control": "no-cache",
			"Postman-Token": "00000000-0000-0000-0000-000000000000",
			"User-Agent":    "PostmanRuntime/7.54.0",
		},
	},
}

func newBuiltinCodexCLIHeaderProfile() HeaderProfile {
	return HeaderProfile{
		ID:                  "codex-cli",
		Name:                "Codex CLI",
		Category:            HeaderProfileCategoryAICodingCLI,
		Scope:               HeaderProfileScopeBuiltin,
		ReadOnly:            true,
		Description:         "默认使用 Codex CLI npm latest 版本套用交互式 TUI 请求头生成逻辑；清单暂不可用时保留内置快照。模板只固定客户端身份，并自动预设从真实 Codex 请求透传会话、窗口、turn metadata 与 sticky routing 动态请求头的 pass_headers。",
		PassthroughRequired: true,
		Headers: map[string]string{
			"User-Agent": BuiltinCodexCLIUserAgent,
			"Originator": BuiltinCodexCLIOriginator,
		},
		VersionMeta: newBuiltinNpmHeaderProfileVersionMeta("codex-cli"),
	}
}

func newBuiltinCodexDesktopHeaderProfile() HeaderProfile {
	return HeaderProfile{
		ID:                  "codex-desktop",
		Name:                "Codex Desktop",
		Category:            HeaderProfileCategoryAICodingCLI,
		Scope:               HeaderProfileScopeBuiltin,
		ReadOnly:            true,
		Description:         "固定请求头静态快照来自本机 Codex Desktop 原始请求抓包；UA 前缀 0.142.4 是内置 Codex core/app-server 客户端版本，括号尾部 26.623.70822 是 Codex Desktop App 版本。此模板仅固定 Codex App 客户端身份，不能与 codex-tui 混用，并自动预设从真实 Codex 请求透传会话、窗口、turn metadata 与 sticky routing 动态请求头的 pass_headers。",
		PassthroughRequired: true,
		Headers: map[string]string{
			"User-Agent": BuiltinCodexDesktopUserAgent,
			"Originator": BuiltinCodexDesktopOriginator,
		},
	}
}

func newBuiltinCLIHeaderProfile(id string, name string, headers map[string]string, description string, passthroughRequired bool) HeaderProfile {
	return HeaderProfile{
		ID:                  id,
		Name:                name,
		Category:            HeaderProfileCategoryAICodingCLI,
		Scope:               HeaderProfileScopeBuiltin,
		ReadOnly:            true,
		Description:         description,
		PassthroughRequired: passthroughRequired,
		Headers:             headers,
		VersionMeta:         newBuiltinNpmHeaderProfileVersionMeta(id),
	}
}

func newBuiltinNpmHeaderProfileVersionMeta(baseProfileID string) *HeaderProfileVersionMeta {
	packageName := builtinAICodingCLIPackageNames[strings.TrimSpace(baseProfileID)]
	if packageName == "" {
		return nil
	}
	return &HeaderProfileVersionMeta{
		BaseProfileID: strings.TrimSpace(baseProfileID),
		PackageName:   packageName,
		Source:        "npm",
		Version:       HeaderProfileLatestVersion,
		Platform:      HeaderProfilePlatformMacOSArm64,
	}
}

func ResolveHeaderProfile(profileID string, profiles []HeaderProfile) (HeaderProfile, bool) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return HeaderProfile{}, false
	}
	for _, profile := range profiles {
		if strings.TrimSpace(profile.ID) == profileID {
			return profile, true
		}
	}
	for _, profile := range BuiltinHeaderProfiles {
		if profile.ID == profileID {
			return profile, true
		}
	}
	if baseProfileID, version, ok := strings.Cut(profileID, "@"); ok {
		normalizedBaseProfileID := strings.TrimSpace(baseProfileID)
		for _, profile := range BuiltinHeaderProfiles {
			if profile.ID != normalizedBaseProfileID {
				continue
			}
			meta := newBuiltinNpmHeaderProfileVersionMeta(profile.ID)
			normalizedVersion := normalizeHeaderProfileVersionValue(version, true)
			if meta == nil || normalizedVersion == "" {
				return HeaderProfile{}, false
			}
			profile.ID = normalizedBaseProfileID + "@" + normalizedVersion
			profile.Name = strings.TrimSpace(profile.Name + " " + normalizedVersion)
			profile.VersionMeta = meta
			profile.VersionMeta.Version = normalizedVersion
			profile.VersionMeta.Platform = normalizeHeaderProfilePlatform(profile.VersionMeta.Platform)
			if normalizedVersion != HeaderProfileLatestVersion {
				if userAgent := buildAICodingCLIUserAgent(normalizedBaseProfileID, normalizedVersion, profile.VersionMeta.Platform); userAgent != "" {
					normalizedHeaders, err := copyHeaderProfileHeaders(profile.Headers)
					if err != nil {
						return HeaderProfile{}, false
					}
					profile.Headers = normalizedHeaders
					profile.Headers["User-Agent"] = userAgent
				}
			}
			return profile, true
		}
	}
	return HeaderProfile{}, false
}

func ResolveHeaderProfileStrategyHeaders(strategy *HeaderProfileStrategy, requestIndex int) (map[string]string, string, error) {
	if strategy == nil || !strategy.Enabled {
		return nil, "", nil
	}
	profileID, err := selectHeaderProfileID(strategy, requestIndex)
	if err != nil {
		return nil, "", err
	}
	profile, exists := ResolveHeaderProfile(profileID, strategy.Profiles)
	if !exists {
		return nil, "", fmt.Errorf("header_profile_strategy selected profile not found: %s", profileID)
	}
	if len(profile.Headers) == 0 {
		return nil, "", fmt.Errorf("header_profile_strategy selected profile has empty headers: %s", profileID)
	}
	headers, err := copyHeaderProfileHeaders(profile.Headers)
	if err != nil {
		return nil, "", fmt.Errorf("header_profile_strategy selected profile headers invalid: %w", err)
	}
	resolveLatestHeaderProfileHeaders(profile, headers)
	return headers, profile.ID, nil
}

func selectHeaderProfileID(strategy *HeaderProfileStrategy, requestIndex int) (string, error) {
	selectedIDs := normalizeHeaderProfileIDs(strategy.SelectedProfileIDs)
	switch strategy.Mode {
	case "", HeaderProfileModeFixed:
		if len(selectedIDs) != 1 {
			return "", fmt.Errorf("header_profile_strategy mode=fixed requires exactly 1 selected_profile_ids")
		}
		return selectedIDs[0], nil
	case HeaderProfileModeRoundRobin:
		if len(selectedIDs) == 0 {
			return "", fmt.Errorf("header_profile_strategy mode=round_robin requires selected_profile_ids")
		}
		if requestIndex < 0 {
			requestIndex = 0
		}
		return selectedIDs[requestIndex%len(selectedIDs)], nil
	case HeaderProfileModeRandom:
		if len(selectedIDs) == 0 {
			return "", fmt.Errorf("header_profile_strategy mode=random requires selected_profile_ids")
		}
		return selectedIDs[rand.Intn(len(selectedIDs))], nil
	default:
		return "", fmt.Errorf("header_profile_strategy mode invalid: %s", strategy.Mode)
	}
}

func normalizeHeaderProfileIDs(profileIDs []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(profileIDs))
	for _, profileID := range profileIDs {
		trimmed := strings.TrimSpace(profileID)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

// NormalizeHeaderProfileHeaders validates and canonicalizes a Header Profile's
// concrete HTTP header map before it is persisted or applied at runtime.
func NormalizeHeaderProfileHeaders(headers map[string]string) (map[string]string, error) {
	if len(headers) == 0 {
		return map[string]string{}, nil
	}

	normalized := make(map[string]string, len(headers))
	seen := make(map[string]string, len(headers))
	for key, value := range headers {
		trimmedKey := strings.TrimSpace(key)
		if trimmedKey == "" {
			return nil, fmt.Errorf("请求头名称不能为空")
		}
		if !IsValidHeaderFieldName(trimmedKey) {
			return nil, fmt.Errorf("请求头名称不合法: %s", key)
		}
		value = strings.TrimSpace(value)
		if value == "" {
			return nil, fmt.Errorf("请求头值不能为空: %s", trimmedKey)
		}
		for _, ch := range value {
			if ch < 0x20 || ch == 0x7f {
				return nil, fmt.Errorf("请求头值包含控制字符: %s", trimmedKey)
			}
		}
		canonicalKey := textproto.CanonicalMIMEHeaderKey(trimmedKey)
		lookupKey := strings.ToLower(canonicalKey)
		if previousKey, exists := seen[lookupKey]; exists {
			return nil, fmt.Errorf("请求头名称重复（大小写不敏感）: %s / %s", previousKey, trimmedKey)
		}
		seen[lookupKey] = trimmedKey
		normalized[canonicalKey] = value
	}
	return normalized, nil
}

// IsValidHeaderFieldName reports whether name is a valid HTTP field-name.
func IsValidHeaderFieldName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		switch ch := name[i]; {
		case ch >= 'a' && ch <= 'z':
		case ch >= 'A' && ch <= 'Z':
		case ch >= '0' && ch <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", rune(ch)):
		default:
			return false
		}
	}
	return true
}

func copyHeaderProfileHeaders(headers map[string]string) (map[string]string, error) {
	return NormalizeHeaderProfileHeaders(headers)
}
