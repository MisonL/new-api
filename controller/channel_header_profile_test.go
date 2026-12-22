package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type channelAPIResponse struct {
	Success                 bool   `json:"success"`
	Message                 string `json:"message"`
	PassthroughHeadersAdded int    `json:"passthrough_headers_added"`
}

type channelPriorityBatchResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    int    `json:"data"`
}

func setupChannelControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	previousUsingSQLite := common.UsingSQLite
	previousUsingMySQL := common.UsingMySQL
	previousUsingPostgreSQL := common.UsingPostgreSQL
	previousRedisEnabled := common.RedisEnabled
	previousMemoryCacheEnabled := common.MemoryCacheEnabled
	previousDB := model.DB
	previousLogDB := model.LOG_DB

	gin.SetMode(gin.TestMode)
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)

	model.DB = db
	model.LOG_DB = db

	// QuotaRefundRecord 是计费会话的预留账本：Settle/Refund 会读写它，所有
	// 走真实结算路径的控制器测试都需要这张表。
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.User{}, &model.QuotaRefundRecord{}))

	t.Cleanup(func() {
		// 退款在 gopool 上异步执行且使用进程级 model.DB/LOG_DB；必须等它
		// 排空后再还原句柄，否则迟到的退款会把错误日志写进下一个测试的库。
		// 还原放在 t.Errorf 而非 require 之后：等待失败时全局状态仍必须
		// 复位，否则失败会扩散成整包串场。
		drained := service.WaitPendingRefunds(10 * time.Second)

		common.UsingSQLite = previousUsingSQLite
		common.UsingMySQL = previousUsingMySQL
		common.UsingPostgreSQL = previousUsingPostgreSQL
		common.RedisEnabled = previousRedisEnabled
		common.MemoryCacheEnabled = previousMemoryCacheEnabled
		model.DB = previousDB
		model.LOG_DB = previousLogDB

		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
		if !drained {
			t.Errorf("已调度的退款未在测试结束前完成")
		}
	})

	return db
}

func newChannelControllerContext(t *testing.T, method string, target string, body any) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()

	payload, err := common.Marshal(body)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, target, bytes.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("role", common.RoleRootUser)
	return ctx, recorder
}

func decodeChannelAPIResponse(t *testing.T, recorder *httptest.ResponseRecorder) channelAPIResponse {
	t.Helper()

	var response channelAPIResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func decodeChannelPriorityBatchResponse(t *testing.T, recorder *httptest.ResponseRecorder) channelPriorityBatchResponse {
	t.Helper()

	var response channelPriorityBatchResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func marshalChannelOtherSettingsForTest(t *testing.T, settings dto.ChannelOtherSettings) string {
	t.Helper()

	raw, err := common.Marshal(settings)
	require.NoError(t, err)
	return string(raw)
}

func seedChannelForHeaderProfileTest(t *testing.T) *model.Channel {
	t.Helper()

	channel := &model.Channel{
		Type:   constant.ChannelTypeOpenAI,
		Key:    "sk-test-channel",
		Status: common.ChannelStatusEnabled,
		Name:   "header-profile-test-channel",
		Group:  "default",
		Models: "gpt-4o-mini",
	}
	require.NoError(t, model.DB.Create(channel).Error)
	return channel
}

func passthroughRequiredCustomHeaderProfileStrategy() *dto.HeaderProfileStrategy {
	return &dto.HeaderProfileStrategy{
		Enabled:            true,
		Mode:               dto.HeaderProfileModeFixed,
		SelectedProfileIDs: []string{"custom-cli"},
		Profiles: []dto.HeaderProfile{
			{
				ID:                  "custom-cli",
				Name:                "Custom CLI",
				Category:            dto.HeaderProfileCategoryAICodingCLI,
				Scope:               dto.HeaderProfileScopeUser,
				Headers:             map[string]string{"User-Agent": "Custom/1.0", "X-Client-Z": "z"},
				PassthroughRequired: true,
			},
		},
	}
}

func TestUpdateChannelPersistsHeaderProfileStrategy(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled: true,
				Mode:    dto.HeaderProfileModeRoundRobin,
				SelectedProfileIDs: []string{
					"profile-a",
					"profile-b",
				},
				Profiles: []dto.HeaderProfile{
					{
						ID:      "profile-a",
						Headers: map[string]string{"User-Agent": "A/1.0"},
						VersionMeta: &dto.HeaderProfileVersionMeta{
							BaseProfileID: "codex-cli",
							PackageName:   "@openai/codex",
							Source:        "npm",
							Version:       "0.130.0",
						},
					},
					{ID: "profile-b", Headers: map[string]string{"User-Agent": "B/1.0"}},
				},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)

	strategy := loaded.GetOtherSettings().HeaderProfileStrategy
	require.NotNil(t, strategy)
	require.True(t, strategy.Enabled)
	require.Equal(t, dto.HeaderProfileModeRoundRobin, strategy.Mode)
	require.Equal(t, []string{"profile-a", "profile-b"}, strategy.SelectedProfileIDs)
	require.Len(t, strategy.Profiles, 2)
	require.Equal(t, "A/1.0", strategy.Profiles[0].Headers["User-Agent"])
	require.Equal(t, &dto.HeaderProfileVersionMeta{
		BaseProfileID: "codex-cli",
		PackageName:   "@openai/codex",
		Source:        "npm",
		Version:       "0.130.0",
	}, strategy.Profiles[0].VersionMeta)
}

func TestUpdateChannelRejectsCaseInsensitiveDuplicateHeaderProfileKeys(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"duplicate-headers"},
				Profiles: []dto.HeaderProfile{
					{
						ID: "duplicate-headers",
						Headers: map[string]string{
							"X-Test": "first",
							"x-test": "second",
						},
					},
				},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "请求头名称重复")
}

func TestUpdateChannelRejectsInvalidHeaderProfileSnapshotEntries(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		message string
	}{
		{name: "invalid name", headers: map[string]string{"Bad Header": "value"}, message: "请求头名称不合法"},
		{name: "empty value", headers: map[string]string{"X-Test": "  "}, message: "请求头值不能为空"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setupChannelControllerTestDB(t)
			channel := seedChannelForHeaderProfileTest(t)

			ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
				"id":     channel.Id,
				"type":   channel.Type,
				"key":    channel.Key,
				"status": channel.Status,
				"name":   channel.Name,
				"group":  channel.Group,
				"models": channel.Models,
				"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
					HeaderProfileStrategy: &dto.HeaderProfileStrategy{
						Enabled:            true,
						Mode:               dto.HeaderProfileModeFixed,
						SelectedProfileIDs: []string{"invalid-profile"},
						Profiles: []dto.HeaderProfile{{
							ID:      "invalid-profile",
							Headers: test.headers,
						}},
					},
				}),
			})

			UpdateChannel(ctx)

			response := decodeChannelAPIResponse(t, recorder)
			require.False(t, response.Success)
			require.Contains(t, response.Message, test.message)
		})
	}
}

