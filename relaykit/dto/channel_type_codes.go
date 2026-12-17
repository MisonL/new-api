package dto

// Channel type codes used by the channel-capability defaults in this package.
// They mirror the host's constant.ChannelType* values (persisted in the
// channel table) without importing the host constant package, which the
// relaykit boundary forbids. A host-side test pins every value against
// constant.ChannelType* so the two sides cannot drift silently.

const (
	ChannelTypeOpenAI      = 1
	ChannelTypeAzure       = 3
	ChannelTypeOpenAIMax   = 6
	ChannelTypeOhMyGPT     = 7
	ChannelTypeCustom      = 8
	ChannelTypeAILS        = 9
	ChannelTypeAIProxy     = 10
	ChannelTypeAPI2GPT     = 12
	ChannelTypeAIGC2D      = 13
	ChannelTypeAli         = 17
	ChannelType360         = 19
	ChannelTypeOpenRouter  = 20
	ChannelTypeFastGPT     = 22
	ChannelTypePerplexity  = 27
	ChannelTypeLingYiWanWu = 31
	ChannelCloudflare      = 39
	ChannelTypeDeepSeek    = 43
	ChannelTypeVolcEngine  = 45
	ChannelTypeXinference  = 47
	ChannelTypeXai         = 48
	ChannelTypeCodex       = 57
	ChannelTypeAgnes       = 58
)
