package common

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

// 清洗输出用 ASCII 转义与实体字符两种形态，源文件里不写裸控制字符。
const jsonNULReplacement = `\ufffd`
const jsonNULReplacementRune = "\ufffd"
const jsonNULChunkBytes = 32 * 1024

// raw NUL 占 1 字节，换成 U+FFFD 占 3 字节；活动的 \u0000（6 字节）换成
// \ufffd（6 字节）长度不变。清洗后的上限只按 raw NUL 的个数放宽，见
// jsonNULSanitizedMaxBytes。
const jsonNULRawGrowthPerByte = int64(len(jsonNULReplacementRune)) - 1

var jsonNULZeroDigits = []byte{'0', '0', '0', '0'}
var jsonNULBackslashRun = bytes.Repeat([]byte{'\\'}, 16)

// jsonNULTriggerIndex 返回 data 中最早的「反斜杠或 raw NUL」下标，没有则 -1。
// NUL 只在「第一个反斜杠之前」的前缀里找：feed 命中触发字节后只前进 1 字节就重新
// 调用本函数，若第二次 IndexByte 扫完整个剩余块，每个转义都要重扫一遍剩余部分，
// 稠密转义 body 会变成每个 32 KiB 块内二次方（1 MiB 交替反斜杠实测 280ms CPU，比
// bytes.IndexAny 慢 20 倍）。按前缀界定范围后是线性的，实测各密度都优于 IndexAny：
// 1 MiB 纯文本 0.1ms（IndexAny 0.5ms）、转义每 50B 0.5ms（1.3ms）、交替反斜杠
// 8.6ms（12.9ms）。
func jsonNULTriggerIndex(data []byte) int {
	backslash := bytes.IndexByte(data, '\\')
	if backslash >= 0 {
		if nul := bytes.IndexByte(data[:backslash], 0); nul >= 0 {
			return nul
		}
		return backslash
	}
	return bytes.IndexByte(data, 0)
}

// jsonNULScanner 是 NUL 兼容的唯一状态机：sink 为 nil 时只检测（预扫描），
// 否则把清洗结果写进 sink。两条路径共用同一套反斜杠奇偶规则，避免「预扫描说
// 没有 NUL、清洗器却会改」或反向的分歧。旧实现两套状态机各写一遍，结果预扫描
// 遇到 u 用 ReadFull 吞掉后面 4 字节，把活动转义和窗口里的 raw NUL 一起漏掉。
//
// 检测模式不保留任何输出（emit* 直接返回，flush 也不写）：预扫描在每个 JSON
// 中继请求上都会跑，若把整份 body 复制进 s.out 且永不清空，就等于给每个请求
// 多付一份 body 大小的堆占用与一次全量拷贝。
type jsonNULScanner struct {
	sink        io.Writer
	out         []byte
	slashes     int
	escape      []byte
	inEscape    bool
	changed     bool
	rawNULCount int64
}

func newJSONNULScanner(sink io.Writer) *jsonNULScanner {
	return &jsonNULScanner{sink: sink}
}

// feed 处理一段原始字节，检测模式只记账，清洗模式把结果写进 sink。无转义状态时
// 用 jsonNULTriggerIndex 整段跳过不含反斜杠与 NUL 的普通字节，常见 body 的代价接近
// 一次 memchr；命中触发字节后回到逐字节 push，状态机语义不变（触发扫描必须按前缀
// 界定范围，否则这里的前进 1 字节会让稠密转义 body 变成块内二次方）。
func (s *jsonNULScanner) feed(data []byte) error {
	for len(data) > 0 {
		if !s.inEscape && s.slashes == 0 {
			index := jsonNULTriggerIndex(data)
			if index < 0 {
				s.emit(data)
				break
			}
			s.emit(data[:index])
			data = data[index:]
		}
		s.push(data[0])
		data = data[1:]
	}
	return s.flush()
}

// finish 收尾：未闭合的反斜杠串与 \u 前缀按字面量吐出，不吞字节。
func (s *jsonNULScanner) finish() error {
	if s.inEscape {
		s.emitString(`\u`)
		s.emit(s.escape)
		s.escape = s.escape[:0]
		s.inEscape = false
	}
	s.emitBackslashes(s.slashes)
	s.slashes = 0
	return s.flush()
}

