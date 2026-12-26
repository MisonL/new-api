# Header Profile Strategy Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将渠道编辑中的 `UA 策略 + 请求头模板` 重构为统一的 `Header Profile` 体系，让渠道仅选择完整请求头 Profile 并按固定 / 轮询 / 随机模式应用。

**Architecture:** 后端新增“用户级 Header Profile 资产 + 渠道级策略引用”两层模型。用户级 Profile 存在 `users.setting` 中，渠道级策略引用存于 `channels.setting` 中；前端将现有 `header_override` 零散编辑区替换为 `Header Profile 策略 + Profile 资源区 + Profile 编辑弹窗` 三部分。保留旧 `header_override` 兼容读取，但新交互以 Profile 引用为唯一主入口。

**Tech Stack:** Go 1.25、Gin、GORM、React 18、Semi Design、Bun、项目统一 `common.Marshal` / `common.Unmarshal` / `verifyJSON`。

---

## 文件结构

- Create: `dto/header_profile.go`
  - 定义 `HeaderProfile`、`HeaderProfileStrategy`、校验辅助类型。
- Modify: `dto/user_settings.go`
  - 为 `UserSetting` 增加 `HeaderProfiles` 字段。
- Modify: `dto/channel_settings.go`
  - 为 `ChannelOtherSettings` 增加 `HeaderProfileStrategy` 字段。
- Modify: `model/user.go`
  - 复用现有 `GetSetting` / `SetSetting`，确保新字段编解码稳定。
- Modify: `model/channel.go`
  - 复用现有 `GetOtherSettings` / `SetOtherSettings`，确保新字段编解码稳定。
- Create: `controller/user_header_profile.go`
  - 提供当前用户的 Header Profile 列表 / 新增 / 更新 / 删除接口。
- Modify: `router/api-router.go`
  - 为 `/api/user/header_profiles` 增加路由。
- Create: `controller/user_header_profile_test.go`
  - 覆盖用户级 Header Profile CRUD 与校验。
- Modify: `web/src/components/table/channels/modals/EditChannelModal.jsx`
  - 移除现有零散 UA / header template 入口，接入统一 Header Profile 策略区域。
- Create: `web/src/components/table/channels/modals/HeaderProfileStrategySection.jsx`
  - 渠道编辑页中的策略主区域。
- Create: `web/src/components/table/channels/modals/HeaderProfileLibrary.jsx`
  - 预置 / 我的 Profile 资源区。
- Create: `web/src/components/table/channels/modals/HeaderProfileEditorModal.jsx`
  - 新建 / 编辑自定义 Profile 弹窗。
- Create: `web/src/components/table/channels/modals/headerProfile.constants.js`
  - 内置浏览器 / CLI / SDK 预置 Profile 注册表。
- Create: `web/src/components/table/channels/modals/headerProfile.helpers.js`
  - 选择模式、预览、排序、JSON 校验、迁移包装等工具函数。
- Create: `web/src/components/table/channels/modals/headerProfile.helpers.test.js`
  - 前端 helper 行为测试。
- Modify: `web/src/i18n/zh.json`
  - 增加 `Header Profile` 中文文案。
- Modify: `web/src/i18n/en.json`
  - 增加 `Header Profile` 英文文案。
- Modify: `README.md`
  - 补充 Header Profile 的使用与迁移说明。
- Modify: `AGENTS.md`
  - 记录“Header Profile 统一管理完整请求头”的长期规则。

## Task 1: 定义后端数据结构与校验辅助

**Files:**
- Create: `dto/header_profile.go`
- Modify: `dto/user_settings.go`
- Modify: `dto/channel_settings.go`
- Test: `controller/user_header_profile_test.go`

- [ ] **Step 1: 写 failing test，锁定数据编解码目标**

在 `controller/user_header_profile_test.go` 先写两个序列化测试：

