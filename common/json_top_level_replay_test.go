package common

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// locateTopLevelJSONStringReference 是优化前的手写扫描器实现，作为逐值等价
// 对照基准。LocateTopLevelJSONString 的任何修改都必须通过本文件的对照测试。
// 旧 jsonTopLevelScanner 仍被 responses_request_metadata*.go 使用，不得删除。
func locateTopLevelJSONStringReference(source io.ReadSeeker, field string) (TopLevelJSONStringLocation, error) {
	if source == nil {
		return TopLevelJSONStringLocation{}, errors.New("JSON source is required")
	}
	field = strings.TrimSpace(field)
	if field == "" {
		return TopLevelJSONStringLocation{}, errors.New("JSON field is required")
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return TopLevelJSONStringLocation{}, fmt.Errorf("reset JSON source: %w", err)
	}
	defer func() {
		_, _ = source.Seek(0, io.SeekStart)
	}()

	scanner := newJSONTopLevelScanner(source)
	first, err := scanner.nextNonWhitespace()
	if err != nil {
		return TopLevelJSONStringLocation{}, fmt.Errorf("read JSON root: %w", err)
	}
	if first != '{' {
		return TopLevelJSONStringLocation{}, errors.New("JSON root must be an object")
	}

	var location TopLevelJSONStringLocation
	found := false
	lastTargetWasNonString := false
	afterComma := false
	for {
		next, err := scanner.nextNonWhitespace()
		if err != nil {
			return TopLevelJSONStringLocation{}, fmt.Errorf("read JSON object field: %w", err)
		}
		if next == '}' {
			if afterComma {
				return TopLevelJSONStringLocation{}, errors.New("JSON object cannot end after comma")
			}
			break
		}
		if next != '"' {
			return TopLevelJSONStringLocation{}, errors.New("JSON object field name must be a string")
		}
		afterComma = false
		key, captured, err := scanner.readJSONString(maxTopLevelJSONStringCaptureBytes)
		if err != nil {
			return TopLevelJSONStringLocation{}, fmt.Errorf("read JSON object field name: %w", err)
		}
		next, err = scanner.nextNonWhitespace()
		if err != nil {
			return TopLevelJSONStringLocation{}, fmt.Errorf("read JSON object separator: %w", err)
		}
		if next != ':' {
			return TopLevelJSONStringLocation{}, errors.New("JSON object field is missing colon")
		}
		value, err := scanner.nextNonWhitespace()
		if err != nil {
			return TopLevelJSONStringLocation{}, fmt.Errorf("read JSON object value: %w", err)
		}

		if captured && key == field {
			if value != '"' {
				if err := scanner.skipValue(value, 1); err != nil {
					return TopLevelJSONStringLocation{}, fmt.Errorf("skip top-level JSON field %q: %w", field, err)
				}
				found = false
				lastTargetWasNonString = true
			} else {
				start := scanner.offset - 1
				stringValue, valueCaptured, err := scanner.readJSONString(maxTopLevelJSONStringCaptureBytes)
				if err != nil {
					return TopLevelJSONStringLocation{}, fmt.Errorf("read top-level JSON field %q: %w", field, err)
				}
				if !valueCaptured {
					return TopLevelJSONStringLocation{}, fmt.Errorf("top-level JSON field %q exceeds %d bytes", field, maxTopLevelJSONStringCaptureBytes)
				}
				location = TopLevelJSONStringLocation{
					Start: start,
					End:   scanner.offset,
					Value: stringValue,
				}
				found = true
				lastTargetWasNonString = false
			}
		} else if err := scanner.skipValue(value, 1); err != nil {
			return TopLevelJSONStringLocation{}, fmt.Errorf("skip JSON object field value: %w", err)
		}

		next, err = scanner.nextNonWhitespace()
		if err != nil {
			return TopLevelJSONStringLocation{}, fmt.Errorf("read JSON object delimiter: %w", err)
		}
		switch next {
		case ',':
			afterComma = true
			continue
		case '}':
			goto done
		default:
			return TopLevelJSONStringLocation{}, errors.New("JSON object field is missing comma")
		}
	}

done:
	if err := scanner.expectEOF(); err != nil {
		return TopLevelJSONStringLocation{}, err
	}
	if lastTargetWasNonString {
		return TopLevelJSONStringLocation{}, fmt.Errorf("top-level JSON field %q must be a string", field)
	}
	if !found {
		return TopLevelJSONStringLocation{}, fmt.Errorf("%w: %s", ErrTopLevelJSONStringNotFound, field)
	}
	return location, nil
}