func TestUpdateChannelCanonicalizesHeaderProfileSnapshotNames(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"canonical-profile"},
				Profiles: []dto.HeaderProfile{{
					ID: "canonical-profile",
					Headers: map[string]string{
						" user-agent ": "client/1.0",
						"x-request-id": "request-1",
					},
				}},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	strategy := loaded.GetOtherSettings().HeaderProfileStrategy
	require.NotNil(t, strategy)
	require.Equal(t, map[string]string{
		"User-Agent":   "client/1.0",
		"X-Request-Id": "request-1",
	}, strategy.Profiles[0].Headers)
}

func TestUpdateChannelAllowsBuiltinHeaderProfileWithPassthrough(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":["Originator","Session_id","Session-Id","Thread-Id","User-Agent","X-Codex-Beta-Features","X-Codex-Turn-Metadata","X-Codex-Window-Id","X-Client-Request-Id"],"keep_origin":true}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, []string{"codex-cli"}, loaded.GetOtherSettings().HeaderProfileStrategy.SelectedProfileIDs)
	require.NotNil(t, loaded.ParamOverride)
	require.JSONEq(t, paramOverride, *loaded.ParamOverride)
}

// auto（缺省）档下选 Codex 模板不再要求 param_override 里有 pass_headers，
// 也不自动落库：透传与否由运行期注入决定（spec §5.8、§5.9）。
func TestUpdateChannelAllowsCodexProfileWithoutParamOverrideInAutoMode(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	require.Zero(t, response.PassthroughHeadersAdded)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Empty(t, loaded.GetParamOverride())
}

func TestUpdateChannelNormalizesEmptyHeaderProfileModeToFixed(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": `{"operations":[{"mode":"pass_headers","value":["X-Codex-Turn-Metadata"]}]}`,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				SelectedProfileIDs: []string{"codex-cli"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	strategy := loaded.GetOtherSettings().HeaderProfileStrategy
	require.NotNil(t, strategy)
	require.Equal(t, dto.HeaderProfileModeFixed, strategy.Mode)
	require.Equal(t, []string{"codex-cli"}, strategy.SelectedProfileIDs)
}

func TestUpdateChannelAllowsBuiltinLatestHeaderProfileWithoutSnapshot(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": `{"operations":[{"mode":"pass_headers","value":["X-Codex-Turn-Metadata"]}]}`,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli@latest"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	strategy := loaded.GetOtherSettings().HeaderProfileStrategy
	require.NotNil(t, strategy)
	require.Equal(t, []string{"codex-cli@latest"}, strategy.SelectedProfileIDs)
	require.Empty(t, strategy.Profiles)
}

func TestUpdateChannelAllowsHeaderProfileVersionMetaPlatforms(t *testing.T) {
	tests := []struct {
		name     string
		platform string
	}{
		{name: "macos-arm64", platform: dto.HeaderProfilePlatformMacOSArm64},
		{name: "linux-x64", platform: dto.HeaderProfilePlatformLinuxX64},
		{name: "linux-arm64", platform: dto.HeaderProfilePlatformLinuxArm64},
		{name: "windows-x64", platform: dto.HeaderProfilePlatformWindowsX64},
		{name: "windows-arm64", platform: dto.HeaderProfilePlatformWindowsArm64},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setupChannelControllerTestDB(t)
			channel := seedChannelForHeaderProfileTest(t)

			ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
				"id":     channel.Id,
				"type":   channel.Type,
				"key":    channel.Key,
				"status": channel.Status,
				"name":   channel.Name,
				"group":  channel.Group,
				"models": channel.Models,
				"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
					HeaderProfileStrategy: &dto.HeaderProfileStrategy{
						Enabled:            true,
						Mode:               dto.HeaderProfileModeFixed,
						SelectedProfileIDs: []string{"gemini-cli@latest"},
						Profiles: []dto.HeaderProfile{
							{
								ID:      "gemini-cli@latest",
								Headers: map[string]string{"User-Agent": "GeminiCLI/0.44.0/gemini-3.1-pro-preview (darwin; x64; terminal)"},
								VersionMeta: &dto.HeaderProfileVersionMeta{
									BaseProfileID: "gemini-cli",
									PackageName:   "@google/gemini-cli",
									Source:        "npm",
									Version:       dto.HeaderProfileLatestVersion,
									Platform:      test.platform,
								},
							},
						},
					},
				}),
			})

			UpdateChannel(ctx)

			response := decodeChannelAPIResponse(t, recorder)
			require.True(t, response.Success, response.Message)

			loaded, err := model.GetChannelById(channel.Id, true)
			require.NoError(t, err)
			strategy := loaded.GetOtherSettings().HeaderProfileStrategy
			require.NotNil(t, strategy)
			require.Len(t, strategy.Profiles, 1)
			require.Equal(t, test.platform, strategy.Profiles[0].VersionMeta.Platform)
		})
	}
}

func TestUpdateChannelAllowsRecordedHeaderProfileVersionMetaSources(t *testing.T) {
	for _, source := range []string{"recorded", "retained"} {
		t.Run(source, func(t *testing.T) {
			setupChannelControllerTestDB(t)
			channel := seedChannelForHeaderProfileTest(t)

			ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
				"id":             channel.Id,
				"type":           channel.Type,
				"key":            channel.Key,
				"status":         channel.Status,
				"name":           channel.Name,
				"group":          channel.Group,
				"models":         channel.Models,
				"param_override": `{"operations":[{"mode":"pass_headers","value":["X-Codex-Turn-Metadata"]}]}`,
				"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
					HeaderProfileStrategy: &dto.HeaderProfileStrategy{
						Enabled:            true,
						Mode:               dto.HeaderProfileModeFixed,
						SelectedProfileIDs: []string{"codex-cli@latest"},
						Profiles: []dto.HeaderProfile{
							{
								ID:      "codex-cli@latest",
								Headers: map[string]string{"User-Agent": dto.BuiltinCodexCLIUserAgent},
								VersionMeta: &dto.HeaderProfileVersionMeta{
									BaseProfileID: "codex-cli",
									PackageName:   "@openai/codex",
									Source:        source,
									Version:       dto.HeaderProfileLatestVersion,
									Platform:      dto.HeaderProfilePlatformMacOSX64,
								},
							},
						},
					},
				}),
			})

			UpdateChannel(ctx)

			response := decodeChannelAPIResponse(t, recorder)
			require.True(t, response.Success, response.Message)

			loaded, err := model.GetChannelById(channel.Id, true)
			require.NoError(t, err)
			strategy := loaded.GetOtherSettings().HeaderProfileStrategy
			require.NotNil(t, strategy)
			require.Len(t, strategy.Profiles, 1)
			require.Equal(t, source, strategy.Profiles[0].VersionMeta.Source)
		})
	}
}

