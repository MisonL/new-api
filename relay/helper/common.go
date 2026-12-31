package helper

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// FlushWriter flushes the current HTTP response writer when streaming data.
func FlushWriter(c *gin.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("flush panic recovered: %v", r)
		}
	}()

	if c == nil || c.Writer == nil {
		return nil
	}

	if c.Request != nil && c.Request.Context().Err() != nil {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return errors.New("streaming error: flusher not found")
	}

	flusher.Flush()
	return nil
}

// ResetEventStreamHeaders undoes SetEventStreamHeaders for a request that never
// produced an SSE frame. doRequestWithClient sets the SSE headers as soon as a
// stream is attempted, so an upstream that fails before the first frame leaves
// the response claiming text/event-stream while the error handler writes a JSON
// body. gin only fills Content-Type when the header is empty, so it has to be
// removed explicitly.
func ResetEventStreamHeaders(c *gin.Context) {
	if c == nil {
		return
	}
	header := c.Writer.Header()
	header.Del("Content-Type")
	header.Del("Cache-Control")
	header.Del("Connection")
	header.Del("Transfer-Encoding")
	header.Del("X-Accel-Buffering")
	// Clear the marker so a later SetEventStreamHeaders call, which a real SSE
	// error frame still needs, is not suppressed.
	c.Set("event_stream_headers_set", false)
}

// SetEventStreamHeaders writes SSE headers once for the current response.
func SetEventStreamHeaders(c *gin.Context) {
	// 检查是否已经设置过头部。ResetEventStreamHeaders clears the flag to false
	// rather than deleting it, so the value -- not just its presence -- decides.
	if set, exists := c.Get("event_stream_headers_set"); exists {
		if alreadySet, ok := set.(bool); !ok || alreadySet {
			return
		}
	}

	// 设置标志，表示头部已经设置过
	c.Set("event_stream_headers_set", true)

	// 心跳字节计数器必须在 startPingKeepAlive 起 goroutine 之前装好：ping 路径
	// 只对 atomic 做累加，不写 c.Keys，否则与主 goroutine 的 context 读写竞争。
	if _, installed := common.GetContextKey(c, constant.ContextKeyStreamKeepAlivePingBytes); !installed {
		common.SetContextKey(c, constant.ContextKeyStreamKeepAlivePingBytes, new(atomic.Int64))
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("Transfer-Encoding", "chunked")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
}

type peekReadCloser struct {
	*bufio.Reader
	io.Closer
}

// ShouldTreatAsEventStream inspects mislabelled upstream responses.
// Some upstreams return a JSON body but mark the response as text/event-stream,
// and others do the reverse. For a non-stream request the body prefix decides:
// a `{`/`[` prefix is JSON, `data:`/`event:`/`:` is SSE. Only when the prefix
// cannot be told apart (empty or opaque body) does the declared Content-Type
// decide, so normal non-SSE responses keep their existing path.
func ShouldTreatAsEventStream(resp *http.Response, requestedStream bool) bool {
	if requestedStream || resp == nil {
		return requestedStream
	}
	declaredSSE := strings.HasPrefix(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))), "text/event-stream")
	if resp.Body == nil {
		return declaredSSE
	}

	reader := bufio.NewReader(resp.Body)
	resp.Body = &peekReadCloser{Reader: reader, Closer: resp.Body}

	peek, err := reader.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return declaredSSE
	}

	// BOM 只可能出现在流开头，且不在 TrimLeft 的空白集里；不剥离会让
	// 低于 512 字节的纯 SSE 体被判成非流。
	trimmed := bytes.TrimPrefix(peek, []byte("\xef\xbb\xbf"))
	trimmed = bytes.TrimLeft(trimmed, " \t\r\n")
	if len(trimmed) == 0 {
		return declaredSSE
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return false
	}
	if bytes.HasPrefix(trimmed, []byte("data:")) || bytes.HasPrefix(trimmed, []byte("event:")) || trimmed[0] == ':' {
		return true
	}
	return declaredSSE
}

// ClaudeData writes a Claude SSE event with a JSON payload.
func ClaudeData(c *gin.Context, resp dto.ClaudeResponse) error {
	jsonData, err := common.Marshal(resp)
	if err != nil {
		common.SysError("error marshalling stream response: " + err.Error())
	} else {
		service.MarkResponsesBootstrapPayloadStarted(c)
		c.Render(-1, &common.CustomEvent{Data: fmt.Sprintf("event: %s\n", resp.Type)})
		c.Render(-1, &common.CustomEvent{Data: "data: " + string(jsonData)})
	}
	_ = FlushWriter(c)
	return nil
}