// locateErrorClass 把两类实现的错误归一到可比较的分类上：语法/IO 错误的具体
// 文案由各自解析器决定，不要求逐字相同；对外契约是「成功 / 未找到 / 目标
// 非字符串 / 超长 / 其它错误」五类。
func locateErrorClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrTopLevelJSONStringNotFound):
		return "notfound"
	case strings.Contains(err.Error(), "must be a string"):
		return "mustbestring"
	case strings.Contains(err.Error(), "exceeds"):
		return "exceeds"
	default:
		return "other"
	}
}

func requireSameLocateOutcome(t *testing.T, body []byte, field string) TopLevelJSONStringLocation {
	t.Helper()
	refLocation, refErr := locateTopLevelJSONStringReference(bytes.NewReader(body), field)
	gotLocation, gotErr := LocateTopLevelJSONString(bytes.NewReader(body), field)

	require.Equal(t, locateErrorClass(refErr), locateErrorClass(gotErr),
		"error class mismatch: ref=%v got=%v body=%q", refErr, gotErr, truncateForLog(body))
	if refErr != nil {
		return gotLocation
	}
	require.Equal(t, refLocation, gotLocation, "location mismatch body=%q", truncateForLog(body))

	// splice 正确性的硬断言：Start/End 必须精确框住原始 JSON 字符串 token，
	// 且解码后等于 Value。
	raw := body[gotLocation.Start:gotLocation.End]
	require.LessOrEqual(t, int64(2), int64(len(raw)), "raw token too short")
	require.Equal(t, byte('"'), raw[0], "raw token must start with quote")
	require.Equal(t, byte('"'), raw[len(raw)-1], "raw token must end with quote")
	var decoded string
	require.NoError(t, Unmarshal(raw, &decoded), "raw token must decode")
	require.Equal(t, gotLocation.Value, decoded, "raw token decode must equal Value")
	return gotLocation
}

func truncateForLog(body []byte) string {
	const limit = 200
	if len(body) <= limit {
		return string(body)
	}
	return string(body[:limit]) + "..."
}

func fixedLocateCorpus() [][]byte {
	return [][]byte{
		[]byte(`{"model":"abc"}`),
		[]byte(` { "model" : "abc" , "x" : 1 } `),
		[]byte(`{"model":"abc<d"}`),
		[]byte(`{"model":"中文 é 😀"}`),
		[]byte(`{"model":"escaped-key"}`),
		[]byte(`{"model":"first","model":"second"}`),
		[]byte(`{"model":null,"model":"last"}`),
		[]byte(`{"model":"first","model":null}`),
		[]byte(`{"model":123}`),
		[]byte(`{"model":["a","b"]}`),
		[]byte(`{"model":{"nested":"x"}}`),
		[]byte(`{"model":true}`),
		[]byte(`{"other":"value"}`),
		[]byte(`{}`),
		[]byte(`{"other":{"model":"nested-should-not-match"},"model":"top"}`),
		[]byte(`{"junk":{"a":{"b":[1,2,{"c":"d"}]}},"model":"m"}`),
		[]byte(`{"model":"a",}`),
		[]byte(`{"model" "a"}`),
		[]byte(`{"model":"a"} garbage`),
		[]byte(`{"model":"a"}{"model":"b"}`),
		[]byte(`{"model":"a"}
	`),
		[]byte(`[]`),
		[]byte(`"string-root"`),
		[]byte(`123`),
		[]byte(``),
		[]byte(`{"model":"中文值，含标点。"}`),
		[]byte(`{"model":"slash\/escape\"quote\\backslash"}`),
		[]byte(`{"model":"tab	inside"}`),
		[]byte(`{"model":"line` + "\n" + `break"}`),
	}
}