func TestUpdateChannelRejectsInvalidHeaderProfileVersionMeta(t *testing.T) {
	tests := []struct {
		name        string
		profileID   string
		versionMeta *dto.HeaderProfileVersionMeta
		message     string
	}{
		{
			name:      "invalid-version",
			profileID: "codex-cli@latest",
			versionMeta: &dto.HeaderProfileVersionMeta{
				BaseProfileID: "codex-cli",
				PackageName:   "@openai/codex",
				Source:        "npm",
				Version:       "0.200.0\nInjected",
				Platform:      dto.HeaderProfilePlatformMacOSX64,
			},
			message: "version_meta.version",
		},
		{
			name:      "invalid-platform",
			profileID: "codex-cli@latest",
			versionMeta: &dto.HeaderProfileVersionMeta{
				BaseProfileID: "codex-cli",
				PackageName:   "@openai/codex",
				Source:        "npm",
				Version:       dto.HeaderProfileLatestVersion,
				Platform:      "plan9-x64",
			},
			message: "version_meta.platform",
		},
		{
			name:      "base-profile-mismatch",
			profileID: "codex-cli@latest",
			versionMeta: &dto.HeaderProfileVersionMeta{
				BaseProfileID: "gemini-cli",
				PackageName:   "@google/gemini-cli",
				Source:        "npm",
				Version:       dto.HeaderProfileLatestVersion,
				Platform:      dto.HeaderProfilePlatformLinuxArm64,
			},
			message: "version_meta.base_profile_id",
		},
		{
			name:      "package-mismatch",
			profileID: "custom-cli-snapshot",
			versionMeta: &dto.HeaderProfileVersionMeta{
				BaseProfileID: "gemini-cli",
				PackageName:   "@openai/codex",
				Source:        "npm",
				Version:       dto.HeaderProfileLatestVersion,
				Platform:      dto.HeaderProfilePlatformLinuxArm64,
			},
			message: "version_meta.package_name",
		},
		{
			name:      "invalid-source",
			profileID: "codex-cli@latest",
			versionMeta: &dto.HeaderProfileVersionMeta{
				BaseProfileID: "codex-cli",
				PackageName:   "@openai/codex",
				Source:        "local-cache",
				Version:       dto.HeaderProfileLatestVersion,
				Platform:      dto.HeaderProfilePlatformMacOSX64,
			},
			message: "version_meta.source",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setupChannelControllerTestDB(t)
			channel := seedChannelForHeaderProfileTest(t)

			ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
				"id":     channel.Id,
				"type":   channel.Type,
				"key":    channel.Key,
				"status": channel.Status,
				"name":   channel.Name,
				"group":  channel.Group,
				"models": channel.Models,
				"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
					HeaderProfileStrategy: &dto.HeaderProfileStrategy{
						Enabled:            true,
						Mode:               dto.HeaderProfileModeFixed,
						SelectedProfileIDs: []string{test.profileID},
						Profiles: []dto.HeaderProfile{
							{
								ID:          test.profileID,
								Headers:     map[string]string{"User-Agent": dto.BuiltinCodexCLIUserAgent},
								VersionMeta: test.versionMeta,
							},
						},
					},
				}),
			})

			UpdateChannel(ctx)

			response := decodeChannelAPIResponse(t, recorder)
			require.False(t, response.Success)
			require.Contains(t, response.Message, test.message)
		})
	}
}

func TestUpdateChannelRejectsPassthroughRequiredCustomHeaderProfileWithoutParamOverride(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: passthroughRequiredCustomHeaderProfileStrategy(),
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "pass_headers")
	require.Contains(t, response.Message, "User-Agent")
	require.Contains(t, response.Message, "X-Client-Z")
}

func TestUpdateChannelRejectsOpenCodeHeaderProfileWithoutSnapshot(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":["User-Agent"],"keep_origin":true}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"opencode"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "缺少快照")
}

func TestUpdateChannelAllowsGeminiHeaderProfileWithPartialPassthrough(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":["User-Agent"],"keep_origin":true}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"gemini-cli"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
}

func TestUpdateChannelAllowsQwenHeaderProfileWithPartialPassthrough(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":["User-Agent"],"keep_origin":true}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"qwen-code"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
}

func TestUpdateChannelAllowsDroidHeaderProfileWithPartialPassthrough(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":["User-Agent"],"keep_origin":true}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"droid"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
}

func TestUpdateChannelRejectsConditionalPassHeadersForPassthroughRequiredCustomHeaderProfile(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":["User-Agent","X-Client-Z"],"conditions":[{"path":"model","mode":"prefix","value":"gpt-4"}],"keep_origin":true}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: passthroughRequiredCustomHeaderProfileStrategy(),
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "pass_headers")
	require.Contains(t, response.Message, "User-Agent")
}

func TestUpdateChannelAllowsLegacyBuiltinSnapshotWithoutPassthroughMetadata(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
				Profiles: []dto.HeaderProfile{
					{
						ID:          "codex-cli",
						Name:        "Codex CLI",
						Category:    dto.HeaderProfileCategoryAICodingCLI,
						Scope:       dto.HeaderProfileScopeBuiltin,
						ReadOnly:    true,
						Description: dto.BuiltinHeaderProfiles[1].Description,
						Headers:     dto.BuiltinHeaderProfiles[1].Headers,
					},
				},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	require.Zero(t, response.PassthroughHeadersAdded)
}

func TestUpdateChannelRejectsMissingCustomHeaderProfileSnapshot(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"profile-a"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "缺少快照")
}

func TestUpdateChannelRejectsFixedModeWithMultipleProfiles(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled: true,
				Mode:    dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{
					"profile-a",
					"profile-b",
				},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "fixed")

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Nil(t, loaded.GetOtherSettings().HeaderProfileStrategy)
}

func TestAddChannelRejectsRandomModeWithoutProfiles(t *testing.T) {
	setupChannelControllerTestDB(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel", map[string]any{
		"mode": "single",
		"channel": map[string]any{
			"type":   constant.ChannelTypeOpenAI,
			"key":    "sk-add-test-channel",
			"status": common.ChannelStatusEnabled,
			"name":   "add-header-profile-test-channel",
			"group":  "default",
			"models": "gpt-4o-mini",
			"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeRandom,
					SelectedProfileIDs: []string{},
				},
			}),
		},
	})

	AddChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "random")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&count).Error)
	require.EqualValues(t, 0, count)
}

func TestAddChannelRejectsLegacyRouteFieldsWhenV2StrictWritesEnabled(t *testing.T) {
	setupChannelControllerTestDB(t)
	t.Setenv("CHANNEL_ROUTING_V2_ENABLED", "true")
	t.Setenv("CHANNEL_ROUTING_V2_STRICT_WRITES", "true")

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel", map[string]any{
		"mode": "single",
		"channel": map[string]any{
			"type":     constant.ChannelTypeOpenAI,
			"key":      "sk-strict-route-write",
			"status":   common.ChannelStatusEnabled,
			"name":     "strict-route-write-channel",
			"group":    "default",
			"models":   "gpt-4o-mini",
			"priority": 3,
		},
	})

	AddChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "route scope")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&count).Error)
	require.EqualValues(t, 0, count)
}

// auto（缺省）档下选 Codex 模板的新渠道可以保存，且不写 param_override
// （spec §5.8、§5.9）。
func TestAddChannelAllowsCodexProfileWithoutParamOverrideInAutoMode(t *testing.T) {
	setupChannelControllerTestDB(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel", map[string]any{
		"mode": "single",
		"channel": map[string]any{
			"type":   constant.ChannelTypeOpenAI,
			"key":    "sk-add-codex-profile-no-pass-headers",
			"status": common.ChannelStatusEnabled,
			"name":   "add-codex-profile-no-pass-headers",
			"group":  "default",
			"models": "gpt-5.5",
			"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
				},
			}),
		},
	})

	AddChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	require.Zero(t, response.PassthroughHeadersAdded)

	var saved model.Channel
	require.NoError(t, model.DB.Where("name = ?", "add-codex-profile-no-pass-headers").First(&saved).Error)
	require.Empty(t, saved.GetParamOverride())
}

