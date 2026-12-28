package common

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/pkg/errors"

	"github.com/gin-gonic/gin"
)

const KeyRequestBody = "key_request_body"
const KeyBodyStorage = "key_body_storage"

const ResponsesOpaqueReplayIngressMaxMB = 768

// CodexLocalResponsesCompactionIngressMaxMB is retained for compatibility
// with callers that used the former local-compaction-only name.
const CodexLocalResponsesCompactionIngressMaxMB = ResponsesOpaqueReplayIngressMaxMB

var ErrRequestBodyTooLarge = errors.New("request body too large")

func IsRequestBodyTooLargeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrRequestBodyTooLarge) {
		return true
	}
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// RequestBodyIngressLimit returns the decompressed limit applied before route
// middleware runs. It must not trust request metadata because this stage runs
// before token authentication. Opaque Responses replay candidates use a
// deferred body wrapper and receive their larger bounded limit only after
// authentication.
func RequestBodyIngressLimit(c *gin.Context) int64 {
	return defaultRequestBodyIngressMaxBytes()
}

func defaultRequestBodyIngressMaxBytes() int64 {
	maxMB := constant.MaxRequestBodyMB
	if maxMB <= 0 {
		maxMB = 32
	}
	return int64(maxMB) << 20
}

func defaultRequestBodyMaxBytes() int64 {
	maxMB := constant.MaxRequestBodyMB
	if maxMB <= 0 {
		maxMB = 128
	}
	return int64(maxMB) << 20
}

func IsCodexLocalResponsesCompactionContext(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	return IsCodexLocalResponsesCompactionRequest(c.Request)
}

func GetRequestBody(c *gin.Context) (io.Seeker, error) {
	// 首先检查是否有 BodyStorage 缓存
	if storage, exists := c.Get(KeyBodyStorage); exists && storage != nil {
		if bs, ok := storage.(BodyStorage); ok {
			if _, err := bs.Seek(0, io.SeekStart); err != nil {
				return nil, fmt.Errorf("%w: failed to seek body storage: %w", ErrRequestBodyStorageUnavailable, err)
			}
			setRequestBodySize(c, bs)
			return bs, nil
		}
	}

	// 检查旧的缓存方式
	cached, exists := c.Get(KeyRequestBody)
	if exists && cached != nil {
		if b, ok := cached.([]byte); ok {
			bs, err := CreateBodyStorage(b)
			if err != nil {
				return nil, err
			}
			c.Set(KeyBodyStorage, bs)
			setRequestBodySize(c, bs)
			return bs, nil
		}
	}

	maxBytes := defaultRequestBodyMaxBytes()
	maxMB := maxBytes >> 20

	contentLength := c.Request.ContentLength

	// 请求体读取必须有截止时间：http.Server 的 ReadHeaderTimeout 只管头部、
	// IdleTimeout 只管请求之间，读完头部后不发送正文的认证连接会一直挂着，
	// 而本路径按 Content-Length 预分配最多 8MiB。超时后读取失败，按普通
	// 请求体错误返回；读完立即清除截止时间，避免影响同连接的下一个请求。
	if bodyReadTimeout := time.Duration(GetEnvOrDefault("REQUEST_BODY_READ_TIMEOUT_SECONDS", 120)) * time.Second; bodyReadTimeout > 0 {
		responseController := http.NewResponseController(c.Writer)
		_ = responseController.SetReadDeadline(time.Now().Add(bodyReadTimeout))
		defer func() { _ = responseController.SetReadDeadline(time.Time{}) }()
	}

	// 使用新的存储系统
	storage, err := CreateBodyStorageFromReader(c.Request.Body, contentLength, maxBytes)
	_ = c.Request.Body.Close()

	if err != nil {
		if IsRequestBodyTooLargeError(err) {
			return nil, errors.Wrap(ErrRequestBodyTooLarge, fmt.Sprintf("request body exceeds %d MB", maxMB))
		}
		return nil, err
	}

	// 缓存存储对象
	c.Set(KeyBodyStorage, storage)
	setRequestBodySize(c, storage)

	return storage, nil
}

func setRequestBodySize(c *gin.Context, storage BodyStorage) {
	if c == nil || storage == nil {
		return
	}
	commonSize := storage.Size()
	if commonSize <= 0 {
		return
	}
	SetContextKey(c, constant.ContextKeyRequestBodySize, commonSize)
}

// GetBodyStorage 获取请求体存储对象（用于需要多次读取的场景）
func GetBodyStorage(c *gin.Context) (BodyStorage, error) {
	seeker, err := GetRequestBody(c)
	if err != nil {
		return nil, err
	}
	bs, ok := seeker.(BodyStorage)
	if !ok {
		return nil, errors.New("unexpected body storage type")
	}
	return bs, nil
}

