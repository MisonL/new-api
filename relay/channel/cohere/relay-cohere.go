package cohere

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

func requestOpenAI2Cohere(textRequest dto.GeneralOpenAIRequest) (*CohereRequest, error) {
	if err := channel.RejectUnsupportedTextRequestFields(textRequest, "Cohere Chat"); err != nil {
		return nil, err
	}
	if textRequest.Temperature != nil || textRequest.TopP != nil || textRequest.TopK != nil ||
		textRequest.FrequencyPenalty != nil || textRequest.PresencePenalty != nil ||
		textRequest.N != nil || textRequest.Stop != nil {
		return nil, fmt.Errorf("sampling or stop options are not supported by Cohere Chat")
	}
	if len(textRequest.Messages) == 0 {
		return nil, fmt.Errorf("at least one message is required by Cohere Chat")
	}

	cohereReq := CohereRequest{
		Model:       textRequest.Model,
		ChatHistory: []ChatHistory{},
		Message:     "",
		Stream:      lo.FromPtrOr(textRequest.Stream, false),
		MaxTokens:   textRequest.GetMaxTokens(),
	}
	if common.CohereSafetySetting != "NONE" {
		cohereReq.SafetyMode = common.CohereSafetySetting
	}
	if cohereReq.MaxTokens == 0 {
		cohereReq.MaxTokens = 4000
	}

	roles := map[string]string{
		"system":    "SYSTEM",
		"developer": "SYSTEM",
		"user":      "USER",
		"assistant": "CHATBOT",
	}
	lastIndex := len(textRequest.Messages) - 1
	for messageIndex, msg := range textRequest.Messages {
		role, text, err := channel.OpenAIMessageRoleText(msg, "Cohere Chat", roles)
		if err != nil {
			return nil, fmt.Errorf("messages[%d]: %w", messageIndex, err)
		}
		if messageIndex == lastIndex {
			if role != "USER" {
				return nil, fmt.Errorf("messages[%d]: final message must have role user for Cohere Chat", messageIndex)
			}
			cohereReq.Message = text
			continue
		}
		cohereReq.ChatHistory = append(cohereReq.ChatHistory, ChatHistory{Role: role, Message: text})
	}

	return &cohereReq, nil
}

func requestConvertRerank2Cohere(rerankRequest dto.RerankRequest) *CohereRerankRequest {
	topN := lo.FromPtrOr(rerankRequest.TopN, 1)
	if topN <= 0 {
		topN = 1
	}
	cohereReq := CohereRerankRequest{
		Query:           rerankRequest.Query,
		Documents:       rerankRequest.Documents,
		Model:           rerankRequest.Model,
		TopN:            topN,
		ReturnDocuments: true,
	}
	return &cohereReq
}

func stopReasonCohere2OpenAI(reason string) string {
	switch reason {
	case "COMPLETE":
		return "stop"
	case "MAX_TOKENS":
		return "max_tokens"
	default:
		return reason
	}
}

func cohereStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	// 这个函数原先没有任何关闭点：正常结束、上游提前断开、写盘 panic 都不关
	// resp.Body，连接一直挂在读循环里。defer 覆盖所有退出路径。
	defer service.CloseResponseBodyGracefully(resp)
	responseId := helper.GetResponseID(c)
	createdTime := common.GetTimestamp()
	usage := &dto.Usage{}
	responseText := ""
	// 上游发完响应头后静默挂死时，裸 scanner 会永久阻塞在 Scan，请求、
	// 上游连接与渠道并发租约都不释放。把 body 套上空闲超时：超过
	// StreamingTimeout 没有任何字节就关闭底层连接，扫描以错误收尾。
	// Close 幂等，与既有的 CloseResponseBodyGracefully 并存不会双关。
	resp.Body = helper.NewStreamIdleTimeoutBody(resp.Body, helper.StreamingTimeoutDuration())
	defer func() { _ = resp.Body.Close() }()
	scanner := bufio.NewScanner(resp.Body)
	// 与共享扫描器同一行上限：裸 NewScanner 的 token 上限是 64KiB，上游一帧
	// 超过它就会停在 ErrTooLong，收尾块 is_finished=true 再也读不到。
	scanner.Buffer(make([]byte, helper.InitialScannerBufferSize), helper.GetScannerBufferSize())
	scanner.Split(func(data []byte, atEOF bool) (advance int, token []byte, err error) {
		if atEOF && len(data) == 0 {
			return 0, nil, nil
		}
		if i := strings.Index(string(data), "\n"); i >= 0 {
			return i + 1, data[0:i], nil
		}
		if atEOF {
			return len(data), data, nil
		}
		return 0, nil, nil
	})
	dataChan := make(chan string)
	stopChan := make(chan bool)
	// 客户端断开时 c.Stream 直接返回，不再消费 dataChan，生产者会永久卡在
	// 无缓冲发送上。done 在 handler 返回时关闭，给生产者一条退出路径。
	done := make(chan struct{})
	defer close(done)
	go func() {
		for scanner.Scan() {
			data := helper.StripLeadingBOM(scanner.Text())
			select {
			case dataChan <- data:
			case <-done:
				return
			}
		}
		select {
		case stopChan <- true:
		case <-done:
		}
	}()
	helper.SetEventStreamHeaders(c)
	isFirst := true
	sawFinished := false
	upstreamEnded := false
	c.Stream(func(w io.Writer) bool {
		select {
		case data := <-dataChan:
			data = strings.TrimSuffix(data, "\r")
			if strings.TrimSpace(data) == "" {
				return true
			}
			var cohereResp CohereResponse
			err := common.Unmarshal([]byte(data), &cohereResp)
			if err != nil {
				common.SysLog("error unmarshalling stream response: " + err.Error())
				return true
			}
			if isFirst {
				isFirst = false
				info.SetFirstResponseTime()
			}
			var openaiResp dto.ChatCompletionsStreamResponse
			openaiResp.Id = responseId
			openaiResp.Created = createdTime
			openaiResp.Object = "chat.completion.chunk"
			openaiResp.Model = info.UpstreamModelName
			if cohereResp.IsFinished {
				// is_finished=true 的收尾块是 Cohere 流式的终止信号。
				sawFinished = true
				finishReason := stopReasonCohere2OpenAI(cohereResp.FinishReason)
				openaiResp.Choices = []dto.ChatCompletionsStreamResponseChoice{
					{
						Delta:        dto.ChatCompletionsStreamResponseChoiceDelta{},
						Index:        0,
						FinishReason: &finishReason,
					},
				}
				if cohereResp.Response != nil {
					usage.PromptTokens = cohereResp.Response.Meta.BilledUnits.InputTokens
					usage.CompletionTokens = cohereResp.Response.Meta.BilledUnits.OutputTokens
				}
			} else {
				openaiResp.Choices = []dto.ChatCompletionsStreamResponseChoice{
					{
						Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
							Role:    "assistant",
							Content: &cohereResp.Text,
						},
						Index: 0,
					},
				}
				responseText += cohereResp.Text
			}
			jsonStr, err := common.Marshal(openaiResp)
			if err != nil {
				common.SysLog("error marshalling stream response: " + err.Error())
				return true
			}
			c.Render(-1, &common.CustomEvent{Data: "data: " + string(jsonStr)})
			helper.RecordStreamFrame(info)
			return true
		case <-stopChan:
			// 上游 EOF 不一定是正常结束：缺 is_finished 时这是截断流。
			// 终止帧等 RecordStreamEnd 判定后再写。
			upstreamEnded = true
			return false
		}
	})
	if !upstreamEnded {
		// c.Stream 提前返回说明客户端先断开了，上游没有发够数据是客户端离开
		// 的结果，不是上游中断：记为 client_gone，不向上抛错误。
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, c.Request.Context().Err())
	} else {
		helper.RecordStreamEnd(c, info, sawFinished)
		if newAPIError := relaycommon.UpstreamStreamInterruptedError(c, info); newAPIError != nil {
			return usage, newAPIError
		}
		if sawFinished {
			c.Render(-1, &common.CustomEvent{Data: "data: [DONE]"})
		}
	}
	if usage.PromptTokens == 0 {
		usage = service.ResponseText2Usage(c, responseText, info.UpstreamModelName, info.GetEstimatePromptTokens())
	}
	return usage, nil
}

func cohereHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	createdTime := common.GetTimestamp()
	defer service.CloseResponseBodyGracefully(resp)
	responseBody, err := common.ReadAllWithLimit(resp.Body, common.UpstreamJSONResponseLimit)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	var cohereResp CohereResponseResult
	err = common.Unmarshal(responseBody, &cohereResp)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	usage := dto.Usage{}
	usage.PromptTokens = cohereResp.Meta.BilledUnits.InputTokens
	usage.CompletionTokens = cohereResp.Meta.BilledUnits.OutputTokens
	usage.TotalTokens = cohereResp.Meta.BilledUnits.InputTokens + cohereResp.Meta.BilledUnits.OutputTokens

	var openaiResp dto.TextResponse
	openaiResp.Id = cohereResp.ResponseId
	openaiResp.Created = createdTime
	openaiResp.Object = "chat.completion"
	openaiResp.Model = info.UpstreamModelName
	openaiResp.Usage = usage

	openaiResp.Choices = []dto.OpenAITextResponseChoice{
		{
			Index:        0,
			Message:      dto.Message{Content: cohereResp.Text, Role: "assistant"},
			FinishReason: stopReasonCohere2OpenAI(cohereResp.FinishReason),
		},
	}

	jsonResponse, err := common.Marshal(openaiResp)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(resp.StatusCode)
	_, _ = c.Writer.Write(jsonResponse)
	return &usage, nil
}

func cohereRerankHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)
	responseBody, err := common.ReadAllWithLimit(resp.Body, common.UpstreamJSONResponseLimit)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	var cohereResp CohereRerankResponseResult
	err = common.Unmarshal(responseBody, &cohereResp)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	usage := dto.Usage{}
	if cohereResp.Meta.BilledUnits.InputTokens == 0 {
		usage.PromptTokens = info.GetEstimatePromptTokens()
		usage.CompletionTokens = 0
		usage.TotalTokens = info.GetEstimatePromptTokens()
	} else {
		usage.PromptTokens = cohereResp.Meta.BilledUnits.InputTokens
		usage.CompletionTokens = cohereResp.Meta.BilledUnits.OutputTokens
		usage.TotalTokens = cohereResp.Meta.BilledUnits.InputTokens + cohereResp.Meta.BilledUnits.OutputTokens
	}

	var rerankResp dto.RerankResponse
	rerankResp.Results = cohereResp.Results
	rerankResp.Usage = usage

	jsonResponse, err := common.Marshal(rerankResp)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(resp.StatusCode)
	_, err = c.Writer.Write(jsonResponse)
	return &usage, nil
}