func TestLocateTopLevelJSONStringMatchesReference(t *testing.T) {
	for _, body := range fixedLocateCorpus() {
		requireSameLocateOutcome(t, body, "model")
	}
}

func TestLocateTopLevelJSONStringFieldValidation(t *testing.T) {
	body := []byte(`{"model":"a"}`)
	_, refErr := locateTopLevelJSONStringReference(bytes.NewReader(body), "   ")
	_, gotErr := LocateTopLevelJSONString(bytes.NewReader(body), "   ")
	require.Error(t, refErr)
	require.Error(t, gotErr)

	_, refErr = locateTopLevelJSONStringReference(nil, "model")
	_, gotErr = LocateTopLevelJSONString(nil, "model")
	require.Error(t, refErr)
	require.Error(t, gotErr)
}

func TestLocateTopLevelJSONStringInvalidUTF8(t *testing.T) {
	body := append(append([]byte(`{"model":"m`), 0xff), []byte(`n"}`)...)
	location := requireSameLocateOutcome(t, body, "model")
	require.Equal(t, "m�n", location.Value)
}

func TestLocateTopLevelJSONStringCaptureLimit(t *testing.T) {
	build := func(valueLen int) []byte {
		return []byte(`{"model":"` + strings.Repeat("a", valueLen) + `"}`)
	}
	// 旧实现口径：raw（含两侧引号）长度 <= maxTopLevelJSONStringCaptureBytes+2
	// 时可捕获，更长为超限错误。边界两侧各钉一例。
	requireSameLocateOutcome(t, build(maxTopLevelJSONStringCaptureBytes-2), "model")
	requireSameLocateOutcome(t, build(maxTopLevelJSONStringCaptureBytes-1), "model")
	requireSameLocateOutcome(t, build(maxTopLevelJSONStringCaptureBytes), "model")
	requireSameLocateOutcome(t, build(maxTopLevelJSONStringCaptureBytes+1), "model")
	requireSameLocateOutcome(t, build(maxTopLevelJSONStringCaptureBytes+2), "model")
}

// TestLocateTopLevelJSONStringDepthDifference 记录并钉住与旧实现的两处已知
// 行为差异（评审确认接受）：
//  1. 嵌套深度上限：旧 1000，新走 jsontext 默认 10000——两者都拒绝病态深度；
//  2. 病态大键（解码后超过 64KB 捕获上限）：旧实现按「未捕获」跳过比较，
//     新实现同样只按上限参与比较（见实现注释）。
func TestLocateTopLevelJSONStringDepthDifference(t *testing.T) {
	build := func(depth int) []byte {
		var sb strings.Builder
		sb.WriteString(`{"junk":`)
		for i := 0; i < depth; i++ {
			sb.WriteString(`{"a":`)
		}
		sb.WriteString(`"leaf"`)
		for i := 0; i < depth; i++ {
			sb.WriteString(`}`)
		}
		sb.WriteString(`,"model":"m"}`)
		return []byte(sb.String())
	}

	_, refErr := locateTopLevelJSONStringReference(bytes.NewReader(build(1001)), "model")
	require.Error(t, refErr, "旧实现超过 1000 深度必须报错")

	gotLocation, gotErr := LocateTopLevelJSONString(bytes.NewReader(build(1001)), "model")
	require.NoError(t, gotErr, "新实现 1001 深度在 jsontext 上限内")
	require.Equal(t, "m", gotLocation.Value)

	for _, impl := range []struct {
		name string
		fn   func(io.ReadSeeker, string) (TopLevelJSONStringLocation, error)
	}{
		{"reference", locateTopLevelJSONStringReference},
		{"new", LocateTopLevelJSONString},
	} {
		_, err := impl.fn(bytes.NewReader(build(10001)), "model")
		require.Error(t, err, "%s 在 10001 深度必须报错", impl.name)
	}
}

func TestLocateTopLevelJSONStringSeekContract(t *testing.T) {
	body := []byte(`{"model":"abc"}`)
	reader := bytes.NewReader(body)
	_, err := LocateTopLevelJSONString(reader, "model")
	require.NoError(t, err)
	first := make([]byte, 1)
	_, err = reader.Read(first)
	require.NoError(t, err)
	require.Equal(t, byte('{'), first[0], "结束后 source 必须复位到开头")
}

