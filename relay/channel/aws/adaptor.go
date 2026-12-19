package aws

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/relay/channel/claude"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/pkg/errors"

	"github.com/gin-gonic/gin"
)

type ClientMode int

const (
	ClientModeApiKey ClientMode = iota + 1
	ClientModeAKSK
)

type Adaptor struct {
	ClientMode    ClientMode
	AwsClient     *bedrockruntime.Client
	AwsModelId    string
	AwsReq        any
	AwsResp       any
	IsNova        bool
	RequestFormat types.RelayFormat
}

func (a *Adaptor) ConvertGeminiRequest(*gin.Context, *relaycommon.RelayInfo, *dto.GeminiChatRequest) (any, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	claudeAdaptor := claude.Adaptor{}
	if _, err := claudeAdaptor.ConvertClaudeRequest(c, info, request); err != nil {
		return nil, err
	}
	for i, message := range request.Messages {
		updated := false
		if !message.IsStringContent() {
			content, err := message.ParseContent()
			if err != nil {
				return nil, errors.Wrap(err, "failed to parse message content")
			}
			for i2, mediaMessage := range content {
				if mediaMessage.Source != nil {
					if mediaMessage.Source.Type == "url" {
						// 使用统一的文件服务获取图片数据
						source := types.NewURLFileSource(mediaMessage.Source.Url)
						base64Data, mimeType, err := service.GetBase64Data(c, source, "formatting image for Claude")
						if err != nil {
							return nil, fmt.Errorf("get file base64 from url failed: %s", err.Error())
						}
						mediaMessage.Source.MediaType = mimeType
						mediaMessage.Source.Data = base64Data
						mediaMessage.Source.Url = ""
						mediaMessage.Source.Type = "base64"
						content[i2] = mediaMessage
						updated = true
					}
				}
			}
			if updated {
				message.SetContent(content)
			}
		}
		if updated {
			request.Messages[i] = message
		}
	}
	return request, nil
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
	a.ClientMode = ClientModeAKSK
	a.RequestFormat = types.RelayFormatOpenAI
	if info == nil {
		return
	}
	if info.ChannelOtherSettings.AwsKeyType == dto.AwsKeyTypeApiKey {
		a.ClientMode = ClientModeApiKey
	}
	if info.RelayFormat != "" {
		a.RequestFormat = info.RelayFormat
	}
	a.IsNova = isNovaModel(getAwsModelID(info.UpstreamModelName))
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	if info == nil || info.ChannelMeta == nil {
		return "", errors.New("AWS relay info or channel metadata is nil")
	}
	if a.ClientMode == 0 {
		a.Init(info)
	}
	if info.ChannelOtherSettings.AwsKeyType == dto.AwsKeyTypeApiKey {
		awsModelId := getAwsModelID(info.UpstreamModelName)
		a.ClientMode = ClientModeApiKey
		awsSecret := strings.SplitN(info.ApiKey, "|", 2)
		if len(awsSecret) != 2 {
			return "", errors.New("invalid aws api key, should be in format of <api-key>|<region>")
		}
		endpoint := "converse"
		if info.IsStream {
			endpoint = "converse-stream"
		}
		return fmt.Sprintf("https://bedrock-runtime.%s.amazonaws.com/model/%s/%s", awsSecret[1], awsModelId, endpoint), nil
	} else {
		a.ClientMode = ClientModeAKSK
		return "", nil
	}
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	if info == nil || info.ChannelMeta == nil {
		return errors.New("AWS relay info or channel metadata is nil")
	}
	if req == nil {
		return errors.New("AWS request headers are nil")
	}
	if c == nil || c.Request == nil {
		return errors.New("AWS request context is nil")
	}
	claude.CommonClaudeHeadersOperation(c, req, info)
	if a.ClientMode == ClientModeApiKey {
		awsSecret := strings.SplitN(info.ApiKey, "|", 2)
		if len(awsSecret) != 2 || strings.TrimSpace(awsSecret[0]) == "" {
			return errors.New("invalid aws api key, should be in format of <api-key>|<region>")
		}
		req.Set("Authorization", "Bearer "+awsSecret[0])
	}
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	if a.ClientMode == 0 {
		a.Init(info)
	}
	if a.ClientMode == ClientModeApiKey {
		// Converse conversion runs after RemoveDisabledFields and ParamOverride
		// in doAwsClientRequest so AWS receives the final request shape.
		return request, nil
	}
	// 检查是否为Nova模型
	if isNovaModel(request.Model) {
		novaReq, err := convertToNovaRequest(request)
		if err != nil {
			return nil, err
		}
		a.IsNova = true
		return novaReq, nil
	}

	// 原有的Claude模型处理逻辑
	result, err := service.ConvertRequest(c, info, types.RelayFormatClaude, request)
	if err != nil {
		return nil, errors.Wrap(err, "failed to convert openai request to claude request")
	}
	claudeReq, ok := result.Value.(*dto.ClaudeRequest)
	if !ok {
		return nil, fmt.Errorf("expected Anthropic Messages request, got %T", result.Value)
	}
	info.UpstreamModelName = claudeReq.Model
	return claudeReq, nil
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, fmt.Errorf("%w: OpenAI rerank requests cannot be served by the AWS Bedrock channel protocol", service.ErrProtocolConversionUnsupported)
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	// TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	if a.ClientMode == 0 {
		a.Init(info)
	}
	return doAwsClientRequest(c, info, a, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	if a == nil || info == nil || info.ChannelMeta == nil {
		return nil, types.NewError(errors.New("AWS response context is incomplete"), types.ErrorCodeBadResponseBody)
	}
	if a.ClientMode == ClientModeApiKey {
		if info.IsStream {
			err, usage = converseStreamHandler(c, info, a)
		} else {
			err, usage = converseHandler(c, info, a)
		}
	} else {
		if a.IsNova {
			// Nova 在 AKSK 模式下只有 InvokeModel（非流式）实现。此前先看
			// IsStream 才分派，stream:true 的请求也落到非流式 handler，向
			// SSE 客户端写出一个 application/json 体：客户端解析失败、渠道
			// 侧却记为成功。静默降级不可接受，显式失败让上层按错误处理。
			if info.IsStream {
				return nil, types.NewErrorWithStatusCode(
					errors.New("aws nova models do not support streaming on this channel"),
					types.ErrorCodeInvalidRequest,
					http.StatusNotImplemented,
					types.ErrOptionWithSkipRetry(),
				)
			}
			err, usage = handleNovaRequest(c, info, a)
		} else {
			if info.IsStream {
				err, usage = awsStreamHandler(c, info, a)
			} else {
				err, usage = awsHandler(c, info, a)
			}
		}
	}
	return
}

func (a *Adaptor) GetModelList() (models []string) {
	for n := range awsModelIDMap {
		models = append(models, n)
	}

	return
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}
