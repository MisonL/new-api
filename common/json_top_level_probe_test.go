package common

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// referenceProbeTopLevel 是探测改造前的等价实现：jsontext 逐 token 遍历，
// SkipValue 会对被跳过的字符串做逐 rune UTF-8 校验。保留它作为差分参照，
// 语料矩阵里除「错误文案」外任何行为漂移都会被抓出来。
func referenceProbeTopLevel(source io.Reader, fields []string) (map[string]string, error) {
	decoder := NewJsonTextDecoder(source)
	token, err := decoder.ReadToken()
	if err != nil {
		return nil, fmt.Errorf("read JSON root: %w", err)
	}
	if token.Kind() != '{' {
		return nil, errors.New("root is not an object")
	}
	wanted := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		if field != "" {
			wanted[field] = struct{}{}
		}
	}
	values := make(map[string]string, len(wanted))
	for {
		keyToken, err := decoder.ReadToken()
		if err != nil {
			return nil, err
		}
		if keyToken.Kind() == '}' {
			break
		}
		if keyToken.Kind() != '"' {
			return nil, errors.New("field name must be a string")
		}
		key := keyToken.String()
		if _, ok := wanted[key]; !ok {
			if err := decoder.SkipValue(); err != nil {
				return nil, err
			}
			continue
		}
		switch decoder.PeekKind() {
		case 'n':
			if _, err := decoder.ReadToken(); err != nil {
				return nil, err
			}
			values[key] = ""
		case '"':
			valueToken, err := decoder.ReadToken()
			if err != nil {
				return nil, err
			}
			values[key] = valueToken.String()
		default:
			if err := decoder.SkipValue(); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("field %s must be a string", key)
		}
	}
	if _, err := decoder.ReadToken(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing content")
	}
	return values, nil
}

func probeCorpus() []string {
	deep := func(depth int) string {
		return `{"filler":` + strings.Repeat("[", depth) + `1` + strings.Repeat("]", depth) + `,"model":"m"}`
	}
	return []string{
		`{"model":"m"}`,
		`{}`,
		`{"other":1}`,
		`{"model":"m","group":"g"}`,
		`{"group":"g","model":"m","stream":true}`,
		`{"messages":[{"role":"user","content":"中文内容，很长，需要跳过"}],"model":"real"}`,
		`{"system":[{"type":"text","text":"model: 不应命中"}],"model":"top"}`,
		`{"model":"stale","model":"fresh"}`,
		`{"model":"stale","model":null}`,
		`{"model":null,"model":"fresh"}`,
		`{"model":"client-\"model\\path","group":"g\/1"}`,
		"{\"model\":\"m\xff\",\"text\":\"bad \xff bytes\"}",
		`{"model":"中文","n":1}`,
		`{"model":"😀"}`,
		`{"model":""}`,
		`{"model":"m"} `,
		`{"model":"m"}	`,
		" \n\t{\"model\" : \"m\" , \"x\" : [1,2,3] }  ",
		`{"model":123}`,
		`{"model":true}`,
		`{"model":[1]}`,
		`{"model":{"a":1}}`,
		`{"model":null,"group":1}`,
		`{"model":"m"} {"x":1}`,
		`{"model":"m"} garbage`,
		`{"model":"m",}`,
		`{"model":"m"`,
		`{"model":"m`,
		`{"model"`,
		`{"model":`,
		`{"model":"m","x":"unterminated}`,
		`{"model":"m","x":"bad \escape"}`,
		`{"model":"m","x":"bad \uzzzz"}`,
		`{"model":"m","x":"raw control 	at end"}`,
		`{"model":"m","x":"raw\nnewline"}`,
		`{"x":"` + strings.Repeat("跳", 60_000) + `","model":"m"}`,
		`{"x":"` + strings.Repeat("a", 200_000) + `","model":"m"}`,
		`{"x":` + deep(100) + `,"model":"m"}`,
		`{"x":` + deep(900) + `,"model":"m"}`,
		`[]`,
		`"x"`,
		`null`,
		`123`,
		``,
		`   `,
		`{`,
		`{"a"}`,
		`{"a"1}`,
		`{"model":"m","model":[`,
		`{"MODEL":"upper","model":"lower"}`,
	}
}

func TestProbeTopLevelStringFieldsMatchesReference(t *testing.T) {
	for _, body := range probeCorpus() {
		wantValues, wantErr := referenceProbeTopLevel(strings.NewReader(body), []string{"model", "group"})
		gotValues, gotErr := ProbeTopLevelStringFields(strings.NewReader(body), []string{"model", "group"})

		// 深度 >1000 的语料不在本矩阵内（扫描器统一上限），其余形状必须
		// 在「是否报错」与「采集到的值」两个维度上与参照一致。
		require.Equal(t, wantErr != nil, gotErr != nil, "error presence mismatch body=%.60q want=%v got=%v", body, wantErr, gotErr)
		if wantErr == nil && gotErr == nil {
			require.Equal(t, wantValues, gotValues, "value mismatch body=%.60q", body)
		}
	}
}

func TestProbeTopLevelStringFieldsSentinelErrors(t *testing.T) {
	_, err := ProbeTopLevelStringFields(strings.NewReader(`[]`), []string{"model"})
	require.ErrorIs(t, err, ErrTopLevelProbeRootNotObject)

	_, err = ProbeTopLevelStringFields(strings.NewReader(`{"model":"m"} {"x":1}`), []string{"model"})
	require.ErrorIs(t, err, ErrTopLevelProbeTrailingContent)

	_, err = ProbeTopLevelStringFields(strings.NewReader(`{"model":"m"} garbage`), []string{"model"})
	require.ErrorIs(t, err, ErrTopLevelProbeTrailingContent)

	_, err = ProbeTopLevelStringFields(strings.NewReader(`{"model":123}`), []string{"model"})
	require.EqualError(t, err, "field model must be a string")

	// 模型名超过捕获上限：显式报错，不静默当缺省。
	_, err = ProbeTopLevelStringFields(strings.NewReader(`{"model":"`+strings.Repeat("m", maxTopLevelJSONStringCaptureBytes+1)+`"}`), []string{"model"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "exceeds")

	_, err = ProbeTopLevelStringFields(nil, []string{"model"})
	require.Error(t, err)
}

func TestProbeTopLevelStringFieldsEmptyFieldList(t *testing.T) {
	values, err := ProbeTopLevelStringFields(strings.NewReader(`{"a":{"b":[1,2,3]},"c":"中"}`), nil)
	require.NoError(t, err)
	require.Empty(t, values)
}

// 1.4MB 中文体：固定选渠探测的对照形状（与 CR 中 6.7ms 的基线同量级）。
func probeBenchBody() []byte {
	var sb strings.Builder
	sb.WriteString(`{"model":"deepseek-v4-pro","group":"default","messages":[`)
	for i := 0; i < 1400; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"role":"user","content":[{"type":"text","text":"这是一段用于压测选渠探测的中文语料，包含标点与数字123。"}]}`)
	}
	sb.WriteString(`],"stream":true}`)
	return []byte(sb.String())
}

func BenchmarkProbeTopLevelBytes(b *testing.B) {
	body := probeBenchBody()
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ProbeTopLevelStringFields(bytes.NewReader(body), []string{"model", "group"}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkProbeTopLevelJSONTextReference(b *testing.B) {
	body := probeBenchBody()
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := referenceProbeTopLevel(bytes.NewReader(body), []string{"model", "group"}); err != nil {
			b.Fatal(err)
		}
	}
}
