package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 上游 llm-metadata 只提供 zh / en / ja 三个 i18n 目录；zh-CN 等中文变体
// 归一到 zh，空 locale 默认 zh（与上游 new-api 一致）。zh-TW 等没有对应
// 目录的值返回 invalid，由调用方显式报错，不能拼出不存在的路径。
func TestNormalizeLocaleMapsToUpstreamDirectories(t *testing.T) {
	cases := map[string]string{
		"":      "zh",
		"zh":    "zh",
		"ZH":    "zh",
		"zh-CN": "zh",
		"zh-cn": "zh",
		"ZH-cn": "zh",
		"en":    "en",
		"EN":    "en",
		"ja":    "ja",
		"zh-TW": "",
		"zh-tw": "",
		"ja-JP": "",
		"fr":    "",
	}
	for input, want := range cases {
		got, ok := normalizeLocale(input)
		require.Equal(t, want, got, "normalizeLocale(%q)", input)
		require.Equal(t, want != "", ok, "normalizeLocale(%q) ok flag", input)
	}
}

// getUpstreamURLs 必须拼到上游实际存在的目录名上。
func TestGetUpstreamURLsUsesExistingLocaleDirectories(t *testing.T) {
	modelsURL, vendorsURL := getUpstreamURLs("zh-CN")
	require.Contains(t, modelsURL, "/api/i18n/zh/newapi/models.json")
	require.Contains(t, vendorsURL, "/api/i18n/zh/newapi/vendors.json")

	modelsURL, _ = getUpstreamURLs("zh")
	require.Contains(t, modelsURL, "/api/i18n/zh/newapi/models.json")

	modelsURL, _ = getUpstreamURLs("en")
	require.Contains(t, modelsURL, "/api/i18n/en/newapi/models.json")

	modelsURL, _ = getUpstreamURLs("ja")
	require.Contains(t, modelsURL, "/api/i18n/ja/newapi/models.json")
}

// 不支持的 locale 必须显式失败：静默回退到无 i18n 的默认 URL 会把英文
// 数据当作所选语言返回，上游原版对同样输入返回 unsupported metadata language。
func TestSyncUpstreamPreviewRejectsUnsupportedLocale(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/models/sync_upstream/preview?locale=zh-TW", nil)

	SyncUpstreamPreview(c)

	require.Contains(t, recorder.Body.String(), `"success":false`)
	require.Contains(t, recorder.Body.String(), "不支持的同步语言")
	require.NotContains(t, recorder.Body.String(), "models_url",
		"an unsupported locale must not fall back to the default catalog URL")
}

func TestSyncUpstreamModelsRejectsUnsupportedLocale(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/models/sync_upstream", strings.NewReader(`{"locale":"zh-TW"}`))
	c.Request.Header.Set("Content-Type", "application/json")

	SyncUpstreamModels(c)

	require.Contains(t, recorder.Body.String(), `"success":false`)
	require.Contains(t, recorder.Body.String(), "不支持的同步语言")
}

type syncProbeModel struct {
	ModelName string `json:"model_name"`
}