// ClaudeChunkData writes a Claude SSE event with a raw data payload.
func ClaudeChunkData(c *gin.Context, resp dto.ClaudeResponse, data string) {
	service.MarkResponsesBootstrapPayloadStarted(c)
	c.Render(-1, &common.CustomEvent{Data: fmt.Sprintf("event: %s\n", resp.Type)})
	c.Render(-1, &common.CustomEvent{Data: fmt.Sprintf("data: %s\n", data)})
	_ = FlushWriter(c)
}

// ResponseChunkData writes a responses-stream SSE event with a raw payload.
func ResponseChunkData(c *gin.Context, resp dto.ResponsesStreamResponse, data string) {
	service.MarkResponsesBootstrapPayloadStarted(c)
	c.Render(-1, &common.CustomEvent{Data: fmt.Sprintf("event: %s\n", resp.Type)})
	c.Render(-1, &common.CustomEvent{Data: fmt.Sprintf("data: %s", data)})
	_ = FlushWriter(c)
}

// ResponseChunkDataChecked 与 ResponseChunkData 相同，但把 flush 的错误交给
// 调用方。缓冲型调用方（如 responses-via-chat 的前导帧）需要知道写入是否
// 真的完成，否则请求已取消时失败会被当成已下发。gin 的 Render 没有返回值，
// 可观察的失败信号就是 flush（请求已取消或 writer 不支持流式）。
func ResponseChunkDataChecked(c *gin.Context, resp dto.ResponsesStreamResponse, data string) error {
	if c == nil || c.Writer == nil {
		return errors.New("context or writer is nil")
	}
	service.MarkResponsesBootstrapPayloadStarted(c)
	c.Render(-1, &common.CustomEvent{Data: fmt.Sprintf("event: %s\n", resp.Type)})
	c.Render(-1, &common.CustomEvent{Data: fmt.Sprintf("data: %s", data)})
	return FlushWriter(c)
}

// StringData writes a standard OpenAI-style SSE data event.
func StringData(c *gin.Context, str string) error {
	if c == nil || c.Writer == nil {
		return errors.New("context or writer is nil")
	}

	if c.Request != nil && c.Request.Context().Err() != nil {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	service.MarkResponsesBootstrapPayloadStarted(c)
	c.Render(-1, &common.CustomEvent{Data: "data: " + str})
	return FlushWriter(c)
}

// PingData writes an SSE keepalive ping frame.
func PingData(c *gin.Context) error {
	if c == nil || c.Writer == nil {
		return errors.New("context or writer is nil")
	}

	if c.Request != nil && c.Request.Context().Err() != nil {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	n, err := c.Writer.Write([]byte(": PING\n\n"))
	if err != nil {
		return fmt.Errorf("write ping data failed: %w", err)
	}
	if counter, ok := keepAlivePingCounter(c); ok && n > 0 {
		counter.Add(int64(n))
	}
	return FlushWriter(c)
}

// ObjectData marshals an object and writes it as an SSE data event.
func ObjectData(c *gin.Context, object interface{}) error {
	if object == nil {
		return errors.New("object is nil")
	}
	jsonData, err := common.Marshal(object)
	if err != nil {
		return fmt.Errorf("error marshalling object: %w", err)
	}
	return StringData(c, string(jsonData))
}

// OpenAIErrorEvent writes an SSE error event carrying an OpenAI-compatible error body.
func OpenAIErrorEvent(c *gin.Context, openAIError types.OpenAIError) error {
	service.MarkResponsesBootstrapPayloadStarted(c)
	payload := map[string]any{
		"type":  "error",
		"error": openAIError,
	}
	jsonData, err := common.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error marshalling openai error event: %w", err)
	}
	c.Render(-1, &common.CustomEvent{Data: "event: error\n"})
	c.Render(-1, &common.CustomEvent{Data: "data: " + string(jsonData)})
	return FlushWriter(c)
}

// OpenAIChatErrorEvent writes an OpenAI Chat Completions-compatible terminal
// error for a stream that has already committed one or more chat chunks. Chat
// clients expect the error object directly in a data event; the Responses
// protocol's `event: error` envelope is not interchangeable here.
func OpenAIChatErrorEvent(c *gin.Context, openAIError types.OpenAIError) error {
	payload := map[string]any{"error": openAIError}
	jsonData, err := common.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error marshalling openai chat error event: %w", err)
	}
	return StringData(c, string(jsonData))
}