// passthrough 档下保存期把内置预设落库为首条 source=template 的 pass_headers
// 操作，并回报补齐条数；再次保存不重复追加（spec §5.8）。
func TestPassthroughModeAutoAppendsPresetAsTemplateOnce(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	presetCount := len(service.CodexPassthroughPresetHeaders("codex-cli"))

	payload := func() map[string]any {
		return map[string]any{
			"id":     channel.Id,
			"type":   channel.Type,
			"key":    channel.Key,
			"status": channel.Status,
			"name":   channel.Name,
			"group":  channel.Group,
			"models": channel.Models,
			"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled:            true,
					Mode:               dto.HeaderProfileModeFixed,
					SelectedProfileIDs: []string{"codex-cli"},
					PassthroughMode:    dto.HeaderProfilePassthroughModePassthrough,
				},
			}),
		}
	}

	seedCodexPassthroughSourceMigrationMarker(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), payload())
	UpdateChannel(ctx)
	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	require.Equal(t, presetCount, response.PassthroughHeadersAdded)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.NotNil(t, loaded.ParamOverride)
	operations, ok := relaycommon.ParseParamOperations(loaded.GetParamOverride())
	require.True(t, ok)
	require.NotEmpty(t, operations)
	require.True(t, operations[0].IsTemplateSourced(), "补齐的预设必须排在最前并标成 template")
	names, err := relaycommon.ParseHeaderPassThroughNames(operations[0].Value)
	require.NoError(t, err)
	require.Len(t, names, presetCount)

	resubmit := payload()
	resubmit["param_override"] = *loaded.ParamOverride
	ctx2, recorder2 := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), resubmit)
	UpdateChannel(ctx2)
	response2 := decodeChannelAPIResponse(t, recorder2)
	require.True(t, response2.Success, response2.Message)
	require.Zero(t, response2.PassthroughHeadersAdded)

	reloaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	reloadedOperations, ok := relaycommon.ParseParamOperations(reloaded.GetParamOverride())
	require.True(t, ok)
	require.Len(t, reloadedOperations, len(operations))
}

func TestUpdateChannelStatusOnlyPreservesHeaderProfileStrategy(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	seedChannelHeaderProfileStrategy(t, channel.Id)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/", map[string]any{
		"id":     channel.Id,
		"status": common.ChannelStatusManuallyDisabled,
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, common.ChannelStatusManuallyDisabled, loaded.Status)
	requireChannelHeaderProfileStrategy(t, loaded, "claude-code")
}

func TestUpdateChannelRejectsOversizedBody(t *testing.T) {
	setupChannelControllerTestDB(t)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", strings.NewReader(strings.Repeat("x", int(maxUpdateChannelBodyBytes)+1)))
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Equal(t, "请求体过大", response.Message)
}

func TestUpdateChannelPriorityOnlyPreservesHeaderProfileStrategy(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	seedChannelHeaderProfileStrategy(t, channel.Id)
	abilityPriority := int64(1)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     channel.Group,
		Model:     "gpt-4o-mini",
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  &abilityPriority,
	}).Error)
	priority := int64(99)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/", map[string]any{
		"id":       channel.Id,
		"priority": priority,
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, priority, loaded.GetPriority())
	requireChannelHeaderProfileStrategy(t, loaded, "claude-code")
	var ability model.Ability
	require.NoError(t, model.DB.Where("channel_id = ?", channel.Id).First(&ability).Error)
	require.NotNil(t, ability.Priority)
	require.Equal(t, priority, *ability.Priority)
}

func TestUpdateChannelPrioritiesUpdatesChannelsAndAbilitiesAtomically(t *testing.T) {
	setupChannelControllerTestDB(t)
	firstPriority := int64(30)
	secondPriority := int64(20)
	channels := []*model.Channel{
		{
			Id:       1,
			Type:     constant.ChannelTypeOpenAI,
			Key:      "sk-1",
			Status:   common.ChannelStatusEnabled,
			Name:     "channel-1",
			Group:    "default",
			Models:   "gpt-5",
			Priority: &firstPriority,
		},
		{
			Id:       2,
			Type:     constant.ChannelTypeOpenAI,
			Key:      "sk-2",
			Status:   common.ChannelStatusEnabled,
			Name:     "channel-2",
			Group:    "default",
			Models:   "gpt-5",
			Priority: &secondPriority,
		},
	}
	for _, channel := range channels {
		require.NoError(t, model.DB.Create(channel).Error)
		require.NoError(t, channel.AddAbilities(model.DB))
	}

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/priorities", []map[string]any{
		{"id": 1, "priority": 2000},
		{"id": 2, "priority": 1000},
	})

	UpdateChannelPriorities(ctx)

	var response channelPriorityBatchResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)
	require.Equal(t, 2, response.Data)

	updatedOne, err := model.GetChannelById(1, false)
	require.NoError(t, err)
	require.Equal(t, int64(2000), updatedOne.GetPriority())

	updatedTwo, err := model.GetChannelById(2, false)
	require.NoError(t, err)
	require.Equal(t, int64(1000), updatedTwo.GetPriority())

	var abilities []model.Ability
	require.NoError(t, model.DB.Where("channel_id in ?", []int{1, 2}).Order("channel_id asc").Find(&abilities).Error)
	require.Len(t, abilities, 2)
	require.Equal(t, int64(2000), *abilities[0].Priority)
	require.Equal(t, int64(1000), *abilities[1].Priority)
}

func TestUpdateChannelPrioritiesAllowsNoopPriorityUpdate(t *testing.T) {
	setupChannelControllerTestDB(t)
	priority := int64(30)
	channel := &model.Channel{
		Id:       1,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "sk-1",
		Status:   common.ChannelStatusEnabled,
		Name:     "channel-1",
		Group:    "default",
		Models:   "gpt-5",
		Priority: &priority,
	}
	require.NoError(t, model.DB.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(model.DB))
	sentinelPriority := int64(77)
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", 1).Update("priority", sentinelPriority).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/priorities", []map[string]any{
		{"id": 1, "priority": 30},
	})

	UpdateChannelPriorities(ctx)

	response := decodeChannelPriorityBatchResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	require.Equal(t, 1, response.Data)

	var ability model.Ability
	require.NoError(t, model.DB.Where("channel_id = ?", 1).First(&ability).Error)
	require.Equal(t, sentinelPriority, *ability.Priority)
}