```go
func TestUserSettingHeaderProfilesRoundTrip(t *testing.T) {
	user := &model.User{}
	user.SetSetting(dto.UserSetting{
		HeaderProfiles: []dto.HeaderProfile{
			{
				ID:       "custom-codex",
				Name:     "Codex CLI Custom",
				Category: dto.HeaderProfileCategoryCustom,
				Scope:    dto.HeaderProfileScopeUser,
				Headers: map[string]string{
					"User-Agent": "Codex CLI/1.0",
					"X-App":      "codex-cli",
				},
			},
		},
	})

	got := user.GetSetting()
	require.Len(t, got.HeaderProfiles, 1)
	require.Equal(t, "custom-codex", got.HeaderProfiles[0].ID)
	require.Equal(t, "Codex CLI/1.0", got.HeaderProfiles[0].Headers["User-Agent"])
}

func TestChannelOtherSettingsHeaderProfileStrategyRoundTrip(t *testing.T) {
	channel := &model.Channel{}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		HeaderProfileStrategy: dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeRoundRobin,
			SelectedProfileIDs: []string{"chrome-macos", "codex-cli"},
		},
	})

	got := channel.GetOtherSettings()
	require.True(t, got.HeaderProfileStrategy.Enabled)
	require.Equal(t, dto.HeaderProfileModeRoundRobin, got.HeaderProfileStrategy.Mode)
	require.Equal(t, []string{"chrome-macos", "codex-cli"}, got.HeaderProfileStrategy.SelectedProfileIDs)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run:

```bash
go test ./controller -run 'TestUserSettingHeaderProfilesRoundTrip|TestChannelOtherSettingsHeaderProfileStrategyRoundTrip' -count=1
```

Expected:

- FAIL，提示 `HeaderProfiles` / `HeaderProfileStrategy` / 相关类型不存在。

- [ ] **Step 3: 定义 DTO 与常量**

在 `dto/header_profile.go` 中新增：

```go
package dto

type HeaderProfileScope string
type HeaderProfileCategory string
type HeaderProfileMode string

const (
	HeaderProfileScopeBuiltin HeaderProfileScope = "builtin"
	HeaderProfileScopeUser    HeaderProfileScope = "user"

	HeaderProfileCategoryBrowser     HeaderProfileCategory = "browser"
	HeaderProfileCategoryAICodingCLI HeaderProfileCategory = "ai_coding_cli"
	HeaderProfileCategoryAPISDK      HeaderProfileCategory = "api_sdk"
	HeaderProfileCategoryCustom      HeaderProfileCategory = "custom"

	HeaderProfileModeFixed      HeaderProfileMode = "fixed"
	HeaderProfileModeRoundRobin HeaderProfileMode = "round_robin"
	HeaderProfileModeRandom     HeaderProfileMode = "random"
)

type HeaderProfile struct {
	ID          string                `json:"id,omitempty"`
	Name        string                `json:"name,omitempty"`
	Category    HeaderProfileCategory `json:"category,omitempty"`
	Scope       HeaderProfileScope    `json:"scope,omitempty"`
	Description string                `json:"description,omitempty"`
	ReadOnly    bool                  `json:"readonly,omitempty"`
	Headers     map[string]string     `json:"headers,omitempty"`
}

type HeaderProfileStrategy struct {
	Enabled            bool              `json:"enabled,omitempty"`
	Mode               HeaderProfileMode `json:"mode,omitempty"`
	SelectedProfileIDs []string          `json:"selected_profile_ids,omitempty"`
}
```

同时修改：

`dto/user_settings.go`

```go
HeaderProfiles []HeaderProfile `json:"header_profiles,omitempty"`
```

`dto/channel_settings.go`

```go
type ChannelOtherSettings struct {
	HeaderProfileStrategy HeaderProfileStrategy `json:"header_profile_strategy,omitempty"`
}
```

- [ ] **Step 4: 运行测试确认通过**

Run:

```bash
go test ./controller -run 'TestUserSettingHeaderProfilesRoundTrip|TestChannelOtherSettingsHeaderProfileStrategyRoundTrip' -count=1
```

Expected:

- PASS。

- [ ] **Step 5: Commit**

```bash
git add dto/header_profile.go dto/user_settings.go dto/channel_settings.go controller/user_header_profile_test.go
git commit -m "feat: add header profile dto types"
```

## Task 2: 增加用户级 Header Profile CRUD API

**Files:**
- Create: `controller/user_header_profile.go`
- Modify: `router/api-router.go`
- Test: `controller/user_header_profile_test.go`

- [ ] **Step 1: 写 failing test，锁定 CRUD 行为**

在 `controller/user_header_profile_test.go` 增加：

```go
func TestListUserHeaderProfilesReturnsCurrentUsersProfiles(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)

	user := &model.User{
		Username:    "profile-owner",
		Password:    "password123",
		DisplayName: "profile-owner",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{
		HeaderProfiles: []dto.HeaderProfile{
			{
				ID:       "hp_codex",
				Name:     "Codex CLI",
				Category: dto.HeaderProfileCategoryAICodingCLI,
				Scope:    dto.HeaderProfileScopeUser,
				Headers: map[string]string{
					"User-Agent": "Codex CLI/1.0",
				},
			},
		},
	})
	require.NoError(t, model.DB.Create(user).Error)

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/user/header_profiles", nil, user.Id)
	ListUserHeaderProfiles(ctx)

	response := decodeAPIResponse(t, recorder)
	require.True(t, response.Success)
	var profiles []dto.HeaderProfile
	require.NoError(t, common.Unmarshal(response.Data, &profiles))
	require.Len(t, profiles, 1)
	require.Equal(t, "hp_codex", profiles[0].ID)
}