// ClaudeErrorEvent writes an Anthropic-compatible SSE error frame. Claude
// clients only understand errors delivered as an `event: error` SSE frame once
// the stream has started; a bare JSON body under text/event-stream is ignored.
func ClaudeErrorEvent(c *gin.Context, claudeError types.ClaudeError) error {
	payload := map[string]any{
		"type":  "error",
		"error": claudeError,
	}
	jsonData, err := common.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error marshalling claude error event: %w", err)
	}
	c.Render(-1, &common.CustomEvent{Data: "event: error\n"})
	c.Render(-1, &common.CustomEvent{Data: "data: " + string(jsonData)})
	return FlushWriter(c)
}

// Done writes the terminal [DONE] SSE marker.
func Done(c *gin.Context) {
	_ = StringData(c, "[DONE]")
}

// 实时中继的心跳参数。对端消失时 TCP 连接可以长时间保持"已建立"状态，
// 没有读超时的话两侧读协程会永久阻塞在 ReadMessage 上：连接、计费会话和
// 上游并发租约都不会释放。
var (
	realtimePingInterval = 30 * time.Second
	realtimePongWait     = 90 * time.Second
	realtimeWriteWait    = 10 * time.Second
)

// StartRealtimeKeepalive arms liveness detection on one side of the realtime
// relay: the read deadline is set, every pong extends it, and a ping is sent on
// an interval so an idle-but-alive peer keeps proving itself. The returned stop
// function ends the ping loop; it is safe to call more than once.
//
// Ping uses WriteControl, which gorilla allows concurrently with the data
// writes the relay goroutines perform on the same connection.
func StartRealtimeKeepalive(conn *websocket.Conn, label string) func() {
	if conn == nil {
		return func() {}
	}
	// Read the timing settings once per keepalive: tests adjust these globals
	// between cases, and in-flight handlers or tickers must not race with the
	// restore. New keepalives pick up the current values.
	pongWait := realtimePongWait
	pingInterval := realtimePingInterval
	conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	done := make(chan struct{})
	var once sync.Once
	stop := func() {
		once.Do(func() { close(done) })
	}
	go func() {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(realtimeWriteWait)); err != nil {
					logger.LogWarn(context.Background(), fmt.Sprintf("realtime keepalive ping to %s failed: %s", label, err.Error()))
					return
				}
			}
		}
	}()
	return stop
}

// TouchRealtimeReadDeadline extends the read deadline after any successful
// read. A peer that sends data but never answers a ping is still alive, so
// traffic alone must count as liveness evidence.
func TouchRealtimeReadDeadline(conn *websocket.Conn) {
	if conn == nil {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(realtimePongWait))
}

// WssString writes a string message to the websocket client.
func WssString(c *gin.Context, ws *websocket.Conn, str string) error {
	if ws == nil {
		logger.LogError(c, "websocket connection is nil")
		return errors.New("websocket connection is nil")
	}
	//common.LogInfo(c, fmt.Sprintf("sending message: %s", str))
	return ws.WriteMessage(1, []byte(str))
}

// WssObject marshals an object and writes it to the websocket client.
func WssObject(c *gin.Context, ws *websocket.Conn, object interface{}) error {
	jsonData, err := common.Marshal(object)
	if err != nil {
		return fmt.Errorf("error marshalling object: %w", err)
	}
	if ws == nil {
		logger.LogError(c, "websocket connection is nil")
		return errors.New("websocket connection is nil")
	}
	//common.LogInfo(c, fmt.Sprintf("sending message: %s", jsonData))
	return ws.WriteMessage(1, jsonData)
}

// WssError sends an OpenAI-compatible realtime error event over websocket.
func WssError(c *gin.Context, ws *websocket.Conn, openaiError types.OpenAIError) {
	if ws == nil {
		return
	}
	errorObj := &dto.RealtimeEvent{
		Type:    "error",
		EventId: GetLocalRealtimeID(c),
		Error:   &openaiError,
	}
	_ = WssObject(c, ws, errorObj)
}

// GetResponseID returns the synthetic chat-completions response identifier for the request.
func GetResponseID(c *gin.Context) string {
	logID := c.GetString(common.RequestIdKey)
	return fmt.Sprintf("chatcmpl-%s", logID)
}

