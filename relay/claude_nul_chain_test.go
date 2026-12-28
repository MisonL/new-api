// NUL 兼容的端到端隔离链路回归：真实 Claude relay 请求体（含活动 \u0000 转义、
// raw NUL 字节、字面 \\u0000 与 \u001f 转义）从 GetAndValidateRequest 进入，
// 经 ClaudeHelper 的转换/序列化（或透传 storage）到 httptest 上游收包，钉住
// 上游收到的请求体没有 NUL，且文本语义不被改写。
package relay

import (
	"bytes"
	"fmt"
	"io"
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
	relayhelper "github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupClaudeNULChainTestDB(t *testing.T) {
	t.Helper()

	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousUsingSQLite := common.UsingSQLite
	previousUsingMySQL := common.UsingMySQL
	previousUsingPostgreSQL := common.UsingPostgreSQL
	previousRedisEnabled := common.RedisEnabled
	previousBatchUpdateEnabled := common.BatchUpdateEnabled
	previousLogConsumeEnabled := common.LogConsumeEnabled
	previousDataExportEnabled := common.DataExportEnabled.Load()

	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.LogConsumeEnabled = true
	common.DataExportEnabled.Store(false)

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Log{}))
	require.NoError(t, db.Create(&model.User{
		Id:       7,
		Username: "claude-nul-chain-test",
		Password: "test-password",
		Status:   common.UserStatusEnabled,
		Quota:    100000,
	}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id:     14,
		Type:   constant.ChannelTypeAnthropic,
		Key:    "test-key",
		Name:   "claude-nul-chain-test",
		Status: common.ChannelStatusEnabled,
	}).Error)
	model.DB = db
	model.LOG_DB = db

	t.Cleanup(func() {
		common.UsingSQLite = previousUsingSQLite
		common.UsingMySQL = previousUsingMySQL
		common.UsingPostgreSQL = previousUsingPostgreSQL
		common.RedisEnabled = previousRedisEnabled
		common.BatchUpdateEnabled = previousBatchUpdateEnabled
		common.LogConsumeEnabled = previousLogConsumeEnabled
		common.DataExportEnabled.Store(previousDataExportEnabled)
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
}

// claudeNULChainRawBody 同时包含四类输入：活动转义 \u0000（system 与 content
// 各一处）、raw NUL 0x00 字节（system 与 content 块各一处，JSON 文本中非法）、
// 字面量 \\u0000（解码后是反斜杠加 u0000，不得被改写）、其它控制字符 \u001f。
func claudeNULChainRawBody() []byte {
	return []byte(`{"model":"claude-sonnet-4-5","max_tokens":16,` +
		`"system":"path C:\\dir` + "\x00" + `x \\u0000 literal \u001f end",` +
		`"messages":[{"role":"user","content":"Hello\u0000world"},` +
		`{"role":"user","content":[{"type":"text","text":"tail ` + "\x00" + ` more"}]}]}`)
}

const (
	claudeNULWantSystem   = "path C:\\dir\ufffdx \\u0000 literal \x1f end"
	claudeNULWantFirstMsg = "Hello\ufffdworld"
	claudeNULWantBlockTxt = "tail \ufffd more"
)

// 长会话（Claude Code 一类）的 body 会越过磁盘缓存阈值落成 diskStorage，只含活动
// NUL 转义时同样必须在清洗后变成 U+FFFD：否则解码后仍是 U+0000，Anthropic 一类上游
// 会直接拒「Prompt text cannot contain a NUL」。这里跑真实 relay 链路到 httptest 上游，
// 钉上游收到的字节与解码结果。
func TestClaudeRelayNULRequestBodyReachesUpstreamSanitizedFromDisk(t *testing.T) {
	setupClaudeNULChainTestDB(t)
	service.InitHttpClient()

	previousConfig := common.GetDiskCacheConfig()
	common.SetDiskCacheConfig(common.DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   64,
		Path:        t.TempDir(),
	})
	common.ResetDiskCacheUsage()
	t.Cleanup(func() {
		common.SetDiskCacheConfig(previousConfig)
		common.SyncDiskCacheStats()
	})

	settings := model_setting.GetGlobalSettings()
	previousPassThrough := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previousPassThrough })
	settings.PassThroughRequestEnabled = false

	pad := strings.Repeat("p", 1<<20)
	rawBody := []byte(`{"model":"claude-sonnet-4-5","max_tokens":16,"system":"path ` + pad +
		` tail` + "\\u0000" + ` end","messages":[{"role":"user","content":"Hello"}]}`)
	wantSystem := "path " + pad + " tail" + string(rune(0xFFFD)) + " end"

	for _, passThrough := range []bool{false, true} {
		name := "converted"
		if passThrough {
			name = "passthrough"
		}
		t.Run(name, func(t *testing.T) {
			var upstreamBody []byte
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var err error
				upstreamBody, err = io.ReadAll(r.Body)
				require.NoError(t, err)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"msg_nul_disk","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":3}}`))
			}))
			t.Cleanup(upstream.Close)

			gin.SetMode(gin.TestMode)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(rawBody))
			c.Request.Header.Set("Content-Type", "application/json")
			storage, err := common.CreateBodyStorage(rawBody)
			require.NoError(t, err)
			t.Cleanup(func() { _ = storage.Close() })
			require.True(t, storage.IsDisk(), "用例前置：body 必须已落成磁盘 storage")
			c.Set(common.KeyBodyStorage, storage)

			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
			common.SetContextKey(c, constant.ContextKeyChannelId, 14)
			common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-ant-test")
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")
			common.SetContextKey(c, constant.ContextKeyChannelModelMapping, "")
			common.SetContextKey(c, constant.ContextKeyIsStream, false)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: passThrough})
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{})

			request, err := relayhelper.GetAndValidateRequest(c, types.RelayFormatClaude)
			require.NoError(t, err)
			require.True(t, common.JSONRequestBodyWasSanitized(c), "落盘 body 的活动转义也必须清洗")

			info := &relaycommon.RelayInfo{
				RelayFormat:     types.RelayFormatClaude,
				OriginModelName: "claude-sonnet-4-5",
				UserId:          7,
				StartTime:       time.Now(),
				UsingGroup:      "default",
				UserGroup:       "default",
				IsStream:        false,
				Request:         request,
			}
			apiErr := ClaudeHelper(c, info)
			require.Nil(t, apiErr)
			require.Contains(t, recorder.Body.String(), "msg_nul_disk")
			require.NotEmpty(t, upstreamBody)

			// 上游收到的字节里既不能有真 NUL，也不能有活动 NUL 转义。
			require.NotContains(t, string(upstreamBody), string(rune(0)))
			require.NotContains(t, string(upstreamBody), "@BS@u0000")
			var decoded map[string]any
			require.NoError(t, common.Unmarshal(upstreamBody, &decoded))
			gotSystem, _ := decoded["system"].(string)
			require.Equal(t, len(wantSystem), len(gotSystem), "上游解码后的 system 长度不符")
			require.True(t, gotSystem == wantSystem, "上游解码后必须拿到 U+FFFD，而不是 U+0000")
			require.NotContains(t, decoded["system"], string(rune(0)))
		})
	}
}

func TestClaudeRelayNULRequestBodyReachesUpstreamSanitized(t *testing.T) {
	setupClaudeNULChainTestDB(t)
	service.InitHttpClient()

	settings := model_setting.GetGlobalSettings()
	previousPassThrough := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previousPassThrough })
	settings.PassThroughRequestEnabled = false

	for _, passThrough := range []bool{false, true} {
		name := "converted"
		if passThrough {
			name = "passthrough"
		}
		t.Run(name, func(t *testing.T) {
			var upstreamBody []byte
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/v1/messages", r.URL.Path)
				var err error
				upstreamBody, err = io.ReadAll(r.Body)
				require.NoError(t, err)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"msg_nul_chain","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":3}}`))
			}))
			t.Cleanup(upstream.Close)

			rawBody := claudeNULChainRawBody()
			require.Contains(t, string(rawBody), "\x00")

			gin.SetMode(gin.TestMode)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(rawBody))
			c.Request.Header.Set("Content-Type", "application/json")
			storage, err := common.CreateBodyStorage(rawBody)
			require.NoError(t, err)
			t.Cleanup(func() { _ = storage.Close() })
			c.Set(common.KeyBodyStorage, storage)

			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
			common.SetContextKey(c, constant.ContextKeyChannelId, 14)
			common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-ant-test")
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")
			common.SetContextKey(c, constant.ContextKeyChannelModelMapping, "")
			common.SetContextKey(c, constant.ContextKeyIsStream, false)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: passThrough})
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{})

			request, err := relayhelper.GetAndValidateRequest(c, types.RelayFormatClaude)
			require.NoError(t, err)
			require.True(t, common.JSONRequestBodyWasSanitized(c))

			info := &relaycommon.RelayInfo{
				RelayFormat:     types.RelayFormatClaude,
				OriginModelName: "claude-sonnet-4-5",
				UserId:          7,
				StartTime:       time.Now(),
				UsingGroup:      "default",
				UserGroup:       "default",
				IsStream:        false,
				Request:         request,
			}

			apiErr := ClaudeHelper(c, info)
			require.Nil(t, apiErr)
			require.Contains(t, recorder.Body.String(), "msg_nul_chain")
			require.NotEmpty(t, upstreamBody)

			require.NotContains(t, string(upstreamBody), "\x00")
			var decoded map[string]any
			require.NoError(t, common.Unmarshal(upstreamBody, &decoded))
			require.Equal(t, claudeNULWantSystem, decoded["system"])
			messages, ok := decoded["messages"].([]any)
			require.True(t, ok)
			require.Len(t, messages, 2)
			first, ok := messages[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, claudeNULWantFirstMsg, first["content"])
			second, ok := messages[1].(map[string]any)
			require.True(t, ok)
			blocks, ok := second["content"].([]any)
			require.True(t, ok)
			require.Len(t, blocks, 1)
			block, ok := blocks[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, claudeNULWantBlockTxt, block["text"])

			if passThrough {
				// 透传路径原样发出清洗后的 JSON 文本：活动转义保持 \ufffd 转义
				// 形式，raw NUL 落成 U+FFFD 实体字符，字面量 \\u0000 与 \u001f 不动。
				require.Contains(t, string(upstreamBody), `\ufffd`)
				require.Contains(t, string(upstreamBody), "\ufffd")
				require.Contains(t, string(upstreamBody), `\\u0000`)
				require.Contains(t, string(upstreamBody), `\u001f`)
			}
		})
	}
}