func TestCreateUserHeaderProfileRejectsInvalidHeaders(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)

	user := &model.User{
		Username:    "profile-create",
		Password:    "password123",
		DisplayName: "profile-create",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	require.NoError(t, model.DB.Create(user).Error)

	ctx, recorder := newAuthenticatedContext(t, http.MethodPost, "/api/user/header_profiles", map[string]any{
		"name":    "Broken Profile",
		"headers": []string{"bad"},
	}, user.Id)
	CreateUserHeaderProfile(ctx)

	response := decodeAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "Header JSON")
}

func TestUpdateUserHeaderProfileRejectsDuplicateName(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)

	user := &model.User{
		Username:    "profile-update",
		Password:    "password123",
		DisplayName: "profile-update",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{
		HeaderProfiles: []dto.HeaderProfile{
			{ID: "hp_chrome", Name: "Chrome macOS", Category: dto.HeaderProfileCategoryBrowser, Scope: dto.HeaderProfileScopeUser, Headers: map[string]string{"User-Agent": "Mozilla/5.0"}},
			{ID: "hp_codex", Name: "Codex CLI", Category: dto.HeaderProfileCategoryAICodingCLI, Scope: dto.HeaderProfileScopeUser, Headers: map[string]string{"User-Agent": "Codex CLI/1.0"}},
		},
	})
	require.NoError(t, model.DB.Create(user).Error)

	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/user/header_profiles/hp_codex", map[string]any{
		"name":    "Chrome macOS",
		"headers": map[string]string{"User-Agent": "Codex CLI/1.0"},
	}, user.Id)
	ctx.Params = gin.Params{{Key: "id", Value: "hp_codex"}}
	UpdateUserHeaderProfile(ctx)

	response := decodeAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "名称已存在")
}

func TestDeleteUserHeaderProfileRemovesProfileFromSetting(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)

	user := &model.User{
		Username:    "profile-delete",
		Password:    "password123",
		DisplayName: "profile-delete",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{
		HeaderProfiles: []dto.HeaderProfile{
			{ID: "hp_delete_me", Name: "Delete Me", Category: dto.HeaderProfileCategoryCustom, Scope: dto.HeaderProfileScopeUser, Headers: map[string]string{"User-Agent": "Delete/1.0"}},
		},
	})
	require.NoError(t, model.DB.Create(user).Error)

	ctx, recorder := newAuthenticatedContext(t, http.MethodDelete, "/api/user/header_profiles/hp_delete_me", nil, user.Id)
	ctx.Params = gin.Params{{Key: "id", Value: "hp_delete_me"}}
	DeleteUserHeaderProfile(ctx)

	response := decodeAPIResponse(t, recorder)
	require.True(t, response.Success)

	reloaded, err := model.GetUserById(user.Id, false)
	require.NoError(t, err)
	require.Empty(t, reloaded.GetSetting().HeaderProfiles)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run:

```bash
go test ./controller -run 'TestListUserHeaderProfilesReturnsCurrentUsersProfiles|TestCreateUserHeaderProfileRejectsInvalidHeaders|TestUpdateUserHeaderProfileRejectsDuplicateName|TestDeleteUserHeaderProfileRemovesProfileFromSetting' -count=1
```