type failingReadSeeker struct {
	data   []byte
	pos    int
	failAt int
}

func (f *failingReadSeeker) Read(p []byte) (int, error) {
	if f.pos >= f.failAt {
		return 0, errors.New("injected read failure")
	}
	if f.pos >= len(f.data) {
		return 0, io.EOF
	}
	n := copy(p, f.data[f.pos:min(len(f.data), f.failAt)])
	f.pos += n
	return n, nil
}

func (f *failingReadSeeker) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekStart && offset == 0 {
		f.pos = 0
		return 0, nil
	}
	// 对照实现只使用 Seek(0)；其它形态不支持。
	return 0, errors.New("unsupported seek")
}

func TestLocateTopLevelJSONStringPropagatesReadErrors(t *testing.T) {
	body := []byte(`{"model":"abcdefghij"}`)
	refErr := func() error {
		_, err := locateTopLevelJSONStringReference(&failingReadSeeker{data: body, failAt: 12}, "model")
		return err
	}()
	gotErr := func() error {
		_, err := LocateTopLevelJSONString(&failingReadSeeker{data: body, failAt: 12}, "model")
		return err
	}()
	require.Error(t, refErr)
	require.Error(t, gotErr, "IO 错误必须上抛，不得吞成未找到")
	require.NotContains(t, gotErr.Error(), "not found")
}

func TestLocateTopLevelJSONStringMetadataInterop(t *testing.T) {
	// responses middleware 的元数据扫描用旧扫描器产出偏移，回放时与新版
	// Locate 的偏移必须一致（两套解析器在同一 body 上互操作）。
	bodies := fixedLocateCorpus()
	for _, body := range bodies {
		if locateErrorClass(func() error { _, err := locateTopLevelJSONStringReference(bytes.NewReader(body), "model"); return err }()) != "ok" {
			continue
		}
		refLocation, err := locateTopLevelJSONStringReference(bytes.NewReader(body), "model")
		require.NoError(t, err)
		gotLocation, err := LocateTopLevelJSONString(bytes.NewReader(body), "model")
		require.NoError(t, err)
		require.Equal(t, refLocation, gotLocation, "body=%q", truncateForLog(body))
	}
}

func TestLocateTopLevelJSONStringReplacementComposition(t *testing.T) {
	// 端到端：定位 + 替换读取器组合后的输出必须逐字节正确（模型名替换只
	// 改动目标 token，其余字节原样保留）。
	bodies := [][]byte{
		[]byte(`{"model":"old-model","messages":[{"role":"user","content":"hi < & 中文"}]}`),
		[]byte(` { "x" : 1 , "model" : "老模型" , "y" : [1,2,3] } `),
		[]byte(`{"model":"dup","model":"last-model","z":null}`),
	}
	for _, body := range bodies {
		location, err := LocateTopLevelJSONString(bytes.NewReader(body), "model")
		require.NoError(t, err)

		reader, err := NewTopLevelJSONStringReplacementReader(bytes.NewReader(body), int64(len(body)), location, "new-model")
		require.NoError(t, err)
		replaced, err := io.ReadAll(reader)
		require.NoError(t, err)

		expected := append([]byte(nil), body[:location.Start]...)
		expected = append(expected, `"new-model"`...)
		expected = append(expected, body[location.End:]...)
		require.Equal(t, string(expected), string(replaced), "body=%q", truncateForLog(body))

		var decoded struct {
			Model string `json:"model"`
		}
		require.NoError(t, Unmarshal(replaced, &decoded))
		require.Equal(t, "new-model", decoded.Model)
	}
}