func TestUpdateChannelPrioritiesRollsBackWhenChannelIsMissing(t *testing.T) {
	setupChannelControllerTestDB(t)
	priority := int64(30)
	channel := &model.Channel{
		Id:       1,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "sk-1",
		Status:   common.ChannelStatusEnabled,
		Name:     "channel-1",
		Group:    "default",
		Models:   "gpt-5",
		Priority: &priority,
	}
	require.NoError(t, model.DB.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(model.DB))

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/priorities", []map[string]any{
		{"id": 1, "priority": 2000},
		{"id": 999, "priority": 1000},
	})

	UpdateChannelPriorities(ctx)

	response := decodeChannelPriorityBatchResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "渠道不存在")

	updated, err := model.GetChannelById(1, false)
	require.NoError(t, err)
	require.Equal(t, int64(30), updated.GetPriority())

	var ability model.Ability
	require.NoError(t, model.DB.Where("channel_id = ?", 1).First(&ability).Error)
	require.Equal(t, int64(30), *ability.Priority)
}

func TestUpdateChannelPrioritiesRejectsDuplicateChannelID(t *testing.T) {
	setupChannelControllerTestDB(t)
	priority := int64(30)
	channel := &model.Channel{
		Id:       1,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "sk-1",
		Status:   common.ChannelStatusEnabled,
		Name:     "channel-1",
		Group:    "default",
		Models:   "gpt-5",
		Priority: &priority,
	}
	require.NoError(t, model.DB.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(model.DB))

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/priorities", []map[string]any{
		{"id": 1, "priority": 2000},
		{"id": 1, "priority": 1000},
	})

	UpdateChannelPriorities(ctx)

	response := decodeChannelPriorityBatchResponse(t, recorder)
	require.False(t, response.Success)
	require.Equal(t, "参数错误", response.Message)

	updated, err := model.GetChannelById(1, false)
	require.NoError(t, err)
	require.Equal(t, int64(30), updated.GetPriority())
}

func TestUpdateChannelPrioritiesRejectsNegativePriority(t *testing.T) {
	setupChannelControllerTestDB(t)
	priority := int64(30)
	channel := &model.Channel{
		Id:       1,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "sk-1",
		Status:   common.ChannelStatusEnabled,
		Name:     "channel-1",
		Group:    "default",
		Models:   "gpt-5",
		Priority: &priority,
	}
	require.NoError(t, model.DB.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(model.DB))

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/priorities", []map[string]any{
		{"id": 1, "priority": -1},
	})

	UpdateChannelPriorities(ctx)

	response := decodeChannelPriorityBatchResponse(t, recorder)
	require.False(t, response.Success)
	require.Equal(t, "参数错误", response.Message)

	updated, err := model.GetChannelById(1, false)
	require.NoError(t, err)
	require.Equal(t, int64(30), updated.GetPriority())
}

func TestUpdateChannelPrioritiesRejectsOversizedBody(t *testing.T) {
	setupChannelControllerTestDB(t)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/priorities", bytes.NewReader(bytes.Repeat([]byte(" "), int(maxUpdateChannelBodyBytes)+1)))
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannelPriorities(ctx)

	response := decodeChannelPriorityBatchResponse(t, recorder)
	require.False(t, response.Success)
	require.Equal(t, "请求体过大", response.Message)
}

func TestUpdateChannelWeightOnlyPreservesHeaderProfileStrategy(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	seedChannelHeaderProfileStrategy(t, channel.Id)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     channel.Group,
		Model:     "gpt-4o-mini",
		ChannelId: channel.Id,
		Enabled:   true,
		Weight:    1,
	}).Error)
	weight := uint(7)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/", map[string]any{
		"id":     channel.Id,
		"weight": weight,
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, int(weight), loaded.GetWeight())
	requireChannelHeaderProfileStrategy(t, loaded, "claude-code")
	var ability model.Ability
	require.NoError(t, model.DB.Where("channel_id = ?", channel.Id).First(&ability).Error)
	require.Equal(t, weight, ability.Weight)
}

func TestUpdateChannelWeightOnlyNullNormalizesChannelAndAbility(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	initialWeight := uint(7)
	channel.Weight = &initialWeight
	require.NoError(t, model.DB.Save(channel).Error)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     channel.Group,
		Model:     "gpt-4o-mini",
		ChannelId: channel.Id,
		Enabled:   true,
		Weight:    initialWeight,
	}).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/", map[string]any{
		"id":     channel.Id,
		"weight": nil,
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, 0, loaded.GetWeight())
	var ability model.Ability
	require.NoError(t, model.DB.Where("channel_id = ?", channel.Id).First(&ability).Error)
	require.Equal(t, uint(0), ability.Weight)
}

func TestUpdateChannelInfoOnlyPreservesHeaderProfileStrategy(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	seedChannelHeaderProfileStrategy(t, channel.Id)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/", map[string]any{
		"id": channel.Id,
		"channel_info": map[string]any{
			"is_multi_key":          true,
			"multi_key_size":        2,
			"multi_key_status_list": map[string]int{},
			"multi_key_mode":        constant.MultiKeyModeRandom,
		},
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.True(t, loaded.ChannelInfo.IsMultiKey)
	require.Equal(t, 2, loaded.ChannelInfo.MultiKeySize)
	requireChannelHeaderProfileStrategy(t, loaded, "claude-code")
}

func TestUpdateChannelInfoOnlyMergesExplicitFields(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	channel.ChannelInfo = model.ChannelInfo{
		IsMultiKey:             true,
		MultiKeySize:           3,
		MultiKeyStatusList:     map[int]int{1: common.ChannelStatusManuallyDisabled},
		MultiKeyDisabledReason: map[int]string{1: "manual"},
		MultiKeyDisabledTime:   map[int]int64{1: 1710000000},
		MultiKeyPollingIndex:   2,
		MultiKeyMode:           constant.MultiKeyModeRandom,
	}
	require.NoError(t, model.DB.Save(channel).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/", map[string]any{
		"id": channel.Id,
		"channel_info": map[string]any{
			"multi_key_mode": constant.MultiKeyModePolling,
		},
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.True(t, loaded.ChannelInfo.IsMultiKey)
	require.Equal(t, 3, loaded.ChannelInfo.MultiKeySize)
	require.Equal(t, map[int]int{1: common.ChannelStatusManuallyDisabled}, loaded.ChannelInfo.MultiKeyStatusList)
	require.Equal(t, map[int]string{1: "manual"}, loaded.ChannelInfo.MultiKeyDisabledReason)
	require.Equal(t, map[int]int64{1: 1710000000}, loaded.ChannelInfo.MultiKeyDisabledTime)
	require.Equal(t, 2, loaded.ChannelInfo.MultiKeyPollingIndex)
	require.Equal(t, constant.MultiKeyModePolling, loaded.ChannelInfo.MultiKeyMode)
}

func TestUpdateChannelInfoOnlyAllowsExplicitMapClear(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	channel.ChannelInfo = model.ChannelInfo{
		IsMultiKey:             true,
		MultiKeySize:           2,
		MultiKeyStatusList:     map[int]int{0: common.ChannelStatusManuallyDisabled},
		MultiKeyDisabledReason: map[int]string{0: "manual"},
		MultiKeyDisabledTime:   map[int]int64{0: 1710000000},
		MultiKeyMode:           constant.MultiKeyModeRandom,
	}
	require.NoError(t, model.DB.Save(channel).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/", map[string]any{
		"id": channel.Id,
		"channel_info": map[string]any{
			"multi_key_status_list":     map[string]int{},
			"multi_key_disabled_reason": map[string]string{},
			"multi_key_disabled_time":   map[string]int64{},
		},
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Empty(t, loaded.ChannelInfo.MultiKeyStatusList)
	require.Empty(t, loaded.ChannelInfo.MultiKeyDisabledReason)
	require.Empty(t, loaded.ChannelInfo.MultiKeyDisabledTime)
	require.True(t, loaded.ChannelInfo.IsMultiKey)
	require.Equal(t, 2, loaded.ChannelInfo.MultiKeySize)
}

func seedChannelHeaderProfileStrategy(t *testing.T, channelID int) {
	t.Helper()
	initialSettings := marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"claude-code"},
		},
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", channelID).Updates(map[string]any{
		"settings": initialSettings,
	}).Error)
}

