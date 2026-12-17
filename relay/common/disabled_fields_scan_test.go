package common

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type disabledPresence struct {
	serviceTier, inferenceGeo, speed, store, safetyIdentifier, includeObfuscation bool
}

func legacyDisabledPresence(body []byte) disabledPresence {
	values := gjsonPresenceForTest(body)
	return disabledPresence{
		serviceTier:        values[0],
		inferenceGeo:       values[1],
		speed:              values[2],
		store:              values[3],
		safetyIdentifier:   values[4],
		includeObfuscation: values[5],
	}
}

// 原预筛的逐项存在性（gjson.GetManyBytes 六个 path）。
func gjsonPresenceForTest(body []byte) [6]bool {
	values := gjson.GetManyBytes(
		body,
		"service_tier",
		"inference_geo",
		"speed",
		"store",
		"safety_identifier",
		"stream_options.include_obfuscation",
	)
	var result [6]bool
	for i, value := range values {
		result[i] = value.Exists()
	}
	return result
}

func requireSameDisabledPresence(t *testing.T, body []byte) {
	t.Helper()
	a, b, c, d, e, f := scanDisabledFieldPresence(body)
	got := disabledPresence{a, b, c, d, e, f}
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		// 合法语料之外的分支在 TestRemoveDisabledFieldsMalformedInputLenient 覆盖。
		return
	}
	want := legacyDisabledPresence(body)
	require.Equal(t, want, got, "body=%s", body)
}

func TestScanDisabledFieldPresenceMatchesGjson(t *testing.T) {
	bodies := []string{
		`{"model":"m","messages":[{"role":"user","content":"hi"}]}`,
		`{"service_tier":"flex"}`,
		`{"service\\u005ftier":"flex"}`,
		`{"inference_geo":null,"speed":0,"store":false,"safety_identifier":""}`,
		`{"stream_options":{"include_obfuscation":true,"foo":1}}`,
		`{"stream_options":{"foo":1}}`,
		`{"stream_options":"not-an-object"}`,
		`{"stream_options":{"nested":{"include_obfuscation":true}}}`,
		`{"service_tier":1,"service_tier":2}`,
		`{"messages":[{"service_tier":"nested-only"}]}`,
		`{"speed":{"deep":[1,2,3]}}`,
		``,
		`{"messages":[{"role":"user"}],"store":true,"store":false}`,
		`{"stream_options":{"include_obfuscation":true},"store":1}`,
	}
	for _, body := range bodies {
		requireSameDisabledPresence(t, []byte(body))
	}

	rng := rand.New(rand.NewSource(20261212))
	fields := []string{
		`"service_tier":1`, `"inference_geo":null`, `"speed":false`, `"store":true`,
		`"safety_identifier":"x"`, `"stream_options":{"include_obfuscation":1}`,
		`"stream_options":{"foo":2}`, `"messages":[{"speed":1}]`, `"other":{"a":[1,2]}`,
		`"service\\u005ftier":1`,
	}
	for round := 0; round < 600; round++ {
		var sb strings.Builder
		sb.WriteByte('{')
		count := rng.Intn(8)
		for index := 0; index < count; index++ {
			if index > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(fields[rng.Intn(len(fields))])
		}
		sb.WriteByte('}')
		requireSameDisabledPresence(t, []byte(sb.String()))
	}
}

func TestHasRemovableDisabledFieldUsesSinglePass(t *testing.T) {
	settings := dto.ChannelOtherSettings{}
	body := []byte(`{"messages":[{"role":"user","content":"hi"}],"stream":true}`)
	require.False(t, hasRemovableDisabledField(body, settings))
	body = []byte(`{"messages":[],"service_tier":"flex"}`)
	require.True(t, hasRemovableDisabledField(body, settings))
}

// 畸形输入不在等价契约内：全部生产调用点的 body 都是本服务 Marshal 出的
// 合法 JSON（用户可控的 pass-through body 直接跳过本函数）。旧实现在整包
// Unmarshal 失败时原样返回；新实现基于 sjson，对截断输入可能做部分删除。
// 这里只钉住「不报错、不 panic」，并记录宽容行为的存在。
func TestRemoveDisabledFieldsMalformedInputLenient(t *testing.T) {
	settings := dto.ChannelOtherSettings{}
	for _, body := range []string{
		`not-json`,
		`{}trailing`,
		`{"service_tier":1`,
		`{"a":1,"speed":2,`,
		`[]`,
		``,
	} {
		out, err := RemoveDisabledFields([]byte(body), settings, false)
		require.NoError(t, err, "body=%s", body)
		_ = out // 允许部分删除或原样返回，均不影响合法路径语义
	}
}
