package middleware

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
)

// AnonymousRequestBodyLimit bounds the request body a route reachable without
// authentication will buffer. Those routes live under /api, which has no
// request-body ceiling of its own beyond the 128MB ingress backstop, so each
// one mounts this tighter ceiling explicitly (ANONYMOUS_REQUEST_BODY_LIMIT_KB,
// default 512KB; 0 disables it).
//
// The ceiling applies to the DECOMPRESSED body. /api never receives
// DecompressRequestMiddleware, so a compressed body arrives still encoded
// here; measuring the wire bytes would let a 600KB body compressed to 663
// bytes through, and an 8MB compression bomb onto an anonymous endpoint. The
// body is decoded per Content-Encoding, read up to the ceiling, and replaced
// with a re-readable copy of the plaintext so handlers downstream see the same
// bytes with Content-Encoding removed and a matching ContentLength. An
// oversized body is rejected with 413 before the handler runs; an undecodable
// or otherwise unreadable body is a client error and aborts with 400.
func AnonymousRequestBodyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		maxBytes := common.GetAnonymousRequestBodyLimitBytes()
		if maxBytes <= 0 || c.Request.Body == nil {
			c.Next()
			return
		}

		originalBody := c.Request.Body
		encoding := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Encoding")))
		decodedBody, decodeErr := decodeAnonymousRequestBody(originalBody, encoding)
		if decodeErr != nil {
			_ = originalBody.Close()
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		limitedBody, err := readAnonymousRequestBody(decodedBody, maxBytes)
		_ = decodedBody.Close()
		_ = originalBody.Close()
		if err != nil {
			if common.IsRequestBodyTooLargeError(err) {
				c.AbortWithStatus(http.StatusRequestEntityTooLarge)
				return
			}
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}

		c.Request.Body = io.NopCloser(bytes.NewReader(limitedBody))
		c.Request.ContentLength = int64(len(limitedBody))
		switch encoding {
		case "gzip", "br", "zstd":
			// The body is now plaintext; leaving the header would make handlers
			// try to decode it a second time.
			c.Request.Header.Del("Content-Encoding")
		}
		c.Next()
	}
}

// decodeAnonymousRequestBody wraps body with the decoder named by encoding.
// Unknown or absent encodings pass the body through unchanged; a decoder that
// cannot be constructed is a client error.
func decodeAnonymousRequestBody(body io.ReadCloser, encoding string) (io.ReadCloser, error) {
	switch encoding {
	case "gzip":
		gzipReader, err := gzip.NewReader(body)
		if err != nil {
			return nil, err
		}
		return &readCloser{
			Reader:  gzipReader,
			closeFn: func() error { return gzipReader.Close() },
		}, nil
	case "br":
		return &readCloser{
			Reader:  brotli.NewReader(body),
			closeFn: func() error { return nil },
		}, nil
	case "zstd":
		reader, err := zstd.NewReader(body)
		if err != nil {
			return nil, err
		}
		return &readCloser{
			Reader:  reader,
			closeFn: func() error { reader.Close(); return nil },
		}, nil
	default:
		return body, nil
	}
}

// RequestBodyIngressLimit bounds every request body in the group it is
// registered on with common.RequestBodyIngressLimit (MAX_REQUEST_BODY_MB,
// default 128MB) — the same ceiling DecompressRequestMiddleware installs for
// the relay routes. The /api and /dashboard groups are registered before that
// middleware is installed and never receive it, so this closes the gap for
// /api.
//
// It is lazy: the wrapper reads nothing and allocates nothing until a handler
// reads the body, so routes that ignore the body pay nothing, and a handler
// that reads past the ceiling sees a *http.MaxBytesError it can classify with
// common.IsRequestBodyTooLargeError.
func RequestBodyIngressLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body == nil {
			c.Next()
			return
		}
		maxBytes := common.RequestBodyIngressLimit(c)
		// /api 没有 DecompressRequestMiddleware：不解压时上限统计的是线上压缩字节，
		// 与 MAX_REQUEST_BODY_MB「解压后」的语义相反。在这里解压并套上限。
		decoded := decodeCompressedRequestBody(c, c.Request.Body, maxBytes)
		// MaxBytesReader 的读取上限与解码器一致都取 maxBytes，多读 1 字节
		// 用来区分「恰好等于上限」和「超过上限」。
		c.Request.Body = &cappedRequestBody{
			body: decoded,
			max:  http.MaxBytesReader(c.Writer, decoded, maxBytes),
		}
		c.Next()
	}
}

// decodeCompressedRequestBody 按 Content-Encoding 解压请求体，解压时即按
// maxBytes 限长，避免压缩炸弹先展开再判断。无法解码的口径与中继路由一致：
// 400 并在读取时暴露为错误的 reader，交给 handler 的分类逻辑处理。
func decodeCompressedRequestBody(c *gin.Context, body io.ReadCloser, maxBytes int64) io.ReadCloser {
	encoding := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Encoding")))
	// 解压后请求体长度与 Content-Encoding 都变了；把 ContentLength 置为 -1，
	// 让依赖它的下游知道真实长度未知，而不是继续看到压缩后的长度。
	c.Request.ContentLength = -1
	switch encoding {
	case "gzip":
		reader, err := gzip.NewReader(body)
		if err != nil {
			_ = body.Close()
			return &errorBody{err: err, closer: body}
		}
		c.Request.Header.Del("Content-Encoding")
		return &errorBody{reader: io.LimitReader(reader, maxBytes+1), closer: closerFunc(func() error {
			// gzip.Reader.Close 会报告截断流在读到末尾时发现的完整性错误，
			// 吞掉它等于把损坏的请求当作正常结束。
			if closeErr := reader.Close(); closeErr != nil {
				_ = body.Close()
				return closeErr
			}
			return body.Close()
		})}
	case "br":
		c.Request.Header.Del("Content-Encoding")
		return &errorBody{reader: io.LimitReader(brotli.NewReader(body), maxBytes+1), closer: body}
	case "zstd":
		reader, err := zstd.NewReader(body)
		if err != nil {
			_ = body.Close()
			return &errorBody{err: err, closer: body}
		}
		c.Request.Header.Del("Content-Encoding")
		return &errorBody{reader: io.LimitReader(reader, maxBytes+1), closer: closerFunc(func() error {
			// zstd 的 Close 只释放资源、不返回错误；解码完整性由 Read 报告。
			reader.Close()
			return body.Close()
		})}
	default:
		return &errorBody{reader: body, closer: body}
	}
}

// cappedRequestBody 先读解码后的内容（解压器按 maxBytes+1 限长），解码器
// 提前失败时把错误交给调用方；正常读取时再经 MaxBytesReader 统一成
// *http.MaxBytesError，handler 可以用 common.IsRequestBodyTooLargeError 分类。
type cappedRequestBody struct {
	body io.ReadCloser
	max  io.ReadCloser
}

func (r *cappedRequestBody) Read(p []byte) (int, error) { return r.max.Read(p) }

func (r *cappedRequestBody) Close() error { return r.body.Close() }

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// errorBody 是惰性失败的 reader：解码器构造失败不是读请求体时的错误，但
// handler 必须看到读取失败而不是空请求体，否则会按「缺失字段」静默继续。
type errorBody struct {
	reader io.Reader
	closer io.Closer
	err    error
}

func (b *errorBody) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	return b.reader.Read(p)
}

func (b *errorBody) Close() error { return b.closer.Close() }

func readAnonymousRequestBody(body io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, common.ErrRequestBodyTooLarge
	}
	return data, nil
}