// CleanupBodyStorage 清理请求体存储（应在请求结束时调用）
func CleanupBodyStorage(c *gin.Context) {
	if storage, exists := c.Get(KeyBodyStorage); exists && storage != nil {
		if bs, ok := storage.(BodyStorage); ok {
			bs.Close()
		}
		c.Set(KeyBodyStorage, nil)
	}
}

func UnmarshalBodyReusable(c *gin.Context, v any) error {
	storage, err := GetBodyStorage(c)
	if err != nil {
		return err
	}
	contentType := c.Request.Header.Get("Content-Type")
	if storage.IsDisk() && strings.HasPrefix(contentType, "application/json") {
		if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
			return fmt.Errorf("%w: failed to seek body storage before decode: %w", ErrRequestBodyStorageUnavailable, seekErr)
		}
		if err := DecodeJson(storage, v); err != nil {
			if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
				return fmt.Errorf("failed to reset request body after JSON decode error: %w (reset error: %v)", err, seekErr)
			}
			c.Request.Body = io.NopCloser(storage)
			return err
		}
		if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
			return fmt.Errorf("%w: failed to seek body storage after decode: %w", ErrRequestBodyStorageUnavailable, seekErr)
		}
		c.Request.Body = io.NopCloser(storage)
		return nil
	}

	requestBody, err := storage.Bytes()
	if err != nil {
		return fmt.Errorf("%w: failed to read cached body storage: %w", ErrRequestBodyStorageUnavailable, err)
	}
	if strings.HasPrefix(contentType, "application/json") {
		err = SanitizeJSONDecodeError(Unmarshal(requestBody, v))
	} else if strings.Contains(contentType, gin.MIMEPOSTForm) {
		err = parseFormData(requestBody, v)
	} else if strings.Contains(contentType, gin.MIMEMultipartPOSTForm) {
		err = parseMultipartFormData(c, requestBody, v)
	} else {
		// skip for now
		// TODO: someday non json request have variant model, we will need to implementation this
	}
	if err != nil {
		return err
	}
	// Reset request body
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		return fmt.Errorf("%w: failed to reset body storage: %w", ErrRequestBodyStorageUnavailable, seekErr)
	}
	c.Request.Body = io.NopCloser(storage)
	return nil
}

func SetContextKey(c *gin.Context, key constant.ContextKey, value any) {
	c.Set(string(key), value)
}

func GetContextKey(c *gin.Context, key constant.ContextKey) (any, bool) {
	return c.Get(string(key))
}

func GetContextKeyString(c *gin.Context, key constant.ContextKey) string {
	return c.GetString(string(key))
}

func GetContextKeyInt(c *gin.Context, key constant.ContextKey) int {
	return c.GetInt(string(key))
}

func GetContextKeyInt64(c *gin.Context, key constant.ContextKey) int64 {
	return c.GetInt64(string(key))
}

func GetContextKeyBool(c *gin.Context, key constant.ContextKey) bool {
	return c.GetBool(string(key))
}

func GetContextKeyStringSlice(c *gin.Context, key constant.ContextKey) []string {
	return c.GetStringSlice(string(key))
}

func GetContextKeyStringMap(c *gin.Context, key constant.ContextKey) map[string]any {
	return c.GetStringMap(string(key))
}

func GetContextKeyTime(c *gin.Context, key constant.ContextKey) time.Time {
	return c.GetTime(string(key))
}

func GetContextKeyType[T any](c *gin.Context, key constant.ContextKey) (T, bool) {
	if value, ok := c.Get(string(key)); ok {
		if v, ok := value.(T); ok {
			return v, true
		}
	}
	var t T
	return t, false
}

// databaseErrorSignatures 是数据库驱动错误的可辨识片段。
// 这些文案只对运维有意义，返回给调用方会泄露表名、列名和数据库文件路径。
var databaseErrorSignatures = []string{
	"unable to open database file",
	"no such table",
	"no such column",
	"SQLSTATE",
	"SQLITE_BUSY",
	"SQLITE_LOCKED",
	"database is locked",
	"Error 1146",
	"Error 1054",
	"Error 1064",
	"Duplicate entry",
	// 连接层错误会带出 DSN、主机与端口（pgx: failed to connect to
	// `user=root database=...` / 10.0.0.5:5432），同样只属于运维侧。
	"failed to connect to `",
	"dial tcp",
	"connection refused",
	"driver: bad connection",
	"server closed the connection unexpectedly",
	"i/o timeout",
	"tls error",
}

// ApiErrorMessage 返回可以安全回写给客户端的错误文案。
// 数据库驱动错误统一替换为固定文案（原始错误仍由调用方写入系统日志）。
func ApiErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	for _, signature := range databaseErrorSignatures {
		if strings.Contains(message, signature) {
			return "服务暂时不可用，请稍后重试"
		}
	}
	return message
}

func ApiError(c *gin.Context, err error) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": ApiErrorMessage(err),
	})
}

