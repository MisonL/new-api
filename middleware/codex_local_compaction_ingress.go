package middleware

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
)

const (
	responsesOpaqueReplayIngressMaxBodyBytes = int64(common.ResponsesOpaqueReplayIngressMaxMB) << 20
	responsesOpaqueReplayIngressMinFreeBytes = 128 << 20
)

type responsesOpaqueReplayIngressStorageOptions struct {
	MaxBodyBytes int64
	MaxDiskBytes int64
	MinFreeBytes int64
}

var responsesOpaqueReplayIngressOptions = responsesOpaqueReplayIngressStorageOptions{
	MaxBodyBytes: responsesOpaqueReplayIngressMaxBodyBytes,
	MinFreeBytes: responsesOpaqueReplayIngressMinFreeBytes,
}

// CodexResponsesOpaqueReplayIngress authenticates first at the router level,
// then decompresses and force-spools Responses requests that may carry opaque
// encrypted state. Local compaction reduction runs before this middleware; all
// other matching requests retain their original bytes for replay.
func CodexResponsesOpaqueReplayIngress() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !common.IsResponsesOpaqueReplayIngressRequest(c.Request) || c.Request.Body == nil {
			c.Next()
			return
		}
		if err := ActivateResponsesOpaqueReplayBody(c); err != nil {
			abortResponsesOpaqueReplayIngress(c, fmt.Errorf("activate Responses opaque replay body: %w", err))
			return
		}

		storage, err := spoolResponsesOpaqueReplayBody(c)
		if err != nil {
			abortResponsesOpaqueReplayIngress(c, err)
			return
		}
		c.Set(common.KeyBodyStorage, storage)
		c.Request.Body = io.NopCloser(storage)
		c.Request.ContentLength = storage.Size()

		// NUL 兼容要在 metadata 扫描之前：扫描的字符串跳读把 raw 控制字符直接当错误，
		// 含 raw NUL 的 Codex turn / compact 请求会在这里就 400，走不到 Distribute 的
		// 清洗。落盘 body 与内存 body 同口径：含 raw NUL 或合法转义都要改写后再扫
		// （只含转义时解码结果是 U+0000，上游同样会拒）；此时 HasOpaqueEncryptedContent
		// 尚未可知，改写是字节级局部替换（只动 NUL 序列，转义替换等长）。
		if err := helper.SanitizeAndLogJSONBody(c); err != nil {
			logger.LogError(c, "NUL sanitization failed before Responses opaque replay metadata scan: "+err.Error())
			abortResponsesOpaqueReplayIngress(c, err)
			return
		}
		storage, err = common.GetBodyStorage(c)
		if err != nil {
			abortResponsesOpaqueReplayIngress(c, err)
			return
		}
		metadata, err := common.ScanResponsesRequestMetadata(storage, storage.Size())
		if err != nil {
			_ = storage.Close()
			abortResponsesOpaqueReplayIngress(c, fmt.Errorf("invalid Responses opaque replay request: %w", err))
			return
		}

		c.Set(common.KeyBodyStorage, storage)
		common.SetResponsesRequestMetadata(c, metadata)
		common.SetContextKey(c, constant.ContextKeyRequestBodySize, storage.Size())
		c.Request.Body = io.NopCloser(storage)
		c.Request.ContentLength = storage.Size()
		c.Request.Header.Set("Content-Length", fmt.Sprintf("%d", storage.Size()))
		c.Request.Header.Del("Content-Encoding")
		c.Next()
	}
}

// CodexLocalResponsesCompactionIngress is retained as a compatibility alias
// for callers that used the former broad opaque replay middleware name.
func CodexLocalResponsesCompactionIngress() gin.HandlerFunc {
	return CodexResponsesOpaqueReplayIngress()
}