// randomJSONDocument 生成带随机键序/嵌套/转义/空白的合法 JSON 文档，顶层
// 包含 0-3 个 model 键（值类型随机，含非字符串）。
func randomJSONDocument(rng *rand.Rand) []byte {
	var sb strings.Builder
	writeWs := func() {
		switch rng.Intn(4) {
		case 0:
			sb.WriteByte(' ')
		case 1:
			sb.WriteString(" \n ")
		case 2:
			sb.WriteString("\t")
		}
	}
	var writeValue func(depth int)
	writeValue = func(depth int) {
		switch rng.Intn(8) {
		case 0:
			sb.WriteString("null")
		case 1:
			sb.WriteString("true")
		case 2:
			sb.WriteString(fmt.Sprintf("%d", rng.Intn(1000)))
		case 3:
			sb.WriteString(fmt.Sprintf("%d.%de%d", rng.Intn(10), rng.Intn(10), rng.Intn(5)))
		case 4:
			sb.WriteString(`["a",1,null]`)
		case 5:
			if depth < 4 {
				sb.WriteString(`{"k":`)
				writeValue(depth + 1)
				sb.WriteString(`}`)
			} else {
				sb.WriteString(`"deep"`)
			}
		default:
			writeRandomString(rng, &sb)
		}
	}

	sb.WriteByte('{')
	writeWs()
	first := true
	fields := rng.Intn(4)
	for i := 0; i < fields; i++ {
		if !first {
			sb.WriteByte(',')
			writeWs()
		}
		first = false
		sb.WriteString(fmt.Sprintf("%q", fmt.Sprintf("key%d", rng.Intn(10))))
		writeWs()
		sb.WriteByte(':')
		writeWs()
		writeValue(0)
	}
	modelCount := rng.Intn(4)
	for i := 0; i < modelCount; i++ {
		if !first {
			sb.WriteByte(',')
			writeWs()
		}
		first = false
		sb.WriteString(`"model"`)
		writeWs()
		sb.WriteByte(':')
		writeWs()
		if rng.Intn(3) == 0 {
			writeValue(0)
		} else {
			writeRandomString(rng, &sb)
		}
	}
	writeWs()
	sb.WriteByte('}')
	sb.WriteString([]string{"", " ", "\n", "\t \n"}[rng.Intn(4)])
	return []byte(sb.String())
}

func writeRandomString(rng *rand.Rand, sb *strings.Builder) {
	alphabet := []string{
		"a", "Z", "0", " ", "中文", "カタ", "한글", "é", "😀",
		`<`, `é`, `😀`, `\"`, `\\`, `\/`, `\n`, `\t`,
		"<", "&", "%", "#", " ",
	}
	n := rng.Intn(12)
	sb.WriteByte('"')
	for i := 0; i < n; i++ {
		sb.WriteString(alphabet[rng.Intn(len(alphabet))])
	}
	sb.WriteByte('"')
}

func TestLocateTopLevelJSONStringRandomized(t *testing.T) {
	rng := rand.New(rand.NewSource(20261211))
	for i := 0; i < 300; i++ {
		body := randomJSONDocument(rng)
		requireSameLocateOutcome(t, body, "model")
	}
}

func BenchmarkLocateTopLevelJSONString(b *testing.B) {
	value := strings.Repeat("这段是用于填充请求体的中文内容，代表对话历史的一部分。", 40000)
	body := []byte(`{"model":"bench-model","messages":[{"role":"user","content":"` + value + `"}]}`)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := LocateTopLevelJSONString(bytes.NewReader(body), "model"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLocateTopLevelJSONStringReference(b *testing.B) {
	value := strings.Repeat("这段是用于填充请求体的中文内容，代表对话历史的一部分。", 40000)
	body := []byte(`{"model":"bench-model","messages":[{"role":"user","content":"` + value + `"}]}`)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := locateTopLevelJSONStringReference(bytes.NewReader(body), "model"); err != nil {
			b.Fatal(err)
		}
	}
}

func benchBodyMessagesArray(pieces, pieceLen int) []byte {
	var sb strings.Builder
	sb.WriteString(`{"model":"bench-model","messages":[`)
	for i := 0; i < pieces; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"role":"user","content":"`)
		sb.WriteString(strings.Repeat("中", pieceLen))
		sb.WriteString(`"}`)
	}
	sb.WriteString(`],"stream":true}`)
	return []byte(sb.String())
}