func requireChannelHeaderProfileStrategy(t *testing.T, channel *model.Channel, profileID string) {
	t.Helper()
	strategy := channel.GetOtherSettings().HeaderProfileStrategy
	require.NotNil(t, strategy)
	require.Equal(t, []string{profileID}, strategy.SelectedProfileIDs)
}

func TestAddChannelRejectsPassthroughRequiredCustomHeaderProfileWithoutParamOverride(t *testing.T) {
	setupChannelControllerTestDB(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel", map[string]any{
		"mode": "single",
		"channel": map[string]any{
			"type":   constant.ChannelTypeOpenAI,
			"key":    "sk-add-custom-profile-no-pass-headers",
			"status": common.ChannelStatusEnabled,
			"name":   "add-custom-profile-no-pass-headers",
			"group":  "default",
			"models": "gpt-5.5",
			"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
				HeaderProfileStrategy: passthroughRequiredCustomHeaderProfileStrategy(),
			}),
		},
	})

	AddChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "pass_headers")
	require.Contains(t, response.Message, "User-Agent")
	require.Contains(t, response.Message, "X-Client-Z")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&count).Error)
	require.EqualValues(t, 0, count)
}

func TestUpdateChannelRejectsInvalidPassthroughHeaderJSONValue(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":"[User-Agent"}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: passthroughRequiredCustomHeaderProfileStrategy(),
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "param_override pass_headers 格式错误")
}

func TestUpdateChannelRejectsInvalidPassthroughHeaderWithoutSettings(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":"[User-Agent"}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "param_override pass_headers 格式错误")
}

func TestAddChannelRejectsInvalidPassthroughHeaderWithoutSettings(t *testing.T) {
	setupChannelControllerTestDB(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":"[User-Agent"}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel", map[string]any{
		"mode": "single",
		"channel": map[string]any{
			"type":           constant.ChannelTypeOpenAI,
			"key":            "sk-add-invalid-param-override",
			"status":         common.ChannelStatusEnabled,
			"name":           "add-invalid-param-override",
			"group":          "default",
			"models":         "gpt-4o-mini",
			"param_override": paramOverride,
		},
	})

	AddChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "param_override pass_headers 格式错误")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&count).Error)
	require.EqualValues(t, 0, count)
}

func TestUpdateChannelRejectsInvalidPassthroughHeaderObjectField(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	paramOverride := `{"operations":[{"mode":"pass_headers","value":{"headers":["User-Agent"],"names":{}}}]}`

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: passthroughRequiredCustomHeaderProfileStrategy(),
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "pass_headers value.names is invalid")
}

func TestAddChannelRejectsInvalidHeaderPolicyMode(t *testing.T) {
	setupChannelControllerTestDB(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel", map[string]any{
		"mode": "single",
		"channel": map[string]any{
			"type":   constant.ChannelTypeOpenAI,
			"key":    "sk-add-invalid-header-policy-mode",
			"status": common.ChannelStatusEnabled,
			"name":   "add-invalid-header-policy-mode",
			"group":  "default",
			"models": "gpt-4o-mini",
			"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
				HeaderPolicyMode: dto.HeaderPolicyMode("broken"),
			}),
		},
	})

	AddChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "请求头优先级模式不合法")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&count).Error)
	require.EqualValues(t, 0, count)
}

func TestUpdateChannelRejectsInvalidUserAgentStrategy(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			UserAgentStrategy: &dto.UserAgentStrategy{
				Enabled: true,
				Mode:    "broken",
				UserAgents: []string{
					"ua-1",
				},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "UA 策略模式不合法")

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Nil(t, loaded.GetOtherSettings().UserAgentStrategy)
}

func TestUpdateChannelNormalizesHeaderPolicySettings(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderPolicyMode: dto.HeaderPolicyMode(" prefer_tag "),
			UserAgentStrategy: &dto.UserAgentStrategy{
				Enabled:    false,
				Mode:       " random ",
				UserAgents: []string{" ua-1 ", "ua-1", "ua-2"},
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	settings := loaded.GetOtherSettings()
	require.Equal(t, dto.HeaderPolicyModePreferTag, settings.HeaderPolicyMode)
	require.NotNil(t, settings.UserAgentStrategy)
	require.False(t, settings.UserAgentStrategy.Enabled)
	require.Equal(t, "random", settings.UserAgentStrategy.Mode)
	require.Equal(t, []string{"ua-1", "ua-2"}, settings.UserAgentStrategy.UserAgents)
}

func TestBuildFetchModelsHeadersNormalizesNonStringHeaderOverrideValues(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		HeaderOverride: common.GetPointer(`{
			"*": true,
			"X-Debug": true,
			"X-Count": 123,
			"Authorization": "Bearer {api_key}"
		}`),
	}

	headers, err := buildFetchModelsHeaders(channel, "sk-test")
	require.NoError(t, err)
	require.Equal(t, "true", headers.Get("X-Debug"))
	require.Equal(t, "123", headers.Get("X-Count"))
	require.Equal(t, "Bearer sk-test", headers.Get("Authorization"))
}

func TestBuildFetchModelsHeadersAppliesHeaderProfileStrategy(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		OtherSettings: marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
			},
		}),
	}

	headers, err := buildFetchModelsHeaders(channel, "sk-test")
	require.NoError(t, err)
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, headers.Get("User-Agent"))
	require.Equal(t, dto.BuiltinCodexCLIOriginator, headers.Get("Originator"))
	require.Equal(t, "Bearer sk-test", headers.Get("Authorization"))
}

func TestBuildFetchModelsHeadersResolvesLatestHeaderProfileVersion(t *testing.T) {
	previousResolver := dto.ResolveNpmCLILatestVersion
	dto.ResolveNpmCLILatestVersion = func(packageName string) (string, bool) {
		require.Equal(t, "@openai/codex", packageName)
		return "0.200.0", true
	}
	defer func() {
		dto.ResolveNpmCLILatestVersion = previousResolver
	}()

	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		OtherSettings: marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli@latest"},
				Profiles: []dto.HeaderProfile{
					{
						ID:       "codex-cli@latest",
						Name:     "Codex CLI latest (0.134.0)",
						Category: dto.HeaderProfileCategoryAICodingCLI,
						Scope:    dto.HeaderProfileScopeBuiltin,
						ReadOnly: true,
						Headers: map[string]string{
							"User-Agent": dto.BuiltinCodexCLIUserAgent,
							"Originator": dto.BuiltinCodexCLIOriginator,
						},
						VersionMeta: &dto.HeaderProfileVersionMeta{
							BaseProfileID: "codex-cli",
							PackageName:   "@openai/codex",
							Source:        "npm",
							Version:       dto.HeaderProfileLatestVersion,
						},
					},
				},
			},
		}),
	}

	headers, err := buildFetchModelsHeaders(channel, "sk-test")
	require.NoError(t, err)
	require.Equal(t, "codex-tui/0.200.0 (Mac OS 15.7.3; aarch64) ghostty/1.3.1 (codex-tui; 0.200.0)", headers.Get("User-Agent"))
	require.Equal(t, dto.BuiltinCodexCLIOriginator, headers.Get("Originator"))
	require.Equal(t, "Bearer sk-test", headers.Get("Authorization"))
}