func (s *jsonNULScanner) push(current byte) {
	if s.inEscape {
		if isJSONHexDigit(current) {
			s.escape = append(s.escape, current)
			if len(s.escape) == len(jsonNULZeroDigits) {
				if bytes.Equal(s.escape, jsonNULZeroDigits) {
					s.changed = true
					s.emitString(jsonNULReplacement)
				} else {
					s.emitString(`\u`)
					s.emit(s.escape)
				}
				s.escape = s.escape[:0]
				s.inEscape = false
			}
			return
		}
		// \u 后不是十六进制：这不是转义。把缓冲的 \u 与数位按字面量吐出，
		// 再让当前字节当普通字节重走一遍（raw NUL 因此仍会被替换，且只输出一次）。
		s.emitString(`\u`)
		s.emit(s.escape)
		s.escape = s.escape[:0]
		s.inEscape = false
	}

	if s.slashes > 0 {
		switch {
		case current == '\\':
			s.slashes++
			return
		case current == 'u' && s.slashes%2 == 1:
			// 奇数个反斜杠：最后一个反斜杠是转义前缀，前面的是字面量。
			s.emitBackslashes(s.slashes - 1)
			s.slashes = 0
			s.inEscape = true
			s.escape = s.escape[:0]
			return
		default:
			// 偶数个反斜杠（或后面不是 u）：整串都是字面量，当前字节走普通分支。
			s.emitBackslashes(s.slashes)
			s.slashes = 0
		}
	}

	switch current {
	case '\\':
		s.slashes = 1
	case 0:
		s.changed = true
		s.rawNULCount++
		s.emitString(jsonNULReplacementRune)
	default:
		s.emitByte(current)
	}
}

func (s *jsonNULScanner) emitBackslashes(count int) {
	for count > 0 {
		step := count
		if step > len(jsonNULBackslashRun) {
			step = len(jsonNULBackslashRun)
		}
		s.emit(jsonNULBackslashRun[:step])
		count -= step
	}
}

func (s *jsonNULScanner) emit(data []byte) {
	if s.sink == nil || len(data) == 0 {
		return
	}
	s.out = append(s.out, data...)
}

func (s *jsonNULScanner) emitString(value string) {
	if s.sink == nil {
		return
	}
	s.out = append(s.out, value...)
}

func (s *jsonNULScanner) emitByte(value byte) {
	if s.sink == nil {
		return
	}
	s.out = append(s.out, value)
}

func (s *jsonNULScanner) flush() error {
	if s.sink == nil || len(s.out) == 0 {
		return nil
	}
	if _, err := s.sink.Write(s.out); err != nil {
		return err
	}
	s.out = s.out[:0]
	return nil
}