Expected:

- FAIL，接口和路由尚不存在。

- [ ] **Step 3: 实现 handler 与请求结构**

在 `controller/user_header_profile.go` 中实现最小闭环：

```go
type UpsertUserHeaderProfileRequest struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Category    string            `json:"category"`
	Description string            `json:"description"`
	Headers     map[string]string `json:"headers"`
}

func ListUserHeaderProfiles(c *gin.Context) {}
func CreateUserHeaderProfile(c *gin.Context) {}
func UpdateUserHeaderProfile(c *gin.Context) {}
func DeleteUserHeaderProfile(c *gin.Context) {}
```

实现要求：

- 只读写当前登录用户 `users.setting.header_profiles`
- `Name` 必填、去空白后唯一
- `Headers` 必须是非空 JSON 对象
- `ID` 使用后端生成，如 `hp_<random>`
- 删除不存在的 `id` 返回 404

- [ ] **Step 4: 注册用户路由**

在 `router/api-router.go` 的 `selfRoute` 下新增：

```go
selfRoute.GET("/header_profiles", controller.ListUserHeaderProfiles)
selfRoute.POST("/header_profiles", controller.CreateUserHeaderProfile)
selfRoute.PUT("/header_profiles/:id", controller.UpdateUserHeaderProfile)
selfRoute.DELETE("/header_profiles/:id", controller.DeleteUserHeaderProfile)
```

- [ ] **Step 5: 运行测试确认通过**

Run:

```bash
go test ./controller -run 'TestListUserHeaderProfilesReturnsCurrentUsersProfiles|TestCreateUserHeaderProfileRejectsInvalidHeaders|TestUpdateUserHeaderProfileRejectsDuplicateName|TestDeleteUserHeaderProfileRemovesProfileFromSetting' -count=1
```

Expected:

- PASS。

- [ ] **Step 6: Commit**

```bash
git add controller/user_header_profile.go controller/user_header_profile_test.go router/api-router.go
git commit -m "feat: add user header profile api"
```

## Task 3: 渠道设置接入 Header Profile 策略并保留旧字段兼容

**Files:**
- Modify: `dto/channel_settings.go`
- Modify: `model/channel.go`
- Modify: `controller/channel.go`
- Create: `controller/channel_header_profile_test.go`

- [ ] **Step 1: 写 failing test，锁定渠道策略保存行为**

在 `controller/channel_header_profile_test.go` 增加：

```go
func setupChannelHeaderProfileControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	gin.SetMode(gin.TestMode)
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)

	model.DB = db
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))
	return db
}

func TestUpdateChannelPersistsHeaderProfileStrategy(t *testing.T) {
	db := setupChannelHeaderProfileControllerTestDB(t)
	channel := &model.Channel{
		Id:     1,
		Name:   "header-profile-channel",
		Key:    "sk-test",
		Type:   constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: "gpt-4o-mini",
	}
	require.NoError(t, db.Create(channel).Error)

	payload := map[string]any{
		"id": 1,
		"name": "header-profile-channel",
		"key": "sk-test",
		"type": constant.ChannelTypeOpenAI,
		"status": common.ChannelStatusEnabled,
		"group": "default",
		"models": "gpt-4o-mini",
		"settings": map[string]any{
			"header_profile_strategy": map[string]any{
				"enabled": true,
				"mode": "round_robin",
				"selected_profile_ids": []string{"chrome-macos", "codex-cli"},
			},
		},
	}

	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/", payload, 1)
	UpdateChannel(ctx)

	response := decodeAPIResponse(t, recorder)
	require.True(t, response.Success)

	reloaded, err := model.GetChannelById(1, true)
	require.NoError(t, err)
	require.Equal(t, dto.HeaderProfileModeRoundRobin, reloaded.GetOtherSettings().HeaderProfileStrategy.Mode)
	require.Equal(t, []string{"chrome-macos", "codex-cli"}, reloaded.GetOtherSettings().HeaderProfileStrategy.SelectedProfileIDs)
}

func TestUpdateChannelRejectsFixedModeWithMultipleProfiles(t *testing.T) {
	db := setupChannelHeaderProfileControllerTestDB(t)
	channel := &model.Channel{
		Id:     1,
		Name:   "fixed-mode-channel",
		Key:    "sk-test",
		Type:   constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: "gpt-4o-mini",
	}
	require.NoError(t, db.Create(channel).Error)

	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/", map[string]any{
		"id": 1,
		"name": "fixed-mode-channel",
		"key": "sk-test",
		"type": constant.ChannelTypeOpenAI,
		"status": common.ChannelStatusEnabled,
		"group": "default",
		"models": "gpt-4o-mini",
		"settings": map[string]any{
			"header_profile_strategy": map[string]any{
				"enabled": true,
				"mode": "fixed",
				"selected_profile_ids": []string{"chrome-macos", "codex-cli"},
			},
		},
	}, 1)
	UpdateChannel(ctx)

	response := decodeAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "exactly one selected profile")
}
```

