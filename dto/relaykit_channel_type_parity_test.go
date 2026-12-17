package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
)

// relaykit/dto 不能 import 宿主 constant 包（relayconvert 边界门禁禁止），
// 所以渠道类型码在 kit 侧另有一份常量（relaykit/dto/channel_type_codes.go）。
// 两份值必须逐一相等：渠道类型码是持久化在 channel 表里的整数，漂移会让
// 存量渠道在新旧常量之间被错判。
func TestRelaykitChannelTypeCodesMatchHostConstants(t *testing.T) {
	cases := []struct {
		name     string
		host     int
		relaykit int
	}{
		{"OpenAI", constant.ChannelTypeOpenAI, relaykitdto.ChannelTypeOpenAI},
		{"Azure", constant.ChannelTypeAzure, relaykitdto.ChannelTypeAzure},
		{"OpenAIMax", constant.ChannelTypeOpenAIMax, relaykitdto.ChannelTypeOpenAIMax},
		{"OhMyGPT", constant.ChannelTypeOhMyGPT, relaykitdto.ChannelTypeOhMyGPT},
		{"Custom", constant.ChannelTypeCustom, relaykitdto.ChannelTypeCustom},
		{"AILS", constant.ChannelTypeAILS, relaykitdto.ChannelTypeAILS},
		{"AIProxy", constant.ChannelTypeAIProxy, relaykitdto.ChannelTypeAIProxy},
		{"API2GPT", constant.ChannelTypeAPI2GPT, relaykitdto.ChannelTypeAPI2GPT},
		{"AIGC2D", constant.ChannelTypeAIGC2D, relaykitdto.ChannelTypeAIGC2D},
		{"Ali", constant.ChannelTypeAli, relaykitdto.ChannelTypeAli},
		{"360", constant.ChannelType360, relaykitdto.ChannelType360},
		{"OpenRouter", constant.ChannelTypeOpenRouter, relaykitdto.ChannelTypeOpenRouter},
		{"FastGPT", constant.ChannelTypeFastGPT, relaykitdto.ChannelTypeFastGPT},
		{"Perplexity", constant.ChannelTypePerplexity, relaykitdto.ChannelTypePerplexity},
		{"LingYiWanWu", constant.ChannelTypeLingYiWanWu, relaykitdto.ChannelTypeLingYiWanWu},
		{"Cloudflare", constant.ChannelCloudflare, relaykitdto.ChannelCloudflare},
		{"DeepSeek", constant.ChannelTypeDeepSeek, relaykitdto.ChannelTypeDeepSeek},
		{"VolcEngine", constant.ChannelTypeVolcEngine, relaykitdto.ChannelTypeVolcEngine},
		{"Xinference", constant.ChannelTypeXinference, relaykitdto.ChannelTypeXinference},
		{"Xai", constant.ChannelTypeXai, relaykitdto.ChannelTypeXai},
		{"Codex", constant.ChannelTypeCodex, relaykitdto.ChannelTypeCodex},
		{"Agnes", constant.ChannelTypeAgnes, relaykitdto.ChannelTypeAgnes},
	}
	for _, c := range cases {
		if c.host != c.relaykit {
			t.Errorf("渠道类型码 %s 漂移：宿主 constant=%d，relaykit/dto=%d",
				c.name, c.host, c.relaykit)
		}
	}
	if len(cases) != 22 {
		t.Fatalf("渠道类型码用例数=%d，期望 22", len(cases))
	}
}
