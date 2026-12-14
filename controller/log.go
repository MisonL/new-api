package controller

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func GetAllLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	modelNameEmpty := c.Query("model_name_empty") == "true"
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	fastPage := c.Query("fast_page") == "true"
	compact := c.Query("compact") == "true"
	logs, total, err := model.GetAllLogs(logType, startTimestamp, endTimestamp, modelName, modelNameEmpty, username, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), channel, group, requestId, upstreamRequestId, fastPage, compact)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetUserLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userId := c.GetInt("id")
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	modelNameEmpty := c.Query("model_name_empty") == "true"
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	fastPage := c.Query("fast_page") == "true"
	compact := c.Query("compact") == "true"
	logs, total, err := model.GetUserLogs(userId, logType, startTimestamp, endTimestamp, modelName, modelNameEmpty, tokenName, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), group, requestId, upstreamRequestId, fastPage, compact)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
	return
}

// Deprecated: SearchAllLogs 已废弃，前端未使用该接口。
func SearchAllLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "该接口已废弃",
	})
}

// Deprecated: SearchUserLogs 已废弃，前端未使用该接口。
func SearchUserLogs(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": "该接口已废弃",
	})
}

func GetLogByKey(c *gin.Context) {
	tokenId := c.GetInt("token_id")
	if tokenId == 0 {
		c.JSON(200, gin.H{
			"success": false,
			"message": "无效的令牌",
		})
		return
	}
	logs, err := model.GetLogByTokenId(tokenId)
	if err != nil {
		common.SysError("failed to get logs by token: " + err.Error())
		common.ApiError(c, err)
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data":    logs,
	})
}

// LogStatDefaultWindow 是统计接口未传时间窗时的统计范围。没有 created_at 边界的
// SUM 会扫描整张 logs 表，与写路径争抢 IO；30 天覆盖看板与常见对账周期。
const LogStatDefaultWindow = 30 * 24 * time.Hour

// logStatTimeRange 把 HTTP 参数换成统计用的时间窗。参数缺省时补默认窗口，保证
// 聚合带 created_at 边界；显式传入的值原样使用（显式 0 仍表示不设该端边界），
// 结束早于开始按调用方错误处理。
func logStatTimeRange(c *gin.Context) (int64, int64, error) {
	now := time.Now().Unix()
	startParam, endParam := c.Query("start_timestamp"), c.Query("end_timestamp")

	var startTimestamp, endTimestamp int64
	if startParam == "" {
		startTimestamp = now - int64(LogStatDefaultWindow.Seconds())
	} else {
		value, err := strconv.ParseInt(startParam, 10, 64)
		if err != nil {
			return 0, 0, errors.New("start_timestamp must be a Unix timestamp")
		}
		startTimestamp = value
	}
	if endParam == "" {
		endTimestamp = now
	} else {
		value, err := strconv.ParseInt(endParam, 10, 64)
		if err != nil {
			return 0, 0, errors.New("end_timestamp must be a Unix timestamp")
		}
		endTimestamp = value
	}

	if startTimestamp != 0 && endTimestamp != 0 && endTimestamp < startTimestamp {
		return 0, 0, errors.New("end_timestamp must not be earlier than start_timestamp")
	}
	return startTimestamp, endTimestamp, nil
}

func GetLogsStat(c *gin.Context) {
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, endTimestamp, rangeErr := logStatTimeRange(c)
	if rangeErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": rangeErr.Error()})
		return
	}
	tokenName := c.Query("token_name")
	username := c.Query("username")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	stat, statErr := model.SumUsedQuotaByFilterContext(c.Request.Context(), model.LogFilter{
		LogType:           logType,
		StartTimestamp:    startTimestamp,
		EndTimestamp:      endTimestamp,
		ModelName:         modelName,
		Username:          username,
		UsernameLike:      true,
		TokenName:         tokenName,
		Channel:           channel,
		Group:             group,
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
	})
	if statErr != nil {
		common.ApiError(c, statErr)
		return
	}
	//tokenNum := model.SumUsedToken(logType, startTimestamp, endTimestamp, modelName, username, "")
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota":              stat.Quota,
			"rpm":                stat.Rpm,
			"tpm":                stat.Tpm,
			"input_tokens":       stat.InputTokens,
			"cache_read_tokens":  stat.CacheReadTokens,
			"cache_write_tokens": stat.CacheWriteTokens,
			"output_tokens":      stat.OutputTokens,
			"cache_rate":         stat.CacheRate,
		},
	})
	return
}