- [ ] **Step 2: 运行测试确认失败**

Run:

```bash
go test ./controller -run 'TestUpdateChannelPersistsHeaderProfileStrategy|TestUpdateChannelRejectsFixedModeWithMultipleProfiles' -count=1
```

Expected:

- FAIL，渠道更新流程尚未校验或持久化该字段。

- [ ] **Step 3: 在渠道保存链路接入策略字段**

在解析渠道表单的请求结构中补充：

```go
type ChannelOtherSettingsPayload struct {
	HeaderProfileStrategy dto.HeaderProfileStrategy `json:"header_profile_strategy"`
}
```

在保存前增加校验：

```go
func validateHeaderProfileStrategy(strategy dto.HeaderProfileStrategy) error {
	if !strategy.Enabled {
		return nil
	}
	switch strategy.Mode {
	case dto.HeaderProfileModeFixed:
		if len(strategy.SelectedProfileIDs) != 1 {
			return errors.New("fixed mode requires exactly one selected profile")
		}
	case dto.HeaderProfileModeRoundRobin, dto.HeaderProfileModeRandom:
		if len(strategy.SelectedProfileIDs) == 0 {
			return errors.New("strategy requires at least one selected profile")
		}
	default:
		return errors.New("invalid header profile strategy mode")
	}
	return nil
}
```

约束：

- 旧 `header_override` 字段继续保留数据库兼容，不在本任务中删表或删字段
- 新前端优先保存 `setting.header_profile_strategy`

- [ ] **Step 4: 运行测试确认通过**

Run:

```bash
go test ./controller -run 'TestUpdateChannelPersistsHeaderProfileStrategy|TestUpdateChannelRejectsFixedModeWithMultipleProfiles' -count=1
```

Expected:

- PASS。

- [ ] **Step 5: Commit**

```bash
git add dto/channel_settings.go model/channel.go controller/channel.go controller/channel_header_profile_test.go
git commit -m "feat: persist channel header profile strategy"
```

## Task 4: 提取前端 Header Profile 注册表与 helper

**Files:**
- Create: `web/src/components/table/channels/modals/headerProfile.constants.js`
- Create: `web/src/components/table/channels/modals/headerProfile.helpers.js`
- Create: `web/src/components/table/channels/modals/headerProfile.helpers.test.js`

- [ ] **Step 1: 写 failing test，锁定 helper 行为**

在 `web/src/components/table/channels/modals/headerProfile.helpers.test.js` 写：

```js
import {
  toggleSelectedProfile,
  normalizeHeaderProfileStrategy,
  validateHeaderProfileDraft,
} from './headerProfile.helpers';

test('fixed mode keeps exactly one selected profile', () => {
  expect(
    toggleSelectedProfile({
      mode: 'fixed',
      selectedIds: ['chrome-macos'],
      profileId: 'codex-cli',
    }),
  ).toEqual(['codex-cli']);
});

test('round robin mode toggles multiple profile ids', () => {
  expect(
    toggleSelectedProfile({
      mode: 'round_robin',
      selectedIds: ['chrome-macos'],
      profileId: 'codex-cli',
    }),
  ).toEqual(['chrome-macos', 'codex-cli']);
});

test('validateHeaderProfileDraft rejects empty name and invalid headers', () => {
  expect(validateHeaderProfileDraft({ name: '', headersText: '{}' }).ok).toBe(false);
  expect(validateHeaderProfileDraft({ name: 'x', headersText: '{' }).ok).toBe(false);
});
```