func spoolResponsesOpaqueReplayBody(c *gin.Context) (common.BodyStorage, error) {
	if c == nil || c.Request == nil || c.Request.Body == nil {
		return nil, fmt.Errorf("Responses opaque replay request body is required")
	}

	body := c.Request.Body
	defer body.Close()
	contentEncoding := requestBodyContentEncoding(c)
	var decoded io.Reader
	closeDecoded := func() error { return nil }
	if deferred, ok := body.(*deferredResponsesOpaqueReplayBody); ok {
		if !deferred.activated {
			if err := deferred.Activate(c.Writer, responsesOpaqueReplayBodyLimit(c)); err != nil {
				return nil, err
			}
		}
		contentEncoding = deferred.encoding
		decoded = deferred
	} else {
		var err error
		decoded, closeDecoded, err = decodeResponsesOpaqueReplayBody(body, contentEncoding)
		if err != nil {
			return nil, err
		}
	}
	defer closeDecoded()

	options := responsesOpaqueReplayIngressOptions
	if options.MaxDiskBytes <= 0 {
		options.MaxDiskBytes = common.GetDiskCacheMaxSizeBytes()
	}
	expectedBytes := int64(0)
	if (contentEncoding == "" || contentEncoding == "identity") && c.Request.ContentLength > 0 {
		expectedBytes = c.Request.ContentLength
	}
	return common.CreateRequiredDiskBodyStorageFromReaderWithContext(c.Request.Context(), decoded, common.RequiredDiskBodyStorageOptions{
		MaxBytes:      options.MaxBodyBytes,
		MaxDiskBytes:  options.MaxDiskBytes,
		MinFreeBytes:  options.MinFreeBytes,
		ExpectedBytes: expectedBytes,
	})
}

func decodeResponsesOpaqueReplayBody(body io.ReadCloser, contentEncoding string) (io.Reader, func() error, error) {
	switch strings.ToLower(strings.TrimSpace(contentEncoding)) {
	case "", "identity":
		return body, func() error { return nil }, nil
	case "gzip":
		reader, err := gzip.NewReader(body)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid gzip Responses request body: %w", err)
		}
		return reader, reader.Close, nil
	case "br":
		return brotli.NewReader(body), func() error { return nil }, nil
	case "zstd":
		reader, err := zstd.NewReader(body)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid zstd Responses request body: %w", err)
		}
		return reader, func() error {
			reader.Close()
			return nil
		}, nil
	default:
		return nil, nil, fmt.Errorf("unsupported Content-Encoding %q for Responses opaque replay", contentEncoding)
	}
}

func abortResponsesOpaqueReplayIngress(c *gin.Context, err error) {
	statusCode := http.StatusBadRequest
	errorCode := types.ErrorCodeInvalidRequest
	message := "invalid Responses opaque replay request body"
	switch {
	case common.IsRequestBodyTooLargeError(err):
		statusCode = http.StatusRequestEntityTooLarge
		errorCode = types.ErrorCodeReadRequestBodyFailed
		message = "Responses opaque replay request body is too large"
	case errors.Is(err, common.ErrRequiredDiskBodyStorageCapacity),
		errors.Is(err, common.ErrRequiredDiskBodyStorageReserve),
		errors.Is(err, common.ErrRequiredDiskBodyStorageWrite):
		statusCode = http.StatusInsufficientStorage
		errorCode = types.ErrorCodeReadRequestBodyFailed
		message = "Responses opaque replay request storage is unavailable"
	case strings.Contains(errString(err), "requires token authentication"):
		message = "Responses opaque replay body requires token authentication"
	case strings.Contains(errString(err), "unsupported Content-Encoding"):
		// The encoding name is a safe protocol-level diagnostic; the wrapped
		// error must not be exposed because it may contain implementation detail.
		message = "unsupported Content-Encoding for Responses opaque replay"
	}
	abortWithOpenAiMessage(c, statusCode, message, errorCode)
}