func serveJSON(t *testing.T, body string, status int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func fetchProbeEnvelope(t *testing.T, server *httptest.Server) (*upstreamEnvelope[syncProbeModel], error) {
	t.Helper()
	// 每次用新 URL 避免 ETag 缓存把上一次的结果带进来。
	out := &upstreamEnvelope[syncProbeModel]{}
	err := fetchJSON(context.Background(), server.URL+"/models.json", out)
	return out, err
}

// 上游用 HTTP 200 + success:false 表达限流/拒绝。若只看状态码，同步会当作
// "空列表"继续执行并回报成功，运维看到的是成功而不是上游拒绝。
func TestFetchJSONRejectsExplicitSuccessFalse(t *testing.T) {
	server := serveJSON(t, `{"success":false,"message":"rate limited"}`, http.StatusOK)
	_, err := fetchProbeEnvelope(t, server)
	require.Error(t, err, "an explicit success:false envelope must surface as a fetch failure")
}

// 只有 message、没有数据和 success 字段时同样按失败处理。
func TestFetchJSONRejectsMessageOnlyEnvelope(t *testing.T) {
	server := serveJSON(t, `{"message":"service unavailable"}`, http.StatusOK)
	_, err := fetchProbeEnvelope(t, server)
	require.Error(t, err)
}

// 兼容性：不带 success 的静态数据与裸数组必须继续可用。
func TestFetchJSONAcceptsEnvelopeWithoutSuccessField(t *testing.T) {
	server := serveJSON(t, `{"data":[{"model_name":"gpt-4o"}]}`, http.StatusOK)
	out, err := fetchProbeEnvelope(t, server)
	require.NoError(t, err)
	require.Len(t, out.Data, 1)
	require.Equal(t, "gpt-4o", out.Data[0].ModelName)
}

func TestFetchJSONAcceptsBareArray(t *testing.T) {
	server := serveJSON(t, `[{"model_name":"claude-sonnet-5"}]`, http.StatusOK)
	out, err := fetchProbeEnvelope(t, server)
	require.NoError(t, err)
	require.Len(t, out.Data, 1)
	require.Equal(t, "claude-sonnet-5", out.Data[0].ModelName)
}

// 显式 success:true 的空列表是合法结果（上游确实没有模型）。
func TestFetchJSONAcceptsExplicitSuccessTrueEmptyList(t *testing.T) {
	server := serveJSON(t, `{"success":true,"data":[]}`, http.StatusOK)
	out, err := fetchProbeEnvelope(t, server)
	require.NoError(t, err)
	require.Empty(t, out.Data)
}

// success:false 但消息为空同样不能当成成功。
func TestFetchJSONRejectsSuccessFalseWithoutMessage(t *testing.T) {
	server := serveJSON(t, `{"success":false}`, http.StatusOK)
	_, err := fetchProbeEnvelope(t, server)
	require.Error(t, err)
	require.False(t, strings.Contains(err.Error(), "<nil>"))
}

// Model.Insert 会把调用方的零值写回库（先 Create 再用 Updates 覆盖 gorm 的
// default 标签）。同步创建时若不显式给 SyncOfficial=1，模型会以 0 落库，
// 而 0 的语义是"不参与官方同步"——它会立刻被本函数的跳过逻辑排除，之后
// 再也不会被更新，只能人工逐个改回。
func TestModelInsertPersistsSyncOfficialZeroFromStruct(t *testing.T) {
	db := setupHeaderPolicyControllerTestDB(t, &model.Model{}, &model.Vendor{})

	mi := &model.Model{ModelName: "probe-model", Status: 1}
	require.NoError(t, mi.Insert())

	var stored model.Model
	require.NoError(t, db.Where("model_name = ?", "probe-model").First(&stored).Error)
	require.Equal(t, 0, stored.SyncOfficial,
		"precondition: a zero-value struct field is persisted as 0, not replaced by the default tag")
}

// 创建路径必须显式给 SyncOfficial=1。
func TestSyncUpstreamModelsCreatedModelsParticipateInOfficialSync(t *testing.T) {
	db := setupHeaderPolicyControllerTestDB(t, &model.Model{}, &model.Vendor{})
	require.NoError(t, db.AutoMigrate(&model.Model{}, &model.Vendor{}))

	mi := &model.Model{
		ModelName:    "created-by-sync",
		Status:       1,
		SyncOfficial: 1,
	}
	require.NoError(t, mi.Insert())

	var stored model.Model
	require.NoError(t, db.Where("model_name = ?", "created-by-sync").First(&stored).Error)
	require.Equal(t, 1, stored.SyncOfficial,
		"models created by the official sync must stay eligible for future syncs")
}

// Insert 由 Create + Updates 两步组成；第二步失败时此前会把名字记成
// "skipped"，但行已经落库，而且 status/sync_official 停在默认值，之后的
// 缺失模型检查看到它已存在便不再修复。事务版必须整体回滚。
func TestModelInsertWithTxRollsBackWhenStatusWriteFails(t *testing.T) {
	db := setupHeaderPolicyControllerTestDB(t, &model.Model{}, &model.Vendor{})

	require.NoError(t, db.Create(&model.Model{Id: 5001, ModelName: "occupied-id", Status: 1, SyncOfficial: 1}).Error)

	mi := &model.Model{Id: 5001, ModelName: "duplicate-id", Status: 0, SyncOfficial: 1}
	err := db.Transaction(func(tx *gorm.DB) error {
		return mi.InsertWithTx(tx)
	})
	require.Error(t, err, "second statement must fail on the occupied primary key")

	var count int64
	require.NoError(t, db.Model(&model.Model{}).Where("model_name = ?", "duplicate-id").Count(&count).Error)
	require.Zero(t, count, "a failed insert must not leave a half-created row")
}

// 同步创建模型时 vendor 与模型都必须落在事务里：半成品 vendor（Create 成功、
// 后续步骤失败）或半成品模型（状态回写失败）都会让下一次同步把它当成
// "已存在"而不再修复。这里验证事务版 vendor 插入失败时不会留下行。
func TestVendorInsertWithTxRollsBackOnConflict(t *testing.T) {
	db := setupHeaderPolicyControllerTestDB(t, &model.Model{}, &model.Vendor{})
	require.NoError(t, db.Create(&model.Vendor{Id: 7001, Name: "existing-vendor", Status: 1}).Error)

	v := &model.Vendor{Id: 7001, Name: "duplicate-vendor", Status: 1}
	err := db.Transaction(func(tx *gorm.DB) error { return v.InsertWithTx(tx) })
	require.Error(t, err)

	var count int64
	require.NoError(t, db.Model(&model.Vendor{}).Where("name = ?", "duplicate-vendor").Count(&count).Error)
	require.Zero(t, count)
}