func BenchmarkLocateMessagesArrayNew(b *testing.B) {
	body := benchBodyMessagesArray(2000, 50)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := LocateTopLevelJSONString(bytes.NewReader(body), "model"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLocateMessagesArrayReference(b *testing.B) {
	body := benchBodyMessagesArray(2000, 50)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := locateTopLevelJSONStringReference(bytes.NewReader(body), "model"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestLocateTopLevelJSONStringFindsEscapedModel(t *testing.T) {
	body := []byte(`{
  "future_before": {"model":"nested-ignored"},
  "model": "client-\\\"model",
  "input": [{"type":"reasoning","encrypted_content":{"ciphertext":"opaque"}}],
  "future_after": {"model":"also-ignored"}
}`)

	location, err := LocateTopLevelJSONString(bytes.NewReader(body), "model")

	require.NoError(t, err)
	require.Equal(t, `client-\"model`, location.Value)
	require.Equal(t, []byte(`"client-\\\"model"`), body[location.Start:location.End])
}

func TestLocateTopLevelJSONStringAcceptsJSONSlashEscapesAndKeepsFinalModel(t *testing.T) {
	body := []byte(`{"model":"stale-model","input":[],"model":"https:\/\/example.test\/gpt-5.6-sol"}`)

	location, err := LocateTopLevelJSONString(bytes.NewReader(body), "model")

	require.NoError(t, err)
	require.Equal(t, "https://example.test/gpt-5.6-sol", location.Value)
	require.Equal(t, []byte(`"https:\/\/example.test\/gpt-5.6-sol"`), body[location.Start:location.End])

	replay, err := NewTopLevelJSONStringReplacementReader(
		bytes.NewReader(body),
		int64(len(body)),
		location,
		"upstream-gpt-5.6-sol",
	)
	require.NoError(t, err)
	replayed, err := io.ReadAll(replay)
	require.NoError(t, err)
	require.Equal(
		t,
		[]byte(`{"model":"stale-model","input":[],"model":"upstream-gpt-5.6-sol"}`),
		replayed,
	)
}

func TestLocateTopLevelJSONStringUsesFinalModelAfterEarlierNull(t *testing.T) {
	body := []byte(`{"model":null,"input":[],"model":"gpt-5.6-sol"}`)

	location, err := LocateTopLevelJSONString(bytes.NewReader(body), "model")

	require.NoError(t, err)
	require.Equal(t, "gpt-5.6-sol", location.Value)
	require.Equal(t, []byte(`"gpt-5.6-sol"`), body[location.Start:location.End])
}

func TestLocateTopLevelJSONStringRejectsFinalNonStringModel(t *testing.T) {
	body := []byte(`{"model":"gpt-5.6-sol","input":[],"model":null}`)

	_, err := LocateTopLevelJSONString(bytes.NewReader(body), "model")

	require.Error(t, err)
	require.Contains(t, err.Error(), "must be a string")
}

func TestTopLevelJSONStringReplacementReaderPreservesEverythingExceptModel(t *testing.T) {
	body := []byte(`{"future":{"model":"nested"},"model":"client-model","input":[{"type":"reasoning","encrypted_content":{"opaque":true}}],"tail":[1,2,3]}`)
	source := bytes.NewReader(body)
	location, err := LocateTopLevelJSONString(source, "model")
	require.NoError(t, err)

	replay, err := NewTopLevelJSONStringReplacementReader(source, int64(len(body)), location, "mapped-model-with-a-longer-name")
	require.NoError(t, err)

	got, err := io.ReadAll(replay)
	require.NoError(t, err)
	want := bytes.Replace(body, []byte(`"client-model"`), []byte(`"mapped-model-with-a-longer-name"`), 1)
	require.Equal(t, want, got)
	require.Equal(t, int64(len(want)), replay.ContentLength())
}

func TestTopLevelJSONStringReplacementReaderReplaysWithOneByteBuffer(t *testing.T) {
	body := []byte(`{"future":{"model":"nested"},"model":"client-model","input":[{"type":"reasoning","encrypted_content":"opaque"}],"tail":true}`)
	location, err := LocateTopLevelJSONString(bytes.NewReader(body), "model")
	require.NoError(t, err)

	replay, err := NewTopLevelJSONStringReplacementReader(
		bytes.NewReader(body),
		int64(len(body)),
		location,
		"mapped-model-with-a-longer-name",
	)
	require.NoError(t, err)

	buffer := make([]byte, 1)
	var replayed []byte
	for {
		count, readErr := replay.Read(buffer)
		replayed = append(replayed, buffer[:count]...)
		if readErr == io.EOF {
			break
		}
		require.NoError(t, readErr)
	}

	want := bytes.Replace(body, []byte(`"client-model"`), []byte(`"mapped-model-with-a-longer-name"`), 1)
	require.Equal(t, want, replayed)
	require.Equal(t, int64(len(want)), replay.ContentLength())
}

func TestLocateTopLevelJSONStringRejectsOversizedModel(t *testing.T) {
	modelName := strings.Repeat("m", maxTopLevelJSONStringCaptureBytes+1)
	body := []byte(`{"model":"` + modelName + `","input":[]}`)

	_, err := LocateTopLevelJSONString(bytes.NewReader(body), "model")

	require.Error(t, err)
	require.Contains(t, err.Error(), "exceeds")
}

func TestLocateTopLevelJSONStringRejectsMissingAndInvalidModel(t *testing.T) {
	tests := []struct {
		name string
		body string
		want error
	}{
		{
			name: "missing field",
			body: `{"input":[]}`,
			want: ErrTopLevelJSONStringNotFound,
		},
		{
			name: "non string field",
			body: `{"model":123,"input":[]}`,
			want: nil,
		},
		{
			name: "invalid trailing content",
			body: `{"model":"x"} trailing`,
			want: nil,
		},
		{
			name: "trailing comma",
			body: `{"model":"x",}`,
			want: nil,
		},
		{
			name: "nested trailing comma",
			body: `{"model":"x","future":{"nested":true,}}`,
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LocateTopLevelJSONString(strings.NewReader(tc.body), "model")
			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
		})
	}
}

func TestSizedReaderReportsUnexpectedEOF(t *testing.T) {
	reader, err := NewSizedReader(bytes.NewReader([]byte("short")), 6)
	require.NoError(t, err)

	_, err = io.ReadAll(reader)

	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

type noProgressReadSeeker struct{}

func (noProgressReadSeeker) Read(_ []byte) (int, error) {
	return 0, nil
}

func (noProgressReadSeeker) Seek(_ int64, _ int) (int64, error) {
	return 0, nil
}

func TestSizedReaderStopsAfterRepeatedEmptyReads(t *testing.T) {
	reader, err := NewSizedReader(noProgressReadSeeker{}, 1)
	require.NoError(t, err)

	_, err = reader.Read(make([]byte, 1))

	require.ErrorIs(t, err, io.ErrNoProgress)
}

func TestTopLevelJSONStringReplacementReaderRejectsInvalidLocation(t *testing.T) {
	_, err := NewTopLevelJSONStringReplacementReader(bytes.NewReader([]byte(`{"model":"x"}`)), 13, TopLevelJSONStringLocation{Start: 9, End: 2}, "mapped")
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrTopLevelJSONStringNotFound))
}

// 透传体重写按定位到的字节区间替换模型名。若定位只认精确小写键，
// {"model":"cheap","Model":"gpt-5"} 会被定位到 cheap 并改写它，而结构化解码
// 生效的是 gpt-5，改写后送往上游的仍是 cheap —— 上游模型名与计费依据分叉。
func TestLocateTopLevelJSONStringFoldsFieldNameCase(t *testing.T) {
	storage := strings.NewReader(`{"input":"x","model":"cheap","Model":"gpt-5"}`)
	location, err := LocateTopLevelJSONString(storage, "model")
	require.NoError(t, err)
	require.Equal(t, "gpt-5", location.Value)
	require.Equal(t, []byte(`"gpt-5"`), []byte(`{"input":"x","model":"cheap","Model":"gpt-5"}`)[location.Start:location.End])

	// 仅有大小写变体时也要能定位，与解码一样认它。
	onlyVariant := strings.NewReader(`{"MODEL":"gpt-5"}`)
	location, err = LocateTopLevelJSONString(onlyVariant, "model")
	require.NoError(t, err)
	require.Equal(t, "gpt-5", location.Value)

	var decoded struct {
		Model string `json:"model"`
	}
	require.NoError(t, Unmarshal([]byte(`{"MODEL":"gpt-5"}`), &decoded))
	require.Equal(t, decoded.Model, location.Value)
}
