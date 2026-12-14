package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newRedemptionQuotaRouter() *gin.Engine {
	router := gin.New()
	router.POST("/api/redemption", AddRedemption)
	router.PUT("/api/redemption", UpdateRedemption)
	return router
}

func setupRedemptionQuotaTestDB(t *testing.T) {
	t.Helper()
	setupCustomOAuthJWTControllerTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Redemption{}))
}

// 负额度兑换码会从用户余额里扣钱，不是赠额。前端表单的 min(0) 只保护 UI，
// API 必须自己拒绝，否则误填 -1000 就发出一张扣款券。
func TestAddRedemptionRejectsNegativeQuota(t *testing.T) {
	setupRedemptionQuotaTestDB(t)
	router := newRedemptionQuotaRouter()

	body, err := json.Marshal(map[string]any{
		"name":  "negative-quota",
		"count": 1,
		"quota": -1000,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/redemption", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	var payload struct {
		Success bool     `json:"success"`
		Message string   `json:"message"`
		Data    []string `json:"data"`
	}
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &payload))
	require.False(t, payload.Success, "negative quota must be rejected, got %s", resp.Body.String())

	var count int64
	require.NoError(t, model.DB.Model(&model.Redemption{}).Count(&count).Error)
	require.Zero(t, count, "no redemption row may be created for a negative quota")
}

func TestUpdateRedemptionRejectsNegativeQuota(t *testing.T) {
	setupRedemptionQuotaTestDB(t)
	router := newRedemptionQuotaRouter()

	redemption := model.Redemption{
		Name:        "existing",
		Key:         "REDEEM-EXISTING-KEY",
		Quota:       100,
		CreatedTime: 1,
		Status:      1,
	}
	require.NoError(t, model.DB.Create(&redemption).Error)

	body, err := json.Marshal(map[string]any{
		"id":    redemption.Id,
		"name":  "existing",
		"quota": -500,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPut, "/api/redemption", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &payload))
	require.False(t, payload.Success, "negative quota must be rejected, got %s", resp.Body.String())

	var stored model.Redemption
	require.NoError(t, model.DB.First(&stored, redemption.Id).Error)
	require.Equal(t, 100, stored.Quota, "stored quota must be unchanged")
}
