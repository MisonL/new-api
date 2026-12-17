package zhipu

import (
	"bufio"
	"fmt"
	"io"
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

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// https://open.bigmodel.cn/doc/api#chatglm_std
// chatglm_std, chatglm_lite
// https://open.bigmodel.cn/api/paas/v3/model-api/chatglm_std/invoke
// https://open.bigmodel.cn/api/paas/v3/model-api/chatglm_std/sse-invoke

var zhipuTokens sync.Map
var expSeconds int64 = 24 * 3600

// invalidZhipuKeyLogMessage 描述格式错误的 key 但不回显其内容：它可能是
// 用户误粘的其它厂商有效密钥，完整落盘等于把凭据写进日志。
func invalidZhipuKeyLogMessage(apikey string) string {
	return fmt.Sprintf("invalid zhipu key: length=%d masked=%s", len(apikey), common.MaskSensitiveInfo(apikey))
}

func getZhipuToken(apikey string) string {
	data, ok := zhipuTokens.Load(apikey)
	if ok {
		tokenData := data.(zhipuTokenData)
		if time.Now().Before(tokenData.ExpiryTime) {
			return tokenData.Token
		}
	}

	split := strings.Split(apikey, ".")
	if len(split) != 2 {
		common.SysLog(invalidZhipuKeyLogMessage(apikey))
		return ""
	}

	id := split[0]
	secret := split[1]

	expMillis := time.Now().Add(time.Duration(expSeconds)*time.Second).UnixNano() / 1e6
	expiryTime := time.Now().Add(time.Duration(expSeconds) * time.Second)

	timestamp := time.Now().UnixNano() / 1e6

	payload := jwt.MapClaims{
		"api_key":   id,
		"exp":       expMillis,
		"timestamp": timestamp,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, payload)

	token.Header["alg"] = "HS256"
	token.Header["sign_type"] = "SIGN"

	tokenString, err := token.SignedString([]byte(secret))
	if err != nil {
		return ""
	}

	zhipuTokens.Store(apikey, zhipuTokenData{
		Token:      tokenString,
		ExpiryTime: expiryTime,
	})

	return tokenString
}

func requestOpenAI2Zhipu(request dto.GeneralOpenAIRequest) (*ZhipuRequest, error) {
	if err := channel.RejectUnsupportedTextRequestFields(request, "智谱旧版 ChatGLM"); err != nil {
		return nil, err
	}
	if request.MaxTokens != nil || request.MaxCompletionTokens != nil || request.Stop != nil || request.TopK != nil ||
		request.FrequencyPenalty != nil || request.PresencePenalty != nil || request.N != nil || request.StreamOptions != nil ||
		len(request.ExtraBody) > 0 || len(request.WebSearch) > 0 || len(request.EnableSearch) > 0 {
		return nil, fmt.Errorf("request contains options that are not supported by 智谱旧版 ChatGLM")
	}
	messages := make([]ZhipuMessage, 0, len(request.Messages))
	roles := map[string]string{
		"system":    "system",
		"developer": "system",
		"user":      "user",
		"assistant": "assistant",
	}
	seenConversation := false
	for messageIndex, message := range request.Messages {
		role, text, err := channel.OpenAIMessageRoleText(message, "智谱旧版 ChatGLM", roles)
		if err != nil {
			return nil, fmt.Errorf("messages[%d]: %w", messageIndex, err)
		}
		if role == "system" {
			if seenConversation {
				return nil, fmt.Errorf("messages[%d]: system/developer messages must be first for 智谱旧版 ChatGLM", messageIndex)
			}
			messages = append(messages, ZhipuMessage{
				Role:    "system",
				Content: text,
			})
			messages = append(messages, ZhipuMessage{
				Role:    "user",
				Content: "Okay",
			})
		} else {
			messages = append(messages, ZhipuMessage{
				Role:    role,
				Content: text,
			})
			seenConversation = true
		}
	}
	if !seenConversation {
		return nil, fmt.Errorf("at least one user or assistant message is required by 智谱旧版 ChatGLM")
	}
	return &ZhipuRequest{
		Prompt:      messages,
		Temperature: request.Temperature,
		TopP:        request.TopP,
		Incremental: false,
	}, nil
}

func responseZhipu2OpenAI(response *ZhipuResponse) *dto.OpenAITextResponse {
	fullTextResponse := dto.OpenAITextResponse{
		Id:      response.Data.TaskId,
		Object:  "chat.completion",
		Created: common.GetTimestamp(),
		Choices: make([]dto.OpenAITextResponseChoice, 0, len(response.Data.Choices)),
		Usage:   response.Data.Usage,
	}
	for i, choice := range response.Data.Choices {
		openaiChoice := dto.OpenAITextResponseChoice{
			Index: i,
			Message: dto.Message{
				Role:    choice.Role,
				Content: strings.Trim(choice.Content, "\""),
			},
			FinishReason: "",
		}
		if i == len(response.Data.Choices)-1 {
			openaiChoice.FinishReason = "stop"
		}
		fullTextResponse.Choices = append(fullTextResponse.Choices, openaiChoice)
	}
	return &fullTextResponse
}

func streamResponseZhipu2OpenAI(zhipuResponse string) *dto.ChatCompletionsStreamResponse {
	var choice dto.ChatCompletionsStreamResponseChoice
	choice.Delta.SetContentString(zhipuResponse)
	response := dto.ChatCompletionsStreamResponse{
		Object:  "chat.completion.chunk",
		Created: common.GetTimestamp(),
		Model:   "chatglm",
		Choices: []dto.ChatCompletionsStreamResponseChoice{choice},
	}
	return &response
}

func streamMetaResponseZhipu2OpenAI(zhipuResponse *ZhipuStreamMetaResponse) (*dto.ChatCompletionsStreamResponse, *dto.Usage) {
	var choice dto.ChatCompletionsStreamResponseChoice
	choice.Delta.SetContentString("")
	choice.FinishReason = &constant.FinishReasonStop
	response := dto.ChatCompletionsStreamResponse{
		Id:      zhipuResponse.RequestId,
		Object:  "chat.completion.chunk",
		Created: common.GetTimestamp(),
		Model:   "chatglm",
		Choices: []dto.ChatCompletionsStreamResponseChoice{choice},
	}
	return &response, &zhipuResponse.Usage
}

func zhipuStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	var usage *dto.Usage
	sawMeta := false
	// 末尾的 Close 在 c.Stream 之后执行；客户端提前断开或写盘 panic 会跳过它，
	// 而读取协程此时仍挂在 dataChan 的发送上。defer 覆盖所有退出路径。
	defer service.CloseResponseBodyGracefully(resp)
	// 上游发完响应头后静默挂死时，裸 scanner 会永久阻塞在 Scan，请求、
	// 上游连接与渠道并发租约都不释放。把 body 套上空闲超时：超过
	// StreamingTimeout 没有任何字节就关闭底层连接，扫描以错误收尾。
	// Close 幂等，与既有的 CloseResponseBodyGracefully 并存不会双关。
	resp.Body = helper.NewStreamIdleTimeoutBody(resp.Body, helper.StreamingTimeoutDuration())
	defer func() { _ = resp.Body.Close() }()
	scanner := bufio.NewScanner(resp.Body)
	scanner.Split(bufio.ScanLines)
	// 与共享扫描器同一行上限：裸 NewScanner 的 token 上限是 64KiB，上游一帧
	// 超过它就会停在 ErrTooLong，meta 终止事件再也读不到。
	scanner.Buffer(make([]byte, helper.InitialScannerBufferSize), helper.GetScannerBufferSize())
	dataChan := make(chan string)
	metaChan := make(chan string)
	stopChan := make(chan bool)
	errChan := make(chan error, 1)
	done := make(chan struct{})
	defer close(done)
	go func() {
		for scanner.Scan() {
			data := helper.StripLeadingBOM(scanner.Text())
			lines := strings.Split(data, "\n")
			for i, line := range lines {
				if len(line) < 5 {
					continue
				}
				if line[:5] == "data:" {
					select {
					case dataChan <- line[5:]:
					case <-done:
						return
					}
					if i != len(lines)-1 {
						select {
						case dataChan <- "\n":
						case <-done:
							return
						}
					}
				} else if line[:5] == "meta:" {
					select {
					case metaChan <- line[5:]:
					case <-done:
						return
					}
				}
			}
		}
		// 读取失败（ErrTooLong、RST、中途截断）不是正常结束：把错误交给
		// c.Stream 返回，避免把中断当成功记账。
		if err := scanner.Err(); err != nil {
			select {
			case errChan <- err:
			case <-done:
			}
			return
		}
		select {
		case stopChan <- true:
		case <-done:
		}
	}()
	helper.SetEventStreamHeaders(c)
	var streamErr error
	upstreamEnded := false
	c.Stream(func(w io.Writer) bool {
		select {
		case data := <-dataChan:
			response := streamResponseZhipu2OpenAI(data)
			jsonResponse, err := common.Marshal(response)
			if err != nil {
				common.SysLog("error marshalling stream response: " + err.Error())
				return true
			}
			c.Render(-1, &common.CustomEvent{Data: "data: " + string(jsonResponse)})
			helper.RecordStreamFrame(info)
			return true
		case data := <-metaChan:
			var zhipuResponse ZhipuStreamMetaResponse
			err := common.Unmarshal([]byte(data), &zhipuResponse)
			if err != nil {
				common.SysLog("error unmarshalling stream response: " + err.Error())
				return true
			}
			response, zhipuUsage := streamMetaResponseZhipu2OpenAI(&zhipuResponse)
			jsonResponse, err := common.Marshal(response)
			if err != nil {
				common.SysLog("error marshalling stream response: " + err.Error())
				return true
			}
			usage = zhipuUsage
			// meta 事件携带 usage，是智谱流式的终止信号。
			sawMeta = true
			c.Render(-1, &common.CustomEvent{Data: "data: " + string(jsonResponse)})
			helper.RecordStreamFrame(info)
			return true
		case <-stopChan:
			// 上游 EOF 不一定是正常结束：缺 meta 终包时这是截断流。终止帧
			// 必须等 RecordStreamEnd 判定后再写，否则截断流也带着 [DONE]
			// 让客户端误以为收得完整。
			upstreamEnded = true
			return false
		case err := <-errChan:
			upstreamEnded = true
			streamErr = err
			return false
		}
	})
	if !upstreamEnded {
		// c.Stream 提前返回是客户端断开：上游没发完是客户端离开的结果。
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, c.Request.Context().Err())
		return usage, nil
	}
	helper.RecordStreamEnd(c, info, sawMeta && streamErr == nil)
	if streamErr != nil {
		common.SysLog("error reading zhipu stream: " + streamErr.Error())
		if newAPIError := relaycommon.RetryableUpstreamStreamInterruptedError(c, info); newAPIError != nil {
			return usage, newAPIError
		}
		return usage, types.NewError(
			fmt.Errorf("zhipu stream interrupted after content was delivered: %w", streamErr),
			types.ErrorCodeBadResponseBody,
		)
	}
	// 干净 EOF 但缺 meta 终包同样是截断流，不能按成功收尾。
	if newAPIError := relaycommon.UpstreamStreamInterruptedError(c, info); newAPIError != nil {
		return usage, newAPIError
	}
	if sawMeta {
		c.Render(-1, &common.CustomEvent{Data: "data: [DONE]"})
	}
	return usage, nil
}

func zhipuHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	var zhipuResponse ZhipuResponse
	defer service.CloseResponseBodyGracefully(resp)
	responseBody, err := common.ReadAllWithLimit(resp.Body, common.UpstreamJSONResponseLimit)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	err = common.Unmarshal(responseBody, &zhipuResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if !zhipuResponse.Success {
		return nil, types.WithOpenAIError(types.OpenAIError{
			Message: zhipuResponse.Msg,
			Code:    zhipuResponse.Code,
		}, resp.StatusCode)
	}
	fullTextResponse := responseZhipu2OpenAI(&zhipuResponse)
	jsonResponse, err := common.Marshal(fullTextResponse)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(resp.StatusCode)
	_, err = c.Writer.Write(jsonResponse)
	return &fullTextResponse.Usage, nil
}