// scanJSONBodyForNUL 用与清洗器相同的状态机预扫描，返回是否会改动 body
// 以及 raw NUL 的个数（决定清洗后 body 最多长多少）。
func scanJSONBodyForNUL(source io.Reader, sizeHint int64) (bool, int64, error) {
	scanner := newJSONNULScanner(nil)
	// 小 body 不必先付 32 KiB：按已知大小取下限，至少留 4 KiB 以免碎片化读。
	chunkBytes := jsonNULChunkBytes
	if sizeHint < int64(chunkBytes) {
		if sizeHint < 4096 {
			chunkBytes = 4096
		} else {
			chunkBytes = int(sizeHint)
		}
	}
	buffer := make([]byte, chunkBytes)
	for {
		n, readErr := source.Read(buffer)
		if n > 0 {
			if err := scanner.feed(buffer[:n]); err != nil {
				return false, 0, err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return false, 0, readErr
		}
	}
	if err := scanner.finish(); err != nil {
		return false, 0, err
	}
	return scanner.changed, scanner.rawNULCount, nil
}

// jsonNULSanitizedMaxBytes 给出清洗后 body 的上限。入口限额按原始 body 判定，
// 清洗只会让 body 变长 rawNULs*2 字节（活动转义长度不变），所以上限取「配置值」
// 与「清洗后长度」的较大者：原本已通过更宽入口限额的 body（例如 compaction 通道）
// 不会在这一步变成 413，而清洗输出长度恒为 size + 2*rawNULs，也不会放过真正超限
// 的 body。放大上界是确定的：每个 raw NUL 1 字节换 3 字节，清洗后最长为原 body 的
// 3 倍（仅当整份 body 都是 raw NUL）。上界取 max(configuredMax, 清洗后长度)，所以
// 恰好等于限额的 body 含 NUL 后不会因清洗变 413；但清洗输出超过入口限额时不再留在
// 内存，而是按 required-disk 流式落盘（见 jsonNULSanitizedMemoryCeilingBytes 与
// SanitizeJSONRequestBody）；落盘 body 只要含 NUL 文本（含仅活动转义）都会流式重写。
func jsonNULSanitizedMaxBytes(configuredMax, size, rawNULs int64) int64 {
	needed := size + rawNULs*jsonNULRawGrowthPerByte
	if needed > configuredMax {
		return needed
	}
	return configuredMax
}

// jsonNULSanitizedMemoryCeilingBytes 是清洗输出留在内存的上限：入口限额本身。
// 超过它仍整块物化的话，原 body（≤ 限额）与最坏 3 倍输出会同时存活，默认 128 MiB
// 限额下峰值约 4 倍（512 MiB）；磁盘缓存默认关闭时这条放大路径没有落盘兜底。
// 超过上限的输出按 required-disk 流式落盘，落盘不可用就按存储哨兵（507）失败，
// 不静默退回内存物化。
func jsonNULSanitizedMemoryCeilingBytes() int64 {
	return defaultRequestBodyMaxBytes()
}

// jsonNULSanitizingReader 把状态机适配成 io.Reader，供 CreateBodyStorageFromReader 使用。
type jsonNULSanitizingReader struct {
	source  io.Reader
	scanner *jsonNULScanner
	sink    *bytes.Buffer
	chunk   []byte
	eof     bool
	err     error
}

// JSONNULSanitizingStream 是可对外的流式清洗器：包装任意 io.Reader，在严格 JSON
// 解析器读它之前替换 NUL 文本。Changed 报告是否改写过（调用方据此记 warn）。
type JSONNULSanitizingStream = jsonNULSanitizingReader

func newJSONNULSanitizingReader(source io.Reader) io.Reader {
	return NewJSONNULSanitizingStream(source)
}

func NewJSONNULSanitizingStream(source io.Reader) *JSONNULSanitizingStream {
	sink := &bytes.Buffer{}
	return &jsonNULSanitizingReader{
		source:  source,
		scanner: newJSONNULScanner(sink),
		sink:    sink,
	}
}

// Changed 报告到当前读取位置为止是否替换过 NUL。
func (r *jsonNULSanitizingReader) Changed() bool {
	return r.scanner.changed
}

func (r *jsonNULSanitizingReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for r.sink.Len() == 0 && !r.eof && r.err == nil {
		if r.chunk == nil {
			r.chunk = make([]byte, jsonNULChunkBytes)
		}
		buffer := r.chunk
		n, readErr := r.source.Read(buffer)
		if n > 0 {
			if err := r.scanner.feed(buffer[:n]); err != nil {
				r.err = err
				break
			}
		}
		if readErr == io.EOF {
			if err := r.scanner.finish(); err != nil {
				r.err = err
			}
			r.eof = true
		} else if readErr != nil {
			r.err = readErr
		}
	}

	if r.sink.Len() > 0 {
		return r.sink.Read(p)
	}
	if r.err != nil {
		return 0, r.err
	}
	return 0, io.EOF
}

// removeBodyCachePath 是补删旧缓存文件的接缝。Windows 上 Close 里的 os.Remove 会因
// reader 未带 FILE_SHARE_DELETE 而失败，POSIX 上此时文件已 unlink、补删只拿到 ENOENT，
// 所以这条路径在本机无法用「删掉补删就变红」的方式证明，改用接缝断言补删确实发生。
var removeBodyCachePath = os.Remove

// closeBodyStorageReader 是重写里关闭独立 reader 的接缝。补删必须发生在 reader 关闭
// 之后（否则 Windows 上仍然删不掉），顺序是这条修复的本体，测试靠接缝断言事件顺序。
// 两个接缝都只给测试改写，相关用例不得并行（无 t.Parallel）。
var closeBodyStorageReader = func(closer io.Closer) error { return closer.Close() }

// jsonNULRewriteMinFreeBytes 与 Codex opaque replay 入口的留白一致：重写期间原文
// 文件的块仍被 reader 占着（未关闭的 FD 在 unlink 后依然占空间），留白保证清洗
// 不会把盘写满。
const jsonNULRewriteMinFreeBytes = int64(128) << 20

// nulBodyStorageFailure 把已缓存 body 的存储故障标成存储哨兵，让入口按 507 归类，
// 而不是把服务端故障当成客户端 400；已经带存储哨兵（含 Seek/读回包出的
// ErrRequestBodyStorageUnavailable）或超限身份的错误原样返回，不再套一层
// required-disk 写失败，免得日志把缓存 Seek 故障归因到磁盘写。客户端断开不是服务端
// 故障：context 取消原样返回，免得把客户端取消计入 5xx。
func nulBodyStorageFailure(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if IsRequestBodyTooLargeError(err) || IsRequestBodyStorageError(err) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrRequiredDiskBodyStorageWrite, err)
}