- [ ] **Step 2: 运行测试确认失败**

Run:

```bash
bun test web/src/components/table/channels/modals/headerProfile.helpers.test.js
```

Expected:

- FAIL，helper 文件不存在。

- [ ] **Step 3: 提取预置注册表**

在 `headerProfile.constants.js` 中定义：

```js
export const BUILTIN_HEADER_PROFILE_GROUPS = [
  { key: 'browser', label: '浏览器' },
  { key: 'ai_coding_cli', label: 'AI Coding CLI' },
  { key: 'api_sdk', label: 'API SDK / 调试工具' },
];

export const BUILTIN_HEADER_PROFILES = [
  {
    id: 'chrome-macos',
    name: 'Chrome macOS',
    category: 'browser',
    scope: 'builtin',
    readonly: true,
    headers: {
      'User-Agent': 'Mozilla/5.0 ...',
    },
  },
  {
    id: 'codex-cli',
    name: 'Codex CLI',
    category: 'ai_coding_cli',
    scope: 'builtin',
    readonly: true,
    headers: {
      'User-Agent': 'Codex CLI/1.0',
      'X-App': 'codex-cli',
    },
  },
];
```

- [ ] **Step 4: 实现 helper**

在 `headerProfile.helpers.js` 中实现：

```js
export function normalizeHeaderProfileStrategy(raw = {}) {
  return {
    enabled: raw.enabled === true,
    mode: ['fixed', 'round_robin', 'random'].includes(raw.mode)
      ? raw.mode
      : 'fixed',
    selected_profile_ids: Array.isArray(raw.selected_profile_ids)
      ? raw.selected_profile_ids.filter(Boolean)
      : [],
  };
}

export function toggleSelectedProfile({ mode, selectedIds, profileId }) {
  const current = Array.isArray(selectedIds) ? [...selectedIds] : [];
  if (mode === 'fixed') {
    return [profileId];
  }
  return current.includes(profileId)
    ? current.filter((id) => id !== profileId)
    : [...current, profileId];
}

export function buildSelectedProfileItems({ profilesById, selectedIds, mode }) {
  const ids = Array.isArray(selectedIds) ? selectedIds : [];
  return ids
    .map((id, index) => {
      const profile = profilesById[id];
      if (!profile) return null;
      return {
        id,
        name: profile.name,
        category: profile.category,
        orderLabel: mode === 'round_robin' ? String(index + 1) : '',
        previewText: JSON.stringify(profile.headers || {}, null, 2),
      };
    })
    .filter(Boolean);
}

export function createLegacyHeaderProfileDraft(headerOverrideText) {
  if (!verifyJSON(headerOverrideText || '')) {
    return null;
  }
  const parsed = JSON.parse(headerOverrideText);
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return null;
  }
  return {
    id: 'legacy-import',
    name: 'Legacy Header Override',
    category: 'custom',
    scope: 'user',
    readonly: false,
    headers: parsed,
  };
}

export function validateHeaderProfileDraft({ name, headersText }) {
  const trimmedName = String(name || '').trim();
  if (!trimmedName) return { ok: false, message: '名称不能为空' };
  if (!verifyJSON(headersText || '')) {
    return { ok: false, message: 'Header JSON 格式不正确' };
  }
  const parsed = JSON.parse(headersText);
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { ok: false, message: 'Header JSON 必须是对象' };
  }
  if (Object.keys(parsed).length === 0) {
    return { ok: false, message: 'Header JSON 不能为空' };
  }
  return { ok: true, value: { name: trimmedName, headers: parsed } };
}
```

- [ ] **Step 5: 运行测试确认通过**

Run:

```bash
bun test web/src/components/table/channels/modals/headerProfile.helpers.test.js
```

Expected:

- PASS。

- [ ] **Step 6: Commit**

```bash
git add web/src/components/table/channels/modals/headerProfile.constants.js web/src/components/table/channels/modals/headerProfile.helpers.js web/src/components/table/channels/modals/headerProfile.helpers.test.js
git commit -m "feat: add header profile frontend helpers"
```

## Task 5: 实现 Header Profile UI 组件并替换渠道编辑旧入口