func GetLogsSelfStat(c *gin.Context) {
	logType, _ := strconv.Atoi(c.Query("type"))
	startTimestamp, endTimestamp, rangeErr := logStatTimeRange(c)
	if rangeErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": rangeErr.Error()})
		return
	}
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	channel, _ := strconv.Atoi(c.Query("channel"))
	group := c.Query("group")
	requestId := c.Query("request_id")
	upstreamRequestId := c.Query("upstream_request_id")
	// 会话里的 username 是登录时的快照：改名或用户名被复用后，同名用户的
	// 历史日志会被混入统计。当前用户 id 已由鉴权写入，必须用它作归属过滤。
	quotaNum, err := model.SumUsedQuotaByFilterContext(c.Request.Context(), model.LogFilter{
		UserId:            c.GetInt("id"),
		LogType:           logType,
		StartTimestamp:    startTimestamp,
		EndTimestamp:      endTimestamp,
		ModelName:         modelName,
		TokenName:         tokenName,
		Channel:           channel,
		Group:             group,
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	//tokenNum := model.SumUsedToken(logType, startTimestamp, endTimestamp, modelName, username, tokenName)
	c.JSON(200, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota":              quotaNum.Quota,
			"rpm":                quotaNum.Rpm,
			"tpm":                quotaNum.Tpm,
			"input_tokens":       quotaNum.InputTokens,
			"cache_read_tokens":  quotaNum.CacheReadTokens,
			"cache_write_tokens": quotaNum.CacheWriteTokens,
			"output_tokens":      quotaNum.OutputTokens,
			"cache_rate":         quotaNum.CacheRate,
			//"token": tokenNum,
		},
	})
	return
}

func DeleteHistoryLogs(c *gin.Context) {
	targetTimestamp, _ := strconv.ParseInt(c.Query("target_timestamp"), 10, 64)
	if targetTimestamp == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "target timestamp is required",
		})
		return
	}
	count, err := model.DeleteOldLog(c.Request.Context(), targetTimestamp, 100)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    count,
	})
	return
}

type BatchDeleteLogsRequest struct {
	LogType           int    `json:"type"`
	StartTimestamp    int64  `json:"start_timestamp"`
	EndTimestamp      int64  `json:"end_timestamp"`
	Username          string `json:"username,omitempty"`
	TokenName         string `json:"token_name,omitempty"`
	ModelName         string `json:"model_name,omitempty"`
	Channel           int    `json:"channel,omitempty"`
	Group             string `json:"group,omitempty"`
	RequestID         string `json:"request_id,omitempty"`
	UpstreamRequestID string `json:"upstream_request_id,omitempty"`
}

type ClearLogPayloadRequest struct {
	ClearRequestContent  bool `json:"clear_request_content"`
	ClearResponseContent bool `json:"clear_response_content"`
}

func DeleteLog(c *gin.Context) {
	logID, _ := strconv.Atoi(c.Param("id"))
	if logID <= 0 {
		common.ApiErrorMsg(c, "invalid log id")
		return
	}
	rowsAffected, err := model.DeleteLogByID(logID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if rowsAffected == 0 {
		common.ApiErrorMsg(c, "log not found")
		return
	}
	common.ApiSuccess(c, gin.H{"deleted": 1})
}

func DeleteUserLog(c *gin.Context) {
	logID, _ := strconv.Atoi(c.Param("id"))
	if logID <= 0 {
		common.ApiErrorMsg(c, "invalid log id")
		return
	}
	if err := model.DeleteUserLogByID(c.GetInt("id"), logID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorMsg(c, "log not found")
			return
		}
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"deleted": 1})
}

func BatchDeleteLogs(c *gin.Context) {
	var req BatchDeleteLogsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "invalid request")
		return
	}
	if !hasScopedLogFilter(req) {
		common.ApiErrorMsg(c, "at least one filter is required")
		return
	}
	count, err := model.DeleteLogsByFilter(c.Request.Context(), model.LogFilter{
		LogType:           req.LogType,
		StartTimestamp:    req.StartTimestamp,
		EndTimestamp:      req.EndTimestamp,
		ModelName:         req.ModelName,
		Username:          req.Username,
		TokenName:         req.TokenName,
		Channel:           req.Channel,
		Group:             req.Group,
		RequestId:         req.RequestID,
		UpstreamRequestId: req.UpstreamRequestID,
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"deleted": count})
}

func BatchDeleteUserLogs(c *gin.Context) {
	var req BatchDeleteLogsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "invalid request")
		return
	}
	if !hasScopedLogFilter(req) {
		common.ApiErrorMsg(c, "at least one filter is required")
		return
	}
	count, err := model.DeleteLogsByFilter(c.Request.Context(), model.LogFilter{
		UserId:            c.GetInt("id"),
		LogType:           req.LogType,
		StartTimestamp:    req.StartTimestamp,
		EndTimestamp:      req.EndTimestamp,
		ModelName:         req.ModelName,
		TokenName:         req.TokenName,
		Channel:           req.Channel,
		Group:             req.Group,
		RequestId:         req.RequestID,
		UpstreamRequestId: req.UpstreamRequestID,
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"deleted": count})
}

func ClearUserLogPayloads(c *gin.Context) {
	var req ClearLogPayloadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "invalid request")
		return
	}
	if !req.ClearRequestContent && !req.ClearResponseContent {
		common.ApiErrorMsg(c, "nothing to clear")
		return
	}
	count, err := model.ClearPayloadAuditFieldsByFilter(c.Request.Context(), model.LogFilter{
		UserId: c.GetInt("id"),
	}, req.ClearRequestContent, req.ClearResponseContent, 200)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"updated": count})
}

func hasScopedLogFilter(req BatchDeleteLogsRequest) bool {
	return req.StartTimestamp != 0 ||
		req.EndTimestamp != 0 ||
		req.Username != "" ||
		req.TokenName != "" ||
		req.ModelName != "" ||
		req.Channel != 0 ||
		req.Group != "" ||
		req.RequestID != "" ||
		req.UpstreamRequestID != "" ||
		req.LogType != 0
}