// sanitizeMemoryBodyToStorage 把内存 body 清洗进一块按清洗后长度一次分配的输出缓冲：
// 只在清洗输出不超过 jsonNULSanitizedMemoryCeilingBytes 时调用（超过就走
// spoolSanitizedNULReader 流式落盘）。状态机把结果写进自己的 s.out，每 32 KiB flush
// 进该缓冲（一次有界的块拷贝，不走中间 bytes.Buffer 的倍增与重新分配）。32 MiB 全
// raw NUL 实测：单次调用总分配约 7 倍输入（从此前约 14 倍降下来，含首次落 storage 的
// 拷贝），GC 后常驻约 1 倍清洗输出（= 3 倍输入）。
func sanitizeMemoryBodyToStorage(source io.Reader, sanitizedSize, maxBytes int64) (BodyStorage, error) {
	if sanitizedSize < 0 {
		sanitizedSize = 0
	}
	out := bytes.NewBuffer(make([]byte, 0, int(sanitizedSize)))
	scanner := newJSONNULScanner(out)
	buffer := make([]byte, jsonNULChunkBytes)
	for {
		n, readErr := source.Read(buffer)
		if n > 0 {
			if err := scanner.feed(buffer[:n]); err != nil {
				return nil, err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	if err := scanner.finish(); err != nil {
		return nil, err
	}
	data := out.Bytes()
	if int64(len(data)) > maxBytes {
		return nil, ErrRequestBodyTooLarge
	}
	return CreateBodyStorage(data)
}

// rewriteDiskBackedNULBody 把含 NUL 文本（raw NUL 或活动 \u0000 转义）的落盘 body
// 流式重写到新的落盘 storage。
// 磁盘缓存默认关闭时 CreateBodyStorageFromReader 会落到内存：入口上限 768MB 的
// compaction 通道实测 268MB body 峰值堆增加 808MB。这里用独立 FD 读原文、先关旧
// storage 释放预占，再按 required-disk 策略写新文件，保持原有落盘介质。
// 容量口径沿用配置的磁盘缓存上限，不因本次清洗抬高：清洗后超出上限时按容量不足
// 失败（入口 507），绝不绕过限额。独立 FD 在旧 storage Close 之后仍可读完原文，
// 依赖 POSIX 的 unlink 语义；Windows 上 Go 的打开句柄不带 FILE_SHARE_DELETE，Close 里
// 那次 os.Remove 会失败，所以 reader 关闭后还要补删一次原路径（见下面的行内注释）。
func rewriteDiskBackedNULBody(c *gin.Context, storage BodyStorage, sanitizedSize, maxBytes int64) (BodyStorage, error) {
	// Windows 上 os 打开的句柄不带 FILE_SHARE_DELETE（Go 1.27.5 syscall/syscall_windows.go
	// 第 395 行的 sharemode 只给 READ|WRITE），reader 还开着时 Close 里的 os.Remove 会失败，
	// 旧缓存文件就滞留到下一次过期清理。先记下路径，等 reader 关闭后补删一次；POSIX 上此时
	// 文件已 unlink，补删只会得到 ENOENT，忽略即可。
	var pendingPath string
	if disk, ok := storage.(*diskStorage); ok {
		pendingPath = disk.filePath
	}
	removePendingOriginal := func() {
		if pendingPath != "" {
			_ = removeBodyCachePath(pendingPath)
		}
	}
	reader, err := NewBodyStorageReader(storage)
	if err != nil {
		return nil, nulBodyStorageFailure(err)
	}
	if err := storage.Close(); err != nil {
		_ = closeBodyStorageReader(reader)
		removePendingOriginal()
		return nil, nulBodyStorageFailure(err)
	}
	newStorage, err := spoolSanitizedNULReader(c, newJSONNULSanitizingReader(reader), sanitizedSize, maxBytes)
	_ = closeBodyStorageReader(reader)
	removePendingOriginal()
	if err != nil {
		return nil, err
	}
	return newStorage, nil
}

// spoolSanitizedNULReader 按 required-disk 策略把清洗结果流式落成磁盘 storage，
// 不看磁盘缓存开关（与 Codex opaque ingress 同一口径：这类 body 本就不该整块留在
// 堆上）。容量/预留/写入失败原样带上存储哨兵，由入口按 507 处理——绝不退回内存物化，
// 那等于把内存峰值放大回「原 body + 3 倍输出」。
// 配额口径：MaxDiskBytes 沿用 disk_cache_max_size_mb（GetDiskCacheMaxSizeBytes，默认
// 1024MB），与磁盘缓存开关无关，也不因本次清洗抬高——和 middleware/codex_local_compaction_ingress.go:131
// 的默认值同源。运维含义是该值必须容得下最坏清洗输出 3*MAX_REQUEST_BODY_MB（默认
// 3*128=384MiB < 1024MiB），把它调小到低于该值时，含大量 raw NUL 的大 body 会拿到 507。
func spoolSanitizedNULReader(c *gin.Context, source io.Reader, sanitizedSize, maxBytes int64) (BodyStorage, error) {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	storage, err := CreateRequiredDiskBodyStorageFromReaderWithContext(ctx, source, RequiredDiskBodyStorageOptions{
		MaxBytes:      maxBytes,
		MaxDiskBytes:  GetDiskCacheMaxSizeBytes(),
		MinFreeBytes:  jsonNULRewriteMinFreeBytes,
		ExpectedBytes: sanitizedSize,
	})
	if err != nil {
		return nil, nulBodyStorageFailure(err)
	}
	return storage, nil
}

// SanitizeJSONRequestBody repairs NUL text in a cached JSON relay body before
// any JSON scan. Every entry that reads the body must call it first: middleware.Distribute
// (channel-selection probe), CodexResponsesOpaqueReplayIngress (metadata scan),
// the kling/jimeng adapters and relay/helper (protocol decode). Callers share one
// scan per request via a context flag.
// It leaves non-JSON requests untouched and replaces only raw NUL bytes or an
// active JSON \u0000 escape. A literal \\u0000 remains text.
// 注意：合法的 \u0000 转义同样被替换成 U+FFFD，这是有意的语义变更（NUL 文本在
// 上游、日志与计费链路里都会引发问题），发生时会由
// relay/helper.SanitizeAndLogJSONBody 记一条 warn（每请求最多一条）。
func SanitizeJSONRequestBody(c *gin.Context) error {
	if c == nil || c.Request == nil {
		return nil
	}
	contentType := strings.ToLower(strings.TrimSpace(c.Request.Header.Get("Content-Type")))
	// 显式声明非 JSON 的类型（multipart / 表单 / 音视频 / text/*）一律不碰；
	// Content-Type 缺失时按跳过前导空白后的首字节判定：像 JSON 就清洗。是否解码与
	// 这里无关——UnmarshalBodyReusable 当前对空 Content-Type 跳过解码，但缺省类型的
	// 请求仍可能在其它入口按 JSON 读（各入口对 Content-Type 的检查并不一致），所以
	// 按首字节做防御性判定。
	if contentType != "" && !strings.HasPrefix(contentType, "application/json") {
		return nil
	}
	// metadata 已标记 opaque 加密内容时不改写回放字节。ingress 自己先清洗再扫描，首次
	// 调用到这里 metadata 还没写入；同一请求的后续入口（Distribute、
	// GetAndValidateRequest）在 ingress 写入 metadata 之后会先命中这个短路，它排在扫描
	// 完成标记之前——见 TestSanitizeJSONRequestBodySkipsOpaqueReplayBodyWhenMarked。
	if metadata, ok := GetResponsesRequestMetadata(c); ok && metadata.HasOpaqueEncryptedContent {
		return nil
	}
	if GetContextKeyBool(c, constant.ContextKeyRequestBodyNULScanComplete) {
		return nil
	}

	cachedValue, cached := c.Get(KeyBodyStorage)
	storage, err := GetBodyStorage(c)
	if err != nil {
		// 没有缓存时这次取 body 会读客户端正文（GetRequestBody 从 Request.Body 落
		// 缓存），慢客户端超时、连接断开属客户端侧失败，原样按 400 返回；上下文里
		// 已有 storage 时失败来自缓存本身，按存储故障归类（入口 507）。
		if cached && cachedValue != nil {
			return nulBodyStorageFailure(err)
		}
		return err
	}
	if contentType == "" {
		// 判定本身要读缓存文件：读失败是存储故障，不能当成「不是 JSON」静默放过。
		looksLikeJSON, sniffErr := bodyStorageLooksLikeJSON(storage)
		if sniffErr != nil {
			return nulBodyStorageFailure(sniffErr)
		}
		if !looksLikeJSON {
			return nil
		}
	}
	source, err := NewBodyStorageReader(storage)
	if err != nil {
		return nulBodyStorageFailure(err)
	}
	containsNUL, rawNULs, scanErr := scanJSONBodyForNUL(source, storage.Size())
	_ = source.Close()
	if scanErr != nil {
		return nulBodyStorageFailure(scanErr)
	}
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		return nulBodyStorageFailure(seekErr)
	}
	if !containsNUL {
		SetContextKey(c, constant.ContextKeyRequestBodyNULScanComplete, true)
		return nil
	}

	// 落盘 body 只要含 NUL 文本就必须清洗，包括只含活动转义的情况：这种 body 虽是合法
	// JSON，解码后仍是 U+0000，上游会按「Prompt text cannot contain a NUL」拒绝，与内存
	// body 的行为必须一致。落盘分支走流式重写（见 rewriteDiskBackedNULBody），保持落盘
	// 介质、不把整份 body 拉回内存；活动转义替换等长，只有 raw NUL 会让 body 变长。

	originalSize := storage.Size()
	sanitizedSize := originalSize + rawNULs*jsonNULRawGrowthPerByte
	maxBytes := jsonNULSanitizedMaxBytes(defaultRequestBodyMaxBytes(), originalSize, rawNULs)
	var newStorage BodyStorage
	if storage.IsDisk() {
		newStorage, err = rewriteDiskBackedNULBody(c, storage, sanitizedSize, maxBytes)
		if err != nil {
			// rewriteDiskBackedNULBody 在写新文件前已关闭并删除旧 storage，原文
			// 不可恢复。标记扫描完成，后续入口不再对已关闭的 storage 重跑清洗。
			SetContextKey(c, constant.ContextKeyRequestBodyNULScanComplete, true)
			return err
		}
	} else {
		source, err = NewBodyStorageReader(storage)
		if err != nil {
			return nulBodyStorageFailure(err)
		}
		if IsDiskCacheEnabled() && sanitizedSize >= GetDiskCacheThresholdBytes() && IsDiskCacheAvailable(sanitizedSize) {
			// 清洗后跨过磁盘阈值：直接流式写盘。走 sanitizeMemoryBodyToStorage 会先把
			// 整份输出拼在堆上再交给 CreateBodyStorage 落盘，5 MiB 全 raw NUL 实测总
			// 分配约 4.1 倍输入；流式路径只需块级缓冲。
			newStorage, err = CreateBodyStorageFromReader(newJSONNULSanitizingReader(source), sanitizedSize, maxBytes)
		} else if sanitizedSize > jsonNULSanitizedMemoryCeilingBytes() {
			// 清洗输出超过入口限额：再整块物化就让「原 body（≤ 限额）+ 最坏 3 倍输出」
			// 同时留在堆上（默认 128 MiB 限额下峰值约 4 倍），而且磁盘缓存默认关闭时
			// 上一条分支根本不会触发。这里不看磁盘缓存开关，一律 required-disk 流式
			// 落盘；落盘不可用就按存储哨兵返回（入口 507），不静默退回大块内存。
			newStorage, err = spoolSanitizedNULReader(c, newJSONNULSanitizingReader(source), sanitizedSize, maxBytes)
		} else {
			newStorage, err = sanitizeMemoryBodyToStorage(source, sanitizedSize, maxBytes)
		}
		_ = source.Close()
		if err != nil {
			// 能走到重写说明 body 已通过入口限额与读取；这里的失败来自存储构造
			// （磁盘写、内存分配之外的重建），按存储哨兵归类，调用方返回 507 而不是
			// 把服务端故障当客户端 400。与落盘分支不同，这里不置扫描完成标记：旧
			// storage 未被销毁，后续入口应当重试而不是跳过清洗。
			return nulBodyStorageFailure(err)
		}
		if err := storage.Close(); err != nil {
			_ = newStorage.Close()
			return nulBodyStorageFailure(err)
		}
	}
	c.Set(KeyBodyStorage, newStorage)
	setRequestBodySize(c, newStorage)
	c.Request.ContentLength = newStorage.Size()
	// 与 Codex ingress 改 body 后的口径一致：头里的长度也要跟清洗后长度对齐。
	c.Request.Header.Set("Content-Length", fmt.Sprintf("%d", newStorage.Size()))
	c.Request.Body = io.NopCloser(newStorage)
	SetContextKey(c, constant.ContextKeyRequestBodyNULScanComplete, true)
	SetContextKey(c, constant.ContextKeyRequestBodyNULSanitized, true)
	return nil
}

// jsonNULSniffChunkBytes 是缺省 Content-Type 判定 JSON 时的读取块大小。判定只看第一个
// 非空白字节，块大小不影响语义，只影响纯空白 body 的读取次数。
const jsonNULSniffChunkBytes = 4096

// bodyStorageLooksLikeJSON 跳过首部空白后按首字节判定 { 或 [，判定完把游标复位，
// 不改写 body。前导空白不设上限：一直读到第一个非空白字节或 EOF（纯空白按非 JSON
// 处理），否则「多打几千字节缩进」就能绕过清洗；代价与后续预扫描同量级，且命中
// 第一个非空白字节就返回。Seek/Read 的真实故障作为 error 返回，由调用方按存储故障归类。
func bodyStorageLooksLikeJSON(storage BodyStorage) (bool, error) {
	if _, err := storage.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	defer func() { _, _ = storage.Seek(0, io.SeekStart) }()
	buffer := make([]byte, jsonNULSniffChunkBytes)
	for {
		n, err := storage.Read(buffer)
		for _, value := range buffer[:n] {
			switch value {
			case ' ', '\t', '\n', '\r':
				continue
			case '{', '[':
				return true, nil
			default:
				return false, nil
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return false, nil
			}
			return false, err
		}
	}
}

func JSONRequestBodyWasSanitized(c *gin.Context) bool {
	return c != nil && GetContextKeyBool(c, constant.ContextKeyRequestBodyNULSanitized)
}

func isJSONHexDigit(value byte) bool {
	return (value >= '0' && value <= '9') ||
		(value >= 'a' && value <= 'f') ||
		(value >= 'A' && value <= 'F')
}