func TestBuildFetchModelsHeadersResolvesLatestHeaderProfilePlatform(t *testing.T) {
	previousResolver := dto.ResolveNpmCLILatestVersion
	dto.ResolveNpmCLILatestVersion = func(packageName string) (string, bool) {
		require.Equal(t, "@qwen-code/qwen-code", packageName)
		return "0.20.0", true
	}
	defer func() {
		dto.ResolveNpmCLILatestVersion = previousResolver
	}()

	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		OtherSettings: marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"qwen-code@latest"},
				Profiles: []dto.HeaderProfile{
					{
						ID:       "qwen-code@latest",
						Name:     "Qwen Code latest Linux arm64",
						Category: dto.HeaderProfileCategoryAICodingCLI,
						Scope:    dto.HeaderProfileScopeBuiltin,
						ReadOnly: true,
						Headers: map[string]string{
							"User-Agent": "QwenCode/0.16.2 (darwin; x64)",
						},
						VersionMeta: &dto.HeaderProfileVersionMeta{
							BaseProfileID: "qwen-code",
							PackageName:   "@qwen-code/qwen-code",
							Source:        "npm",
							Version:       dto.HeaderProfileLatestVersion,
							Platform:      dto.HeaderProfilePlatformLinuxArm64,
						},
					},
				},
			},
		}),
	}

	headers, err := buildFetchModelsHeaders(channel, "sk-test")
	require.NoError(t, err)
	require.Equal(t, "QwenCode/0.20.0 (linux; arm64)", headers.Get("User-Agent"))
	require.Equal(t, "Bearer sk-test", headers.Get("Authorization"))
}

func TestBuildFetchModelsHeadersAppliesCodexDesktopHeaderProfile(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		OtherSettings: marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-desktop"},
			},
		}),
	}

	headers, err := buildFetchModelsHeaders(channel, "sk-test")
	require.NoError(t, err)
	require.Equal(t, dto.BuiltinCodexDesktopUserAgent, headers.Get("User-Agent"))
	require.Equal(t, dto.BuiltinCodexDesktopOriginator, headers.Get("Originator"))
	require.Equal(t, "Bearer sk-test", headers.Get("Authorization"))
}

func TestBuildChannelRuntimeRequestHeadersSkipsClientHeaderPlaceholders(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeOpenAI,
		HeaderOverride: common.GetPointer(`{
			"User-Agent": "{client_header:User-Agent}",
			"X-Api-Key": "{api_key}"
		}`),
	}

	headers, err := service.BuildChannelRuntimeRequestHeaders(channel, "sk-test", http.Header{})
	require.NoError(t, err)
	require.Empty(t, headers.Get("User-Agent"))
	require.Equal(t, "sk-test", headers.Get("X-Api-Key"))
}

func TestBuildChannelRuntimeRequestHeadersKeepsCustomAuthHeader(t *testing.T) {
	channel := &model.Channel{
		Type: constant.ChannelTypeAIProxy,
		OtherSettings: marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
			},
		}),
	}
	baseHeaders := http.Header{}
	baseHeaders.Set("Api-Key", "sk-balance")

	headers, err := service.BuildChannelRuntimeRequestHeaders(channel, "sk-balance", baseHeaders)
	require.NoError(t, err)
	require.Equal(t, "sk-balance", headers.Get("Api-Key"))
	require.Equal(t, dto.BuiltinCodexCLIUserAgent, headers.Get("User-Agent"))
}

func TestApplyRuntimeRequestHeadersSetsHost(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://origin.example/v1/models", nil)
	headers := http.Header{}
	headers.Set("Host", "upstream.example")
	headers.Set("User-Agent", "Codex-Test")
	headers.Add("X-Multi", "one")
	headers.Add("X-Multi", "two")

	service.ApplyRuntimeRequestHeaders(req, headers)

	require.Equal(t, "upstream.example", req.Host)
	require.Equal(t, "Codex-Test", req.Header.Get("User-Agent"))
	require.Equal(t, []string{"one", "two"}, req.Header.Values("X-Multi"))
}

func TestBuildFetchModelsHeadersSkipsNilHeaderOverrideValues(t *testing.T) {
	channel := &model.Channel{
		Type:           constant.ChannelTypeOpenAI,
		HeaderOverride: common.GetPointer(`{"X-Debug":null,"Authorization":"Bearer {api_key}"}`),
	}

	headers, err := buildFetchModelsHeaders(channel, "sk-test")
	require.NoError(t, err)
	require.Empty(t, headers.Get("X-Debug"))
	require.Equal(t, "Bearer sk-test", headers.Get("Authorization"))
}

func TestAddChannelRejectsHeaderProfileStrategyWithBlankProfileIDs(t *testing.T) {
	setupChannelControllerTestDB(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel", map[string]any{
		"mode": "single",
		"channel": map[string]any{
			"type":   constant.ChannelTypeOpenAI,
			"key":    "sk-add-blank-profile-id",
			"status": common.ChannelStatusEnabled,
			"name":   "add-header-profile-blank-id-test-channel",
			"group":  "default",
			"models": "gpt-4o-mini",
			"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
				HeaderProfileStrategy: &dto.HeaderProfileStrategy{
					Enabled: true,
					Mode:    dto.HeaderProfileModeRandom,
					SelectedProfileIDs: []string{
						"   ",
					},
				},
			}),
		},
	})

	AddChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "random")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Count(&count).Error)
	require.EqualValues(t, 0, count)
}

// seedCodexPassthroughSourceMigrationMarker 写入迁移完成 marker。显式指定
// passthrough_mode 的保存以它作为前置条件（spec §5.10）。
func seedCodexPassthroughSourceMigrationMarker(t *testing.T) {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}))
	require.NoError(t, model.DB.Save(&model.Option{
		Key:   "migration.channel_codex_passthrough_source.20261219",
		Value: "done",
	}).Error)
}

// marker 未完成时保存期拒绝显式指定透传模式；auto（含缺省）不受影响。
func TestExplicitPassthroughModeRejectedBeforeSourceMigrationMarker(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
				PassthroughMode:    dto.HeaderProfilePassthroughModeNone,
			},
		}),
	})

	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success)
	require.Contains(t, response.Message, "来源拆分迁移未完成")

	seedCodexPassthroughSourceMigrationMarker(t)
	ctx2, recorder2 := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":     channel.Id,
		"type":   channel.Type,
		"key":    channel.Key,
		"status": channel.Status,
		"name":   channel.Name,
		"group":  channel.Group,
		"models": channel.Models,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
				PassthroughMode:    dto.HeaderProfilePassthroughModeNone,
			},
		}),
	})
	UpdateChannel(ctx2)
	response2 := decodeChannelAPIResponse(t, recorder2)
	require.True(t, response2.Success, response2.Message)
}