// GetLocalRealtimeID returns the synthetic realtime event identifier for the request.
func GetLocalRealtimeID(c *gin.Context) string {
	logID := c.GetString(common.RequestIdKey)
	return fmt.Sprintf("evt_%s", logID)
}

// GenerateStartEmptyResponse builds the initial empty assistant delta for chat streaming.
func GenerateStartEmptyResponse(id string, createAt int64, model string, systemFingerprint *string) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: systemFingerprint,
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Role:    "assistant",
					Content: common.GetPointer(""),
				},
			},
		},
	}
}

// GenerateStopResponse builds the final stop chunk for chat streaming.
func GenerateStopResponse(id string, createAt int64, model string, finishReason string) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: nil,
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				FinishReason: &finishReason,
			},
		},
	}
}

// GenerateFinalUsageResponse builds the terminal usage chunk for chat streaming.
func GenerateFinalUsageResponse(id string, createAt int64, model string, usage dto.Usage) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: nil,
		Choices:           make([]dto.ChatCompletionsStreamResponseChoice, 0),
		Usage:             &usage,
	}
}

// keepAlivePingCounter returns the per-request ping byte counter installed by
// SetEventStreamHeaders, if this response ever started an SSE stream.
func keepAlivePingCounter(c *gin.Context) (*atomic.Int64, bool) {
	if c == nil {
		return nil, false
	}
	value, exists := common.GetContextKey(c, constant.ContextKeyStreamKeepAlivePingBytes)
	if !exists {
		return nil, false
	}
	counter, ok := value.(*atomic.Int64)
	return counter, ok
}

// OnlyStreamKeepAliveWritten reports whether everything written to the client on
// this response so far is SSE keepalive commentary - no model output at all.
//
// doRequestWithClient sets the SSE headers and starts the keepalive pinger before
// the upstream request goes out, so an upstream that fails after
// general_setting.ping_interval_seconds leaves the response in "written" state
// without having committed anything the retry would duplicate. shouldRetry reads
// c.Writer.Written() as "the client already owns this response" and therefore
// refuses to switch channels for every such attempt - the shape seen in
// production where long upstream failures retried zero alternates.
//
// The check is byte accounting rather than a flag every writer must remember to
// clear: any payload write makes the response size exceed the ping bytes, so an
// adapter that knows nothing about this helper still keeps replay disabled. It is
// also the only thing standing between per-request converter state (ClaudeConvertInfo
// / GeminiConvertInfo are allocated once per request, not per attempt) and a channel
// switch. It guarantees the client received no content frame, NOT that the previous
// upstream pushed no frame into that state, so the residue question stays open until
// the allocation moves to the attempt boundary (recorded as a follow-up); do not read
// this as a closed guarantee.
//
// The counter covers every helper.PingData write on this response, not only the
// keepalive pinger: the scanner's own ping goroutine and the Responses bootstrap
// recovery probe (controller/relay.go, middleware/distributor.go) add to it too.
// All of them emit SSE comment lines, which is why one counter is the right scope.
//
// Accepted cost: once any byte is on the wire the response header block is
// committed, so a later attempt cannot add response headers. That already applies to
// the pre-existing prelude-retry paths; copyCodexResponsesHeaders logs the drop
// instead of losing it silently.
func OnlyStreamKeepAliveWritten(c *gin.Context) bool {
	counter, ok := keepAlivePingCounter(c)
	if !ok || c == nil || c.Writer == nil {
		return false
	}
	pingBytes := counter.Load()
	if pingBytes <= 0 {
		return false
	}
	written := c.Writer.Size()
	if written < 0 {
		return false
	}
	return int64(written) == pingBytes
}

// StreamHeadersAlreadyCommitted reports whether the response header block is already
// on the wire, so a header set now cannot reach the client.
//
// 这里要回答的问题和 OnlyStreamKeepAliveWritten 不是同一个：
//   - "能不能换渠道重放" 需要字节核算，因为一个内容帧上线后重放就会重复内容；
//   - "还能不能加响应头" 只看头块是否已序列化，零 body 字节也算已上线。
//
// gin v1.12.0 里 WriteHeaderNow 会把 size 从 -1 置 0 而 Written() 判 size != -1，所以
// Written() 正是"头块已发出"的信号；用 ping 计数会漏掉前导帧路径（Claude message_start、
// Responses bootstrap 探测）——那些路径写完头就换渠道，从不写 ping。
func StreamHeadersAlreadyCommitted(c *gin.Context) bool {
	return c != nil && c.Writer != nil && c.Writer.Written()
}
