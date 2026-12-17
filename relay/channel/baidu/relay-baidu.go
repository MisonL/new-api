package baidu

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
)

// https://cloud.baidu.com/doc/WENXINWORKSHOP/s/flfmc9do2

var baiduTokenStore sync.Map

func requestOpenAI2Baidu(request dto.GeneralOpenAIRequest) (*BaiduChatRequest, error) {
	if err := channel.RejectUnsupportedTextRequestFields(request, "Baidu Chat"); err != nil {
		return nil, err
	}
	if request.TopK != nil || request.PresencePenalty != nil || request.Stop != nil || request.N != nil ||
		request.Seed != nil || request.StreamOptions != nil || len(request.ExtraBody) > 0 || len(request.WebSearch) > 0 ||
		len(request.EnableSearch) > 0 {
		return nil, fmt.Errorf("request contains options that are not supported by Baidu Chat")
	}
	baiduRequest := BaiduChatRequest{
		Temperature:    request.Temperature,
		TopP:           request.TopP,
		PenaltyScore:   lo.FromPtrOr(request.FrequencyPenalty, 0),
		Stream:         lo.FromPtrOr(request.Stream, false),
		DisableSearch:  false,
		EnableCitation: false,
		UserId:         request.User,
	}
	if request.GetMaxTokens() != 0 {
		maxTokens := int(request.GetMaxTokens())
		if request.GetMaxTokens() == 1 {
			maxTokens = 2
		}
		baiduRequest.MaxOutputTokens = &maxTokens
	}
	roles := map[string]string{
		"system":    "system",
		"developer": "system",
		"user":      "user",
		"assistant": "assistant",
	}
	seenConversation := false
	var systemParts []string
	for messageIndex, message := range request.Messages {
		role, text, err := channel.OpenAIMessageRoleText(message, "Baidu Chat", roles)
		if err != nil {
			return nil, fmt.Errorf("messages[%d]: %w", messageIndex, err)
		}
		if role == "system" {
			if seenConversation {
				return nil, fmt.Errorf("messages[%d]: system/developer messages must precede conversation messages for Baidu Chat", messageIndex)
			}
			systemParts = append(systemParts, text)
			continue
		}
		seenConversation = true
		baiduRequest.Messages = append(baiduRequest.Messages, BaiduMessage{Role: role, Content: text})
	}
	baiduRequest.System = strings.Join(systemParts, "\n")
	return &baiduRequest, nil
}

func responseBaidu2OpenAI(response *BaiduChatResponse) *dto.OpenAITextResponse {
	choice := dto.OpenAITextResponseChoice{
		Index: 0,
		Message: dto.Message{
			Role:    "assistant",
			Content: response.Result,
		},
		FinishReason: "stop",
	}
	fullTextResponse := dto.OpenAITextResponse{
		Id:      response.Id,
		Object:  "chat.completion",
		Created: response.Created,
		Choices: []dto.OpenAITextResponseChoice{choice},
		Usage:   response.Usage,
	}
	return &fullTextResponse
}

func streamResponseBaidu2OpenAI(baiduResponse *BaiduChatStreamResponse) *dto.ChatCompletionsStreamResponse {
	var choice dto.ChatCompletionsStreamResponseChoice
	choice.Delta.SetContentString(baiduResponse.Result)
	if baiduResponse.IsEnd {
		choice.FinishReason = &constant.FinishReasonStop
	}
	response := dto.ChatCompletionsStreamResponse{
		Id:      baiduResponse.Id,
		Object:  "chat.completion.chunk",
		Created: baiduResponse.Created,
		Model:   "ernie-bot",
		Choices: []dto.ChatCompletionsStreamResponseChoice{choice},
	}
	return &response
}

func embeddingRequestOpenAI2Baidu(request dto.EmbeddingRequest) *BaiduEmbeddingRequest {
	return &BaiduEmbeddingRequest{
		Input: request.ParseInput(),
	}
}

func embeddingResponseBaidu2OpenAI(response *BaiduEmbeddingResponse) *dto.OpenAIEmbeddingResponse {
	openAIEmbeddingResponse := dto.OpenAIEmbeddingResponse{
		Object: "list",
		Data:   make([]dto.OpenAIEmbeddingResponseItem, 0, len(response.Data)),
		Model:  "baidu-embedding",
		Usage:  response.Usage,
	}
	for _, item := range response.Data {
		openAIEmbeddingResponse.Data = append(openAIEmbeddingResponse.Data, dto.OpenAIEmbeddingResponseItem{
			Object:    item.Object,
			Index:     item.Index,
			Embedding: item.Embedding,
		})
	}
	return &openAIEmbeddingResponse
}

func baiduStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*types.NewAPIError, *dto.Usage) {
	usage := &dto.Usage{}
	var streamErr *types.NewAPIError
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var baiduResponse BaiduChatStreamResponse
		if err := common.Unmarshal([]byte(data), &baiduResponse); err != nil {
			common.SysLog("error unmarshalling stream response: " + err.Error())
			sr.Error(err)
			return
		}
		// 文心协议把 mid-stream失败也放进200的SSE帧：error_msg 带原因
		//（配额、安全审核等），与非流式 baiduHandler 同一判定。原先只看
		// Result/is_end：错误帧被转成空内容分片照常下发，整条流按成功
		// 收尾，客户端拿到200空回复、计费按估算文本结算。错误帧必须
		// 停止流并上抛，让重试判定与渠道健康看到真实失败。
		if baiduResponse.ErrorMsg != "" {
			streamErr = types.NewOpenAIError(
				fmt.Errorf("baidu stream error_code=%d: %s", baiduResponse.ErrorCode, baiduResponse.ErrorMsg),
				types.ErrorCodeBadResponseBody, http.StatusBadGateway)
			sr.Stop(streamErr)
			return
		}
		if baiduResponse.Usage.TotalTokens != 0 {
			usage.TotalTokens = baiduResponse.Usage.TotalTokens
			usage.PromptTokens = baiduResponse.Usage.PromptTokens
			usage.CompletionTokens = baiduResponse.Usage.TotalTokens - baiduResponse.Usage.PromptTokens
		}
		response := streamResponseBaidu2OpenAI(&baiduResponse)
		if err := helper.ObjectData(c, response); err != nil {
			common.SysLog("error sending stream response: " + err.Error())
			sr.Error(err)
		}
		// 文心协议以 is_end=true 收尾，从不发送 [DONE]。不显式记录正常结束，
		// 共享扫描器会把每条健康流判成 upstream_interrupted，渠道健康探针
		// 永远无法标记成功。用 MarkDone 而不是 Done：终止分片之后仍可能
		// 跟随一条仅带 usage 的分片，提前停止会漏计用量。
		if baiduResponse.IsEnd {
			sr.MarkDone()
		}
	})
	service.CloseResponseBodyGracefully(resp)
	if streamErr != nil {
		return streamErr, usage
	}
	// 自管扫描器的空闲超时/扫描错误此前不产生错误：截断流被成功收尾，
	// 客户端拿到半截回复。与其它渠道同口径返回中继错误。
	if newAPIError := relaycommon.UpstreamStreamInterruptedError(c, info); newAPIError != nil {
		return newAPIError, usage
	}
	return nil, usage
}

func baiduHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*types.NewAPIError, *dto.Usage) {
	var baiduResponse BaiduChatResponse
	defer service.CloseResponseBodyGracefully(resp)
	responseBody, err := common.ReadAllWithLimit(resp.Body, common.UpstreamJSONResponseLimit)
	if err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody), nil
	}
	err = common.Unmarshal(responseBody, &baiduResponse)
	if err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody), nil
	}
	if baiduResponse.ErrorMsg != "" {
		return types.NewError(fmt.Errorf("%s", baiduResponse.ErrorMsg), types.ErrorCodeBadResponseBody), nil
	}
	fullTextResponse := responseBaidu2OpenAI(&baiduResponse)
	jsonResponse, err := common.Marshal(fullTextResponse)
	if err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody), nil
	}
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(resp.StatusCode)
	_, err = c.Writer.Write(jsonResponse)
	return nil, &fullTextResponse.Usage
}

func baiduEmbeddingHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*types.NewAPIError, *dto.Usage) {
	var baiduResponse BaiduEmbeddingResponse
	defer service.CloseResponseBodyGracefully(resp)
	responseBody, err := common.ReadAllWithLimit(resp.Body, common.UpstreamJSONResponseLimit)
	if err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody), nil
	}
	err = common.Unmarshal(responseBody, &baiduResponse)
	if err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody), nil
	}
	if baiduResponse.ErrorMsg != "" {
		return types.NewError(fmt.Errorf("%s", baiduResponse.ErrorMsg), types.ErrorCodeBadResponseBody), nil
	}
	fullTextResponse := embeddingResponseBaidu2OpenAI(&baiduResponse)
	jsonResponse, err := common.Marshal(fullTextResponse)
	if err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody), nil
	}
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(resp.StatusCode)
	_, err = c.Writer.Write(jsonResponse)
	return nil, &fullTextResponse.Usage
}

// baiduTokenRefreshing 记录进行中的后台刷新：过期窗口内每个请求都无条件
// 起协程会让高流量下的刷新 POST 打向第三方堆成风暴，同一 apiKey 只保留一个。
var baiduTokenRefreshing sync.Map // apiKey -> struct{}

// startBaiduTokenRefresh 按 apiKey 去重地调度一次后台刷新。refresh 由调用方
// 注入以便测试；生产传入 getBaiduAccessTokenHelper。
func startBaiduTokenRefresh(apiKey string, refresh func()) {
	if _, loaded := baiduTokenRefreshing.LoadOrStore(apiKey, struct{}{}); loaded {
		return
	}
	go func() {
		defer baiduTokenRefreshing.Delete(apiKey)
		refresh()
	}()
}

// baiduTokenColdInit 对「缓存未命中」的首次取 token 做单飞：N 个并发冷启动
// 请求只向第三方发一次授权请求，其余等待同一结果。后台刷新去重由
// baiduTokenRefreshing 负责，这条路径此前没有去重。
var baiduTokenColdInit sync.Map // apiKey -> *baiduTokenColdEntry

type baiduTokenColdEntry struct {
	once  sync.Once
	token string
	err   error
}

// baiduColdFetch 供测试注入。
var baiduColdFetch = getBaiduAccessTokenHelper

func fetchBaiduAccessTokenCold(apiKey string) (string, error) {
	value, _ := baiduTokenColdInit.LoadOrStore(apiKey, &baiduTokenColdEntry{})
	entry := value.(*baiduTokenColdEntry)
	entry.once.Do(func() {
		accessToken, err := baiduColdFetch(apiKey)
		switch {
		case err != nil:
			entry.err = err
		case accessToken == nil:
			entry.err = errors.New("getBaiduAccessToken return a nil token")
		default:
			entry.token = accessToken.AccessToken
		}
		baiduTokenColdInit.Delete(apiKey)
	})
	return entry.token, entry.err
}

func getBaiduAccessToken(apiKey string) (string, error) {
	if val, ok := baiduTokenStore.Load(apiKey); ok {
		var accessToken BaiduAccessToken
		if accessToken, ok = val.(BaiduAccessToken); ok {
			// soon this will expire
			if time.Now().Add(time.Hour).After(accessToken.ExpiresAt) {
				startBaiduTokenRefresh(apiKey, func() {
					_, _ = getBaiduAccessTokenHelper(apiKey)
				})
			}
			return accessToken.AccessToken, nil
		}
	}
	return fetchBaiduAccessTokenCold(apiKey)
}

func getBaiduAccessTokenHelper(apiKey string) (*BaiduAccessToken, error) {
	parts := strings.Split(apiKey, "|")
	if len(parts) != 2 {
		return nil, errors.New("invalid baidu apikey")
	}
	// 刷新请求必须有整体时限：共享 client 在 RELAY_TIMEOUT=0 时没有超时，
	// 第三方端点挂住会让这次刷新（及等它的协程）无限期滞留。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("https://aip.baidubce.com/oauth/2.0/token?grant_type=client_credentials&client_id=%s&client_secret=%s",
		parts[0], parts[1]), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Accept", "application/json")
	res, err := service.GetHttpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	var accessToken BaiduAccessToken
	err = common.DecodeJson(res.Body, &accessToken)
	if err != nil {
		return nil, err
	}
	if accessToken.Error != "" {
		return nil, errors.New(accessToken.Error + ": " + accessToken.ErrorDescription)
	}
	if accessToken.AccessToken == "" {
		return nil, errors.New("getBaiduAccessTokenHelper get empty access token")
	}
	accessToken.ExpiresAt = time.Now().Add(time.Duration(accessToken.ExpiresIn) * time.Second)
	baiduTokenStore.Store(apiKey, accessToken)
	return &accessToken, nil
}