func ApiErrorMsg(c *gin.Context, msg string) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": msg,
	})
}

func ApiSuccess(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
}

// ApiErrorI18n returns a translated error message based on the user's language preference
// key is the i18n message key, args is optional template data
func ApiErrorI18n(c *gin.Context, key string, args ...map[string]any) {
	msg := TranslateMessage(c, key, args...)
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": msg,
	})
}

// ApiSuccessI18n returns a translated success message based on the user's language preference
func ApiSuccessI18n(c *gin.Context, key string, data any, args ...map[string]any) {
	msg := TranslateMessage(c, key, args...)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": msg,
		"data":    data,
	})
}

// TranslateMessage is a helper function that calls i18n.T
// This function is defined here to avoid circular imports
// The actual implementation will be set during init
var TranslateMessage func(c *gin.Context, key string, args ...map[string]any) string

func init() {
	// Default implementation that returns the key as-is
	// This will be replaced by i18n.T during i18n initialization
	TranslateMessage = func(c *gin.Context, key string, args ...map[string]any) string {
		c.Header("X-Translate-id", "d5e7afdfc7f03414b941f9c1e7096be9966510e7")
		return key
	}
}

func ParseMultipartFormReusable(c *gin.Context) (*multipart.Form, error) {
	storage, err := GetBodyStorage(c)
	if err != nil {
		return nil, err
	}
	requestBody, err := storage.Bytes()
	if err != nil {
		return nil, err
	}

	// Use the original Content-Type saved on first call to avoid boundary
	// mismatch when callers overwrite c.Request.Header after multipart rebuild.
	var contentType string
	if saved, ok := c.Get("_original_multipart_ct"); ok {
		contentType = saved.(string)
	} else {
		contentType = c.Request.Header.Get("Content-Type")
		c.Set("_original_multipart_ct", contentType)
	}
	boundary, err := parseBoundary(contentType)
	if err != nil {
		return nil, err
	}

	reader := multipart.NewReader(bytes.NewReader(requestBody), boundary)
	form, err := reader.ReadForm(multipartMemoryLimit())
	if err != nil {
		// ReadForm may return a partially populated form together with an error.
		// Remove its temporary files before returning so malformed or oversized
		// multipart requests cannot leak disk storage.
		if form != nil {
			_ = form.RemoveAll()
		}
		return nil, err
	}

	// Reset request body
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		_ = form.RemoveAll()
		return nil, seekErr
	}
	c.Request.Body = io.NopCloser(storage)
	return form, nil
}

func processFormMap(formMap map[string]any, v any) error {
	jsonData, err := Marshal(formMap)
	if err != nil {
		return err
	}

	err = Unmarshal(jsonData, v)
	if err != nil {
		return err
	}

	return nil
}

func parseFormData(data []byte, v any) error {
	values, err := url.ParseQuery(string(data))
	if err != nil {
		return err
	}
	formMap := make(map[string]any)
	for key, vals := range values {
		if len(vals) == 1 {
			formMap[key] = vals[0]
		} else {
			formMap[key] = vals
		}
	}

	return processFormMap(formMap, v)
}

func parseMultipartFormData(c *gin.Context, data []byte, v any) error {
	var contentType string
	if saved, ok := c.Get("_original_multipart_ct"); ok {
		contentType = saved.(string)
	} else {
		contentType = c.Request.Header.Get("Content-Type")
		c.Set("_original_multipart_ct", contentType)
	}
	boundary, err := parseBoundary(contentType)
	if err != nil {
		if errors.Is(err, errBoundaryNotFound) {
			return Unmarshal(data, v) // Fallback to JSON
		}
		return err
	}

	reader := multipart.NewReader(bytes.NewReader(data), boundary)
	form, err := reader.ReadForm(multipartMemoryLimit())
	if err != nil {
		if form != nil {
			_ = form.RemoveAll()
		}
		return err
	}
	defer form.RemoveAll()
	formMap := make(map[string]any)
	for key, vals := range form.Value {
		if len(vals) == 1 {
			formMap[key] = vals[0]
		} else {
			formMap[key] = vals
		}
	}

	return processFormMap(formMap, v)
}

var errBoundaryNotFound = errors.New("multipart boundary not found")

// parseBoundary extracts the multipart boundary from the Content-Type header using mime.ParseMediaType
func parseBoundary(contentType string) (string, error) {
	if contentType == "" {
		return "", errBoundaryNotFound
	}
	// Boundary-UUID / boundary-------xxxxxx
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", err
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return "", errBoundaryNotFound
	}
	return boundary, nil
}

// multipartMemoryLimit returns the configured multipart memory limit in bytes
func multipartMemoryLimit() int64 {
	limitMB := constant.MaxFileDownloadMB
	if limitMB <= 0 {
		limitMB = 32
	}
	return int64(limitMB) << 20
}