// CodexLocalCompactionIngressReduction reduces only the ordinary Responses
// compaction protocol emitted by local Codex. It runs after token auth and
// before Distributor so model selection and subsequent DTO processing never
// need to materialize an oversized replayed history.
func CodexLocalCompactionIngressReduction() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !common.IsCodexLocalResponsesCompactionContext(c) || c.Request.Body == nil {
			c.Next()
			return
		}
		if err := ActivateCodexLocalCompactionBody(c); err != nil {
			abortCodexLocalCompactionIngressReduction(c, fmt.Errorf("activate codex local compaction body: %w", err))
			return
		}

		// 缩减层本身是严格 JSON 解析器（控制字符 <0x20 直接报错），注册在
		// CodexResponsesOpaqueReplayIngress 之前，所以 NUL 清洗要包在喂给缩减的流上：
		// 否则 >32 MiB 的本地 compaction body 含 raw NUL 时在这里就 400，走不到清洗点。
		sanitizing := common.NewJSONNULSanitizingStream(c.Request.Body)
		body, reduced, reductionInfo, err := service.PrepareCodexLocalCompactionIngressRequest(sanitizing)
		_ = c.Request.Body.Close()
		if err != nil {
			abortCodexLocalCompactionIngressReduction(c, err)
			return
		}
		if sanitizing.Changed() {
			// 不复用 KeyBodyStorage：缩减结果才是新的 body，后续入口从 Request.Body
			// 取；置已清洗标记防重复告警，不置扫描完成标记，让后续入口对缩减结果再扫一遍。
			common.SetContextKey(c, constant.ContextKeyRequestBodyNULSanitized, true)
			helper.LogJSONBodyNULWarn(c)
		}

		common.SetContextKey(c, constant.ContextKeyRequestBodySize, int64(len(body)))
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		c.Request.ContentLength = int64(len(body))
		c.Request.Header.Set("Content-Length", fmt.Sprintf("%d", len(body)))

		if reduced {
			common.SetContextKey(c, constant.ContextKeyResponsesCodexLocalCompactionIngressReduced, true)
			common.SetContextKey(c, constant.ContextKeyResponsesCodexLocalCompactionIngressOriginalBodyBytes, reductionInfo.OriginalRequestBytes)
			common.SetContextKey(c, constant.ContextKeyResponsesCodexLocalCompactionIngressReducedBodyBytes, int64(len(body)))
			common.SetContextKey(c, constant.ContextKeyResponsesCodexLocalCompactionIngressInputItems, reductionInfo.InputItemCount)
			common.SetContextKey(c, constant.ContextKeyResponsesCodexLocalCompactionBodyReductionSource, "ingress_preemptive_size")
			common.SysLog(fmt.Sprintf(
				"codex local compaction ingress reduction completed: original_request_bytes=%d reduced_request_bytes=%d original_input_bytes=%d input_items=%d visible_parts=%d visible_input_truncated=%t embedded_media_omitted=%t tool_payload_omitted=%t",
				reductionInfo.OriginalRequestBytes,
				len(body),
				reductionInfo.OriginalInputBytes,
				reductionInfo.InputItemCount,
				reductionInfo.VisiblePartCount,
				reductionInfo.VisibleInputTruncated,
				reductionInfo.EmbeddedMediaOmitted,
				reductionInfo.ToolPayloadOmitted,
			))
		}
		c.Next()
	}
}

func abortCodexLocalCompactionIngressReduction(c *gin.Context, err error) {
	statusCode := http.StatusBadRequest
	errorCode := types.ErrorCodeInvalidRequest
	message := "invalid Codex local compaction request body"
	if errors.Is(err, service.ErrCodexLocalCompactionIngressValueTooLarge) ||
		errors.Is(err, service.ErrCodexLocalCompactionOpaqueEncryptedReplay) ||
		common.IsRequestBodyTooLargeError(err) {
		switch {
		case errors.Is(err, service.ErrCodexLocalCompactionOpaqueEncryptedReplay):
			message = "opaque encrypted_content cannot be safely reduced"
		case errors.Is(err, service.ErrCodexLocalCompactionIngressValueTooLarge):
			message = "input item exceeds the allowed size"
		default:
			message = "Codex local compaction request body is too large"
		}
		statusCode = http.StatusRequestEntityTooLarge
		errorCode = types.ErrorCodeReadRequestBodyFailed
	}
	abortWithOpenAiMessage(c, statusCode, message, errorCode)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