// 两前端的参数覆盖编辑器会把 tracing / OpenAI SDK / Anthropic runtime 等
// 非 Codex 预设也标成 source=template（共 8 处）。运行期按整条摘除模板操作且只补回
// Codex 预设，这类操作在任何档位下都会静默失效。保存期必须按头名归属重新标注。
func TestUpdateChannelReattributesTemplateMarkedNonPresetPassHeaders(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	seedCodexPassthroughSourceMigrationMarker(t)

	presetName := service.CodexPassthroughPresetHeaders("codex-cli")[0]
	paramOverride := fmt.Sprintf(
		`{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace","%s"],"keep_origin":true,"source":"template"}]}`,
		presetName,
	)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
				PassthroughMode:    dto.HeaderProfilePassthroughModeNone,
			},
		}),
	})
	UpdateChannel(ctx)
	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	operations, ok := relaycommon.ParseParamOperations(loaded.GetParamOverride())
	require.True(t, ok)

	var manualCustom, templatePreset int
	for _, operation := range operations {
		if !strings.EqualFold(strings.TrimSpace(operation.Mode), "pass_headers") {
			continue
		}
		names := strings.Join(operationValueStringsForTest(t, operation), ",")
		if operation.IsTemplateSourced() {
			templatePreset++
			require.NotContains(t, names, "X-Custom-Trace", "自定义头名不得留在 template 操作里")
			require.Contains(t, names, presetName)
			continue
		}
		manualCustom++
		require.Contains(t, names, "X-Custom-Trace")
	}
	require.Equal(t, 1, manualCustom, "自定义头名必须回落到 manual 才能始终生效")
	require.Equal(t, 1, templatePreset, "与预设同名的头仍应归为 template，受三档模式控制")
}

func operationValueStringsForTest(t *testing.T, operation relaycommon.ParamOperation) []string {
	t.Helper()

	switch value := operation.Value.(type) {
	case []string:
		return value
	case []interface{}:
		names := make([]string, 0, len(value))
		for _, item := range value {
			names = append(names, fmt.Sprint(item))
		}
		return names
	default:
		return []string{fmt.Sprint(value)}
	}
}

// 标签批量入口是 param_override 的第二条写路径，必须与单渠道保存同一套归属口径，
// 否则一次批量写就把模板头降级成 manual，none 档静默关不掉。
func TestEditTagChannelsReattributesPassHeadersSource(t *testing.T) {
	setupChannelControllerTestDB(t)
	first := seedChannelForHeaderProfileTest(t)
	second := seedChannelForHeaderProfileTest(t)
	second.Name = "header-profile-test-channel-2"
	second.Tag = common.GetPointer("passthrough-tag")
	require.NoError(t, model.DB.Save(second).Error)
	first.Tag = common.GetPointer("passthrough-tag")
	require.NoError(t, model.DB.Save(first).Error)
	seedCodexPassthroughSourceMigrationMarker(t)

	presetName := service.CodexPassthroughPresetHeaders("codex-cli")[0]
	paramOverride := fmt.Sprintf(
		`{"operations":[{"mode":"pass_headers","value":["X-Custom-Trace"],"keep_origin":true,"source":"template"}]}`,
	)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, "/api/channel/tag", map[string]any{
		"tag":            "passthrough-tag",
		"param_override": paramOverride,
	})
	EditTagChannels(ctx)
	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	for _, id := range []int{first.Id, second.Id} {
		loaded, err := model.GetChannelById(id, true)
		require.NoError(t, err)
		operations, ok := relaycommon.ParseParamOperations(loaded.GetParamOverride())
		require.True(t, ok, "channel %d", id)
		require.Len(t, operations, 1, "channel %d", id)
		require.False(t, operations[0].IsTemplateSourced(),
			"channel %d: 非预设头名不得以 template 身份落库", id)
	}

	// 未标注来源的批量写入不在保存期被升级为 template：那是 spec §7 记为遗留的同名归属
	// 歧义，收紧与否由用户决定。这里钉住"不静默改写管理员意图"。
	bulkPreset := fmt.Sprintf(`{"operations":[{"mode":"pass_headers","value":["%s"],"keep_origin":true}]}`, presetName)
	ctx2, recorder2 := newChannelControllerContext(t, http.MethodPut, "/api/channel/tag", map[string]any{
		"tag":            "passthrough-tag",
		"param_override": bulkPreset,
	})
	EditTagChannels(ctx2)
	require.True(t, decodeChannelAPIResponse(t, recorder2).Success)
	loaded, err := model.GetChannelById(first.Id, true)
	require.NoError(t, err)
	operations, ok := relaycommon.ParseParamOperations(loaded.GetParamOverride())
	require.True(t, ok)
	require.Len(t, operations, 1)
	require.False(t, operations[0].IsTemplateSourced(), "未标注来源的手写清单不得在保存期被升级成模板头")
}

// 条件化的 template pass_headers 操作必须原样保留：运行期摘除循环按条件跳过它，
// 保存期的归属重标也不能把它当"无头名可归属"而丢弃——那会让管理员配置的条件透传
// 在一次保存后静默消失。
func TestUpdateChannelPreservesConditionalTemplatePassHeaders(t *testing.T) {
	setupChannelControllerTestDB(t)
	channel := seedChannelForHeaderProfileTest(t)
	seedCodexPassthroughSourceMigrationMarker(t)

	presetName := service.CodexPassthroughPresetHeaders("codex-cli")[0]
	paramOverride := fmt.Sprintf(
		`{"operations":[{"mode":"pass_headers","value":["%s"],"keep_origin":true,"source":"template","conditions":[{"path":"model","mode":"full","value":"gpt-5"}]}]}`,
		presetName,
	)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":             channel.Id,
		"type":           channel.Type,
		"key":            channel.Key,
		"status":         channel.Status,
		"name":           channel.Name,
		"group":          channel.Group,
		"models":         channel.Models,
		"param_override": paramOverride,
		"settings": marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
			HeaderProfileStrategy: &dto.HeaderProfileStrategy{
				Enabled:            true,
				Mode:               dto.HeaderProfileModeFixed,
				SelectedProfileIDs: []string{"codex-cli"},
				PassthroughMode:    dto.HeaderProfilePassthroughModeNone,
			},
		}),
	})
	UpdateChannel(ctx)
	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	operations, ok := relaycommon.ParseParamOperations(loaded.GetParamOverride())
	require.True(t, ok)
	require.Len(t, operations, 1, "条件化 template 操作不得在保存期被丢弃")
	require.Equal(t, []string{presetName}, operationValueStringsForTest(t, operations[0]))
	require.Len(t, operations[0].Conditions, 1, "条件必须原样保留")
	require.Equal(t, "model", operations[0].Conditions[0].Path)
}
