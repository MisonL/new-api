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

// referenceProbeTopLevel 是探测的独立参照实现：jsontext 逐 token 遍历，
// SkipValue 会对被跳过的字符串做逐 rune UTF-8 校验（字节级实现刻意省掉这步）。
// 保留它作为差分参照，语料矩阵里除「错误文案」外任何行为漂移都会被抓出来。
//
// 键名口径与结构化解码一致：大小写折叠匹配，同一个目标键出现多次（含大小写
// 变体）时报歧义错误而不是取最后一次——取值口径必须与 common.Unmarshal 一致，
// 否则「探测用于选渠/计价的值」和「真正送往上游的值」会分叉。
func referenceProbeTopLevel(source io.Reader, fields []string) (map[string]string, error) {
	decoder := NewJsonTextDecoder(source)
	token, err := decoder.ReadToken()
	if err != nil {
		return nil, fmt.Errorf("read JSON root: %w", err)
	}
	if token.Kind() != '{' {
		return nil, errors.New("root is not an object")
	}
	targets := make([]string, 0, len(fields))
	for _, field := range fields {
		if field == "" {
			continue
		}
		duplicated := false
		for _, known := range targets {
			if strings.EqualFold(known, field) {
				duplicated = true
				break
			}
		}
		if !duplicated {
			targets = append(targets, field)
		}
	}
	values := make(map[string]string, len(targets))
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
		target, isTarget := "", false
		for _, candidate := range targets {
			if strings.EqualFold(key, candidate) {
				target, isTarget = candidate, true
				break
			}
		}
		if !isTarget {
			if err := decoder.SkipValue(); err != nil {
				return nil, err
			}
			continue
		}
		if _, seen := values[target]; seen {
			return nil, fmt.Errorf("duplicate target field %q", target)
		}
		switch decoder.PeekKind() {
		case 'n':
			if _, err := decoder.ReadToken(); err != nil {
				return nil, err
			}
			values[target] = ""
		case '"':
			valueToken, err := decoder.ReadToken()
			if err != nil {
				return nil, err
			}
			values[target] = valueToken.String()
		default:
			if err := decoder.SkipValue(); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("field %s must be a string", target)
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
		`{"model":"m","Model":"M"}`,
		`{"Model":"M","model":"m"}`,
		`{"MODEL":"m"}`,
		`{"Group":"G"}`,
		`{"group":"g","GROUP":"G","model":"m"}`,
		`{"GROUP":"G","group":"g","model":"m"}`,
		`{"mOdEl":"mixed"}`,
		`{"group":"real"," MODEL":"decoy","model":"decoy"}`,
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

// probeDecoderTarget 模拟真实解码目标：选渠、分组鉴权与计价按探测值决策，而
// 送往上游的请求体按结构化解码值走。两条链路必须同口径，否则就会出现
// 「按 A 分组选渠、按 B 分组取数」的越权与计费错配。
type probeDecoderTarget struct {
	Model string `json:"model"`
	Group string `json:"group"`
}

// TestProbeTopLevelStringFieldsAgreesWithStructuralDecode 钉住不变量：探测成功
// 时，采集到的值必须等于结构化解码的结果；探测失败要么是解码也失败，要么属于
// 刻意更严格的两类（目标键歧义重复、根不是对象）。
func TestProbeTopLevelStringFieldsAgreesWithStructuralDecode(t *testing.T) {
	for _, body := range probeCorpus() {
		var decoded probeDecoderTarget
		decodeErr := Unmarshal([]byte(body), &decoded)

		values, probeErr := ProbeTopLevelStringFields(strings.NewReader(body), []string{"model", "group"})
		if probeErr != nil {
			if decodeErr != nil {
				continue
			}
			require.True(t,
				errors.Is(probeErr, ErrTopLevelProbeAmbiguousField) ||
					errors.Is(probeErr, ErrTopLevelProbeRootNotObject),
				"body=%.80q 探测失败但解码成功，且不属于刻意更严格的两类: %v", body, probeErr)
			continue
		}
		require.NoError(t, decodeErr, "body=%.80q", body)
		require.Equal(t, decoded.Model, values["model"], "body=%.80q model 分叉", body)
		require.Equal(t, decoded.Group, values["group"], "body=%.80q group 分叉", body)
	}
}

// 大小写变体的重复键过去会让两条链路分叉（探测取精确大小写命中的那一次，
// jsonv2 按大小写不敏感取最后一次），现在必须显式拒绝而不是静默取其中一个。
func TestProbeTopLevelStringFieldsRejectsAmbiguousDuplicates(t *testing.T) {
	for _, body := range []string{
		`{"group":"default","Group":"svip"}`,
		`{"Group":"svip","group":"default"}`,
		`{"model":"cheap","Model":"gpt-5"}`,
		`{"model":"m","model":"m2"}`,
		`{"MODEL":"a","mOdEl":"b"}`,
		`{"group":"g","GROUP":null}`,
	} {
		_, err := ProbeTopLevelStringFields(strings.NewReader(body), []string{"model", "group"})
		require.ErrorIs(t, err, ErrTopLevelProbeAmbiguousField, "body=%.80q", body)
	}
}

// 仅大小写不同的键名过去完全取不到值（探测按精确键名匹配），现在必须折叠命中，
// 与解码结果保持一致。
func TestProbeTopLevelStringFieldsFoldsCaseVariants(t *testing.T) {
	values, err := ProbeTopLevelStringFields(strings.NewReader(`{"MODEL":"gpt-5","Group":"svip"}`), []string{"model", "group"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"model": "gpt-5", "group": "svip"}, values)

	var decoded probeDecoderTarget
	require.NoError(t, Unmarshal([]byte(`{"MODEL":"gpt-5","Group":"svip"}`), &decoded))
	require.Equal(t, decoded.Model, values["model"])
	require.Equal(t, decoded.Group, values["group"])

	// 目标键之间按调用方给定的拼写回填，不返回原始大小写。
	values, err = ProbeTopLevelStringFields(strings.NewReader(`{"Model":"m"}`), []string{"Model", "MODEL"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"Model": "m"}, values)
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