**Files:**
- Create: `web/src/components/table/channels/modals/HeaderProfileStrategySection.jsx`
- Create: `web/src/components/table/channels/modals/HeaderProfileLibrary.jsx`
- Create: `web/src/components/table/channels/modals/HeaderProfileEditorModal.jsx`
- Modify: `web/src/components/table/channels/modals/EditChannelModal.jsx`
- Modify: `web/src/i18n/zh.json`
- Modify: `web/src/i18n/en.json`

- [ ] **Step 1: 写 failing helper 测试，锁定 UI 所依赖的展示模型**

在 `web/src/components/table/channels/modals/headerProfile.helpers.test.js` 继续增加：

```js
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildSelectedProfileItems,
  createLegacyHeaderProfileDraft,
} from './headerProfile.helpers';

test('buildSelectedProfileItems only exposes profile names in selected list view model', () => {
  const items = buildSelectedProfileItems({
    mode: 'round_robin',
    selectedIds: ['chrome-macos'],
    profilesById: {
      'chrome-macos': {
        id: 'chrome-macos',
        name: 'Chrome macOS',
        category: 'browser',
        headers: { 'User-Agent': 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)' },
      },
    },
  });

  assert.deepEqual(items.map((item) => item.name), ['Chrome macOS']);
  assert.equal(items[0].orderLabel, '1');
  assert.match(items[0].previewText, /Mozilla\/5\.0/);
});

test('createLegacyHeaderProfileDraft wraps legacy header_override into importable draft', () => {
  const draft = createLegacyHeaderProfileDraft('{\"User-Agent\":\"Codex CLI/1.0\",\"X-App\":\"codex-cli\"}');
  assert.equal(draft.name, 'Legacy Header Override');
  assert.equal(draft.headers['X-App'], 'codex-cli');
});
```

- [ ] **Step 2: 运行测试确认失败**

Run:

```bash
cd web && bun test src/components/table/channels/modals/headerProfile.helpers.test.js
```

Expected:

- FAIL，`buildSelectedProfileItems` 或 `createLegacyHeaderProfileDraft` 尚不存在。

- [ ] **Step 3: 实现策略主区域**

在 `HeaderProfileStrategySection.jsx` 中实现：

```jsx
<Form.Switch field="header_profile_strategy.enabled" label={t('启用 Header Profile 策略')} />
<Select field="header_profile_strategy.mode" optionList={[
  { label: t('固定'), value: 'fixed' },
  { label: t('轮询'), value: 'round_robin' },
  { label: t('随机'), value: 'random' },
]} />
<SelectedProfileList
  mode={strategy.mode}
  items={selectedProfiles}
  onRemove={handleRemove}
  onReorder={handleReorder}
/>
```

要求：

- 已选项只显示名称
- hover 才显示预览与移除
- `fixed` 模式只保留单选

- [ ] **Step 4: 实现资源区与编辑弹窗**

在 `HeaderProfileLibrary.jsx` 中分组渲染：

```jsx
<ProfileGroup title={t('预置 Profile')} groups={builtinGroups} />
<ProfileGroup title={t('我的 Profile')} groups={userGroups} />
<Button onClick={onCreate}>{t('新建 Profile')}</Button>
```

在 `HeaderProfileEditorModal.jsx` 中实现：

```jsx
<Form.Input field="name" label={t('名称')} />
<Select field="category" optionList={[{ label: t('自定义'), value: 'custom' }]} />
<TextArea field="headers_text" label={t('Header JSON')} autosize={{ minRows: 8 }} />
<Banner type={draftError ? 'danger' : 'info'} description={draftError || t('仅保存合法 JSON 对象')} />
<pre>{previewText}</pre>
```

要求：

- JSON 非法时禁用保存按钮
- 名称重复时就地报错
- 预览区展示格式化 JSON
- 若检测到旧 `header_override`，允许通过“导入为 Profile”按钮把旧值带入编辑弹窗，默认名称为 `Legacy Header Override`

- [ ] **Step 5: 在渠道编辑页替换旧入口**

在 `EditChannelModal.jsx` 中：

- 移除截图对应的 `UA 策略` 与 `请求头模板` 旧块
- 引入：

```jsx
<HeaderProfileStrategySection
  strategy={inputs.settings?.header_profile_strategy}
  builtinProfiles={BUILTIN_HEADER_PROFILES}
  userProfiles={userHeaderProfiles}
  onStrategyChange={handleHeaderProfileStrategyChange}
  onCreateProfile={() => setHeaderProfileEditorVisible(true)}
/>
```

并保留兼容：

- 若存在旧 `header_override` 且 `header_profile_strategy.selected_profile_ids` 为空：
  - 显示迁移提示 Banner
  - 提供“导入为 Profile”动作，打开 `HeaderProfileEditorModal` 并预填 legacy headers
  - 不自动写库，不静默生成 profile，不保留第二套可编辑区

- [ ] **Step 6: 运行前端验证**

Run:

```bash
cd web && bun test src/components/table/channels/modals/headerProfile.helpers.test.js
cd web && bun run build
```

Expected:

- 测试 PASS
- 构建 PASS

- [ ] **Step 7: Commit**

```bash
git add web/src/components/table/channels/modals/HeaderProfileStrategySection.jsx web/src/components/table/channels/modals/HeaderProfileLibrary.jsx web/src/components/table/channels/modals/HeaderProfileEditorModal.jsx web/src/components/table/channels/modals/EditChannelModal.jsx web/src/i18n/zh.json web/src/i18n/en.json
git commit -m "feat: add header profile strategy ui"
```

## Task 6: 文档、迁移说明与全链路验证

**Files:**
- Modify: `README.md`
- Modify: `AGENTS.md`
- Create: `docs/reviews/CR-HEADER-PROFILE-STRATEGY-2026-04-21.md`

- [ ] **Step 1: 更新长期规则文档**

在 `AGENTS.md` 增加一条：

```md
### Header Profile 统一规则

- 渠道请求头必须以完整 Header Profile 为主对象管理
- `User-Agent` 只是 Header Profile 的一个字段
- 不再为 `User-Agent` 维护独立策略系统
```

- [ ] **Step 2: 补充使用说明**

在 `README.md` 的渠道配置说明中补充：

```md
- Header Profile 是用户级资产，渠道只保存策略引用，不再维护独立的 User-Agent 策略与请求头模板两套状态
- 固定模式必须选择 1 个 Profile；轮询和随机模式可选择多个 Profile
- 旧 `header_override` 需通过“导入为 Profile”迁移，不做静默写库迁移
```

- [ ] **Step 3: 写回归审查记录**

创建 `docs/reviews/CR-HEADER-PROFILE-STRATEGY-2026-04-21.md`，记录：

- 执行命令
- 构建结果
- 前端视觉检查点
- 固定 / 轮询 / 随机三种模式验证结果
- 自定义 Profile 新建 / 编辑 / 删除验证结果

- [ ] **Step 4: 运行全链路验证**

Run:

```bash
go test ./controller -run 'TestListUserHeaderProfilesReturnsCurrentUsersProfiles|TestCreateUserHeaderProfileRejectsInvalidHeaders|TestUpdateUserHeaderProfileRejectsDuplicateName|TestDeleteUserHeaderProfileRemovesProfileFromSetting|TestUpdateChannelPersistsHeaderProfileStrategy|TestUpdateChannelRejectsFixedModeWithMultipleProfiles' -count=1

cd web && bun test src/components/table/channels/modals/headerProfile.helpers.test.js

cd web && bun run build
```

Expected:

- Go 定向测试 PASS
- 前端测试 PASS
- 构建 PASS

- [ ] **Step 5: 手工视觉与交互复核**

检查项：

- 固定模式选第二个 Profile 时直接替换
- 轮询模式可多选并拖拽排序
- 随机模式显示候选池数量
- 已选 Profile 仅显示名称，不显示完整 UA
- hover 预览能看到完整 Header JSON
- 自定义 Profile 弹窗在非法 JSON 时禁用保存
- 名称重复时有就地报错
- 亮色 / 暗色 / 窄宽度布局都无明显错位

- [ ] **Step 6: Commit**

```bash
git add .env.example AGENTS.md docs/reviews/CR-HEADER-PROFILE-STRATEGY-2026-04-21.md
git commit -m "docs: document header profile strategy rollout"
```
