package service

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type TokenDetails struct {
	TextTokens  int
	AudioTokens int
}

type QuotaInfo struct {
	InputDetails  TokenDetails
	OutputDetails TokenDetails
	ModelName     string
	UsePrice      bool
	ModelPrice    float64
	ModelRatio    float64
	GroupRatio    float64
	// 以下三个倍率来自请求开始时冻结的 PriceData。终态与逐 turn 必须同源：
	// 若这里回查实时配置，连接期间改倍率会让同一请求按两套价格计算。
	//
	// 0 是合法倍率（未定价模型靠它 fail-closed），因此"值为 0"与"没有快照"
	// 必须分开表达：只有 HasFrozenRatios 为 false 的按次计费/分档表达式路径
	// 才回查实时配置，这两条路径分别走 UsePrice 分支或由表达式结算覆盖。
	CompletionRatio      float64
	AudioRatio           float64
	AudioCompletionRatio float64
	CacheRatio           float64
	// ImageRatio 只作用于输入图像 token（PromptTokensDetails.ImageTokens），
	// 与文本路径 calculateTextQuotaSummary 同口径。输出图像 token 不按
	// ImageRatio 计价，只有分档表达式的 img_o 覆盖它。
	// 调用方按冻结快照解析后填入本字段（已含冻结/实时的选择），
	// 与 CompletionRatio 等字段不同，calculateAudioQuota 不再二次 pickRatio，
	// 以免结算金额与日志分项各查一次配置。
	ImageRatio float64
	// ImageTokens 是输入图像 token。它不属于 InputDetails.TextTokens（缺省
	// 文本回推时显式扣除），因此与缓存拆分不存在重叠。
	ImageTokens int
	// CachedTokens 是输入文本 token 中命中缓存的部分，按 CacheRatio 折算；
	// 它必须小于等于 InputDetails.TextTokens，超出部分由调用方夹取。
	CachedTokens    int
	HasFrozenRatios bool
}

func hasCustomModelRatio(modelName string, currentRatio float64) bool {
	defaultRatio, exists := ratio_setting.GetDefaultModelRatioMap()[modelName]
	if !exists {
		return true
	}
	return currentRatio != defaultRatio
}

// pickRatio 优先返回请求开始时冻结的倍率，仅在调用方声明没有快照
// （按次计费与分档表达式路径不填这三个字段）时才回查实时配置。不能用
// "值大于 0"判断存在性：0 是合法倍率，被当成缺失会让本应免费的输出去按
// 管理员事后调整的实时价格扣费。
func pickRatio(hasFrozen bool, frozen float64, live func() float64) float64 {
	if hasFrozen {
		return frozen
	}
	return live()
}

func calculateAudioQuota(info QuotaInfo) int {
	if info.UsePrice {
		modelPrice := decimal.NewFromFloat(info.ModelPrice)
		quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		groupRatio := decimal.NewFromFloat(info.GroupRatio)

		quota := modelPrice.Mul(quotaPerUnit).Mul(groupRatio)
		return common.SafeQuotaIntFromDecimal(quota, false)
	}

	completionRatio := decimal.NewFromFloat(pickRatio(info.HasFrozenRatios, info.CompletionRatio, func() float64 {
		return ratio_setting.GetCompletionRatio(info.ModelName)
	}))
	audioRatio := decimal.NewFromFloat(pickRatio(info.HasFrozenRatios, info.AudioRatio, func() float64 {
		return ratio_setting.GetAudioRatio(info.ModelName)
	}))
	audioCompletionRatio := decimal.NewFromFloat(pickRatio(info.HasFrozenRatios, info.AudioCompletionRatio, func() float64 {
		return ratio_setting.GetAudioCompletionRatio(info.ModelName)
	}))

	groupRatio := decimal.NewFromFloat(info.GroupRatio)
	modelRatio := decimal.NewFromFloat(info.ModelRatio)
	ratio := groupRatio.Mul(modelRatio)

	inputTextTokens := decimal.NewFromInt(int64(info.InputDetails.TextTokens))
	outputTextTokens := decimal.NewFromInt(int64(info.OutputDetails.TextTokens))
	inputAudioTokens := decimal.NewFromInt(int64(info.InputDetails.AudioTokens))
	outputAudioTokens := decimal.NewFromInt(int64(info.OutputDetails.AudioTokens))

	// 输入图像与文本路径同口径：图像 token 不属于文本输入，单独乘
	// ImageRatio；冻结倍率为 0 时图像免费。倍率由调用方解析（冻结快照优先），
	// 这里不再回查实时配置，保证结算金额与日志分项同值。
	imageRatio := decimal.NewFromFloat(info.ImageRatio)
	imageTokensWithRatio := decimal.Zero
	if info.ImageTokens > 0 {
		imageTokensWithRatio = decimal.NewFromInt(int64(info.ImageTokens)).Mul(imageRatio)
	}

	// 缓存命中的输入与文本计费同一口径：命中部分从全价输入里扣除，再按
	// CacheRatio 折算后加回。realtime 上游把 cached_tokens 报告为输入分类
	// 的子集，因此这里的上限是文本输入 token。
	cachedWithRatio := decimal.Zero
	if info.CachedTokens > 0 {
		cachedTokens := info.CachedTokens
		if cachedTokens > info.InputDetails.TextTokens {
			cachedTokens = info.InputDetails.TextTokens
		}
		dc := decimal.NewFromInt(int64(cachedTokens))
		inputTextTokens = inputTextTokens.Sub(dc)
		cachedWithRatio = dc.Mul(decimal.NewFromFloat(info.CacheRatio))
	}

	quota := decimal.Zero
	quota = quota.Add(inputTextTokens)
	quota = quota.Add(cachedWithRatio)
	quota = quota.Add(imageTokensWithRatio)
	quota = quota.Add(outputTextTokens.Mul(completionRatio))
	quota = quota.Add(inputAudioTokens.Mul(audioRatio))
	quota = quota.Add(outputAudioTokens.Mul(audioRatio).Mul(audioCompletionRatio))

	quota = quota.Mul(ratio)

	// If ratio is not zero and quota is less than or equal to zero, set quota to 1
	if !ratio.IsZero() && quota.LessThanOrEqual(decimal.Zero) {
		quota = decimal.NewFromInt(1)
	}

	return common.SafeQuotaIntFromDecimal(quota, true)
}

func PreWssConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.RealtimeUsage, totalUsage *dto.RealtimeUsage) error {
	// 定价一律取 relayInfo.PriceData：它是请求开始时冻结的快照，
	// 与终态 PostWssConsumeQuota 同源；逐 turn 若另取实时配置，会与结算
	// delta 打架。relayInfo.UsePrice 在全仓没有赋值点，不能作为判据。
	modelName := relayInfo.OriginModelName
	usePrice := relayInfo.PriceData.UsePrice
	modelPrice := relayInfo.PriceData.ModelPrice
	modelRatio := relayInfo.PriceData.ModelRatio
	groupRatio := relayInfo.PriceData.GroupRatioInfo.GroupRatio

	// 订阅计费与钱包余额无关：订阅用户钱包可能为 0，钱包检查只对钱包计费生效。
	isSubscriptionBilling := relayInfo.BillingSource == BillingSourceSubscription

	// 图像倍率只在没有冻结快照时回查实时配置。0 是合法倍率（未定价图像），
	// 存在性由 RatiosFrozen 表达，不能用 0 值判缺失。逐 turn 与终态必须同源，
	// 否则逐 turn 直扣与结算 delta 会按两套价格计算。
	imageRatio := decimal.NewFromFloat(pickRatio(relayInfo.PriceData.RatiosFrozen, relayInfo.PriceData.ImageRatio, func() float64 {
		imageRatio, _ := ratio_setting.GetImageRatio(modelName)
		return imageRatio
	}))

	var userQuota int
	if !isSubscriptionBilling {
		var err error
		userQuota, err = model.GetUserQuota(relayInfo.UserId, false)
		if err != nil {
			return err
		}
	}

	token, err := model.GetTokenByKey(strings.TrimPrefix(relayInfo.TokenKey, "sk-"), false)
	if err != nil {
		return err
	}

	textInputTokens := usage.InputTokenDetails.TextTokens
	textOutTokens := usage.OutputTokenDetails.TextTokens
	audioInputTokens := usage.InputTokenDetails.AudioTokens
	audioOutTokens := usage.OutputTokenDetails.AudioTokens

	// 自动分组在渠道选择阶段已由 HandleGroupRatio 写进
	// PriceData.GroupRatioInfo（含用户专属倍率）；这里只记录选中的分组名，
	// 用于日志与亲和性口径。倍率仍取冻结快照，不能改用实时配置。
	if autoGroup, exists := common.GetContextKey(ctx, constant.ContextKeyAutoGroup); exists {
		if group, ok := autoGroup.(string); ok && group != "" {
			relayInfo.UsingGroup = group
		}
	}

	quotaInfo := QuotaInfo{
		InputDetails: TokenDetails{
			TextTokens:  textInputTokens,
			AudioTokens: audioInputTokens,
		},
		OutputDetails: TokenDetails{
			TextTokens:  textOutTokens,
			AudioTokens: audioOutTokens,
		},
		ModelName:            modelName,
		UsePrice:             usePrice,
		ModelPrice:           modelPrice,
		ModelRatio:           modelRatio,
		GroupRatio:           groupRatio,
		CompletionRatio:      relayInfo.PriceData.CompletionRatio,
		AudioRatio:           relayInfo.PriceData.AudioRatio,
		AudioCompletionRatio: relayInfo.PriceData.AudioCompletionRatio,
		CacheRatio: pickRatio(relayInfo.PriceData.RatiosFrozen, relayInfo.PriceData.CacheRatio, func() float64 {
			cacheRatio, _ := ratio_setting.GetCacheRatio(modelName)
			return cacheRatio
		}),
		ImageRatio:      imageRatio.InexactFloat64(),
		ImageTokens:     usage.InputTokenDetails.ImageTokens,
		CachedTokens:    usage.InputTokenDetails.CachedTokens,
		HasFrozenRatios: relayInfo.PriceData.RatiosFrozen,
	}

	quota := calculateAudioQuota(quotaInfo)

	if !isSubscriptionBilling && userQuota < quota {
		return fmt.Errorf("user quota is not enough, user quota: %s, need quota: %s", logger.FormatQuota(userQuota), logger.FormatQuota(quota))
	}

	if !token.UnlimitedQuota && token.RemainQuota < quota {
		return fmt.Errorf("token quota is not enough, token remain quota: %s, need quota: %s", logger.FormatQuota(token.RemainQuota), logger.FormatQuota(quota))
	}

	if relayInfo.Billing != nil {
		// 逐 turn 的增量消耗并入计费会话：把已消耗额度累加进预扣值，收尾的
		// PostWssConsumeQuota 按 delta = 实际用量 - 预扣 结算，只补差额。
		// 若这里直接调 PostConsumeQuota 直扣，同一份用量会在终态结算时再扣一次。
		reserveTarget := relayInfo.Billing.GetPreConsumedQuota() + quota
		// tiered 模型的 PriceData 只带分组倍率与预扣额度，ModelRatio 为 0，
		// calculateAudioQuota 恒得 0：逐 turn 预留与余额守卫全部失效，低余额
		// 用户可在整个连接期间继续产生用量，终态结算才按表达式把余额扣成负数。
		// 这里按同一张冻结快照对累计用量求应计额度作为预留目标；终态仍按合计
		// 重算并用 delta 补差，不会重复扣费。
		if relayInfo.TieredBillingSnapshot != nil {
			tieredUsage := totalUsage
			if tieredUsage == nil {
				tieredUsage = usage
			}
			usedVars := billingexpr.UsedVars(relayInfo.TieredBillingSnapshot.ExprString)
			if ok, tieredQuota, _ := TryTieredSettle(relayInfo, buildTieredTokenParamsFromRealtime(tieredUsage, usedVars)); ok && tieredQuota > reserveTarget {
				reserveTarget = tieredQuota
			}
		}
		if err = relayInfo.Billing.Reserve(reserveTarget); err != nil {
			return err
		}
	} else {
		if err = PostConsumeQuota(relayInfo, quota, 0, false); err != nil {
			return err
		}
	}
	logger.LogInfo(ctx, "realtime streaming consume quota success, quota: "+fmt.Sprintf("%d", quota))
	return nil
}

func PostWssConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, modelName string,
	usage *dto.RealtimeUsage, extraContent string) {

	var tieredResult *billingexpr.TieredResult
	var tieredUsedVars map[string]bool
	if snap := relayInfo.TieredBillingSnapshot; snap != nil {
		tieredUsedVars = billingexpr.UsedVars(snap.ExprString)
	}
	tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, buildTieredTokenParamsFromRealtime(usage, tieredUsedVars))
	if tieredOk {
		tieredResult = tieredRes
	}

	useTimeSeconds := time.Now().Unix() - relayInfo.StartTime.Unix()
	textInputTokens := usage.InputTokenDetails.TextTokens
	textOutTokens := usage.OutputTokenDetails.TextTokens

	audioInputTokens := usage.InputTokenDetails.AudioTokens
	audioOutTokens := usage.OutputTokenDetails.AudioTokens

	tokenName := ctx.GetString("token_name")
	// 结算与预扣必须同源：预扣（PreWssConsumeQuota）用 OriginModelName 查倍率，
	// 这里若用上游映射后的模型名，映射渠道会查到另一套倍率并写错日志口径。
	frozenRatios := relayInfo.PriceData.RatiosFrozen
	completionRatio := decimal.NewFromFloat(pickRatio(frozenRatios, relayInfo.PriceData.CompletionRatio, func() float64 {
		return ratio_setting.GetCompletionRatio(relayInfo.OriginModelName)
	}))
	audioRatio := decimal.NewFromFloat(pickRatio(frozenRatios, relayInfo.PriceData.AudioRatio, func() float64 {
		return ratio_setting.GetAudioRatio(relayInfo.OriginModelName)
	}))
	audioCompletionRatio := decimal.NewFromFloat(pickRatio(frozenRatios, relayInfo.PriceData.AudioCompletionRatio, func() float64 {
		return ratio_setting.GetAudioCompletionRatio(relayInfo.OriginModelName)
	}))
	// 与 PreWssConsumeQuota 同源：逐 turn 直扣已按冻结图像倍率计价，终态若丢弃
	// 图像 token，delta 会把已计入的金额退回去（或漏扣）。0 是合法倍率，
	// 存在性只看 RatiosFrozen。
	imageRatio := pickRatio(frozenRatios, relayInfo.PriceData.ImageRatio, func() float64 {
		imageRatio, _ := ratio_setting.GetImageRatio(relayInfo.OriginModelName)
		return imageRatio
	})

	modelRatio := relayInfo.PriceData.ModelRatio
	groupRatio := relayInfo.PriceData.GroupRatioInfo.GroupRatio
	modelPrice := relayInfo.PriceData.ModelPrice
	usePrice := relayInfo.PriceData.UsePrice
	// 计价与日志必须同一个 CacheRatio：结算按冻结快照折算命中缓存的输入，
	// 日志若固定写 0，用户看到的账单没有缓存折扣依据。
	cacheRatio := pickRatio(frozenRatios, relayInfo.PriceData.CacheRatio, func() float64 {
		cacheRatio, _ := ratio_setting.GetCacheRatio(relayInfo.OriginModelName)
		return cacheRatio
	})

	quotaInfo := QuotaInfo{
		InputDetails: TokenDetails{
			TextTokens:  textInputTokens,
			AudioTokens: audioInputTokens,
		},
		OutputDetails: TokenDetails{
			TextTokens:  textOutTokens,
			AudioTokens: audioOutTokens,
		},
		ModelName:            relayInfo.OriginModelName,
		UsePrice:             usePrice,
		ModelPrice:           modelPrice,
		ModelRatio:           modelRatio,
		GroupRatio:           groupRatio,
		CompletionRatio:      completionRatio.InexactFloat64(),
		AudioRatio:           audioRatio.InexactFloat64(),
		AudioCompletionRatio: audioCompletionRatio.InexactFloat64(),
		CacheRatio:           cacheRatio,
		ImageRatio:           imageRatio,
		ImageTokens:          usage.InputTokenDetails.ImageTokens,
		CachedTokens:         usage.InputTokenDetails.CachedTokens,
		HasFrozenRatios:      relayInfo.PriceData.RatiosFrozen,
	}

	quota := calculateAudioQuota(quotaInfo)
	if tieredOk {
		quota = tieredQuota
	}

	totalTokens := usage.TotalTokens
	var logContent string
	if !usePrice {
		logContent = fmt.Sprintf("模型倍率 %.2f，补全倍率 %.2f，音频倍率 %.2f，音频补全倍率 %.2f，分组倍率 %.2f",
			modelRatio, completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), groupRatio)
	} else {
		logContent = fmt.Sprintf("模型价格 %.2f，分组倍率 %.2f", modelPrice, groupRatio)
	}
	// 图像分项只在 ImageRatio 真正参与额度计算时写入：按次计费与分档表达式
	// 分别按 ModelPrice 或 img/img_o 计价，日志写 ImageRatio 会与实际金额不符。
	imageTokensCharged := !usePrice && !tieredOk && usage.InputTokenDetails.ImageTokens != 0
	if imageTokensCharged {
		logContent += fmt.Sprintf("，图像输入 %d tokens，图像倍率 %.2f", usage.InputTokenDetails.ImageTokens, imageRatio)
	}

	var usageStatsErr error
	// record all the consume log even if quota is 0
	if totalTokens == 0 {
		// in this case, must be some error happened
		// we cannot just return, because we may have to return the pre-consumed quota
		quota = 0
		logContent += "（可能是上游超时）"
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, "+
			"tokenId %d, model %s， pre-consumed quota %d", relayInfo.UserId, relayInfo.ChannelId, relayInfo.TokenId, modelName, relayInfo.FinalPreConsumedQuota))
	} else {
		usageStatsErr = RecordUsageStats(relayInfo.UserId, relayInfo.ChannelId, quota)
	}

	settleErr := SettleBilling(ctx, relayInfo, quota)

	// 日志与 quota_data 也按用户请求的模型名归集，与预扣、文本/音频结算一致；
	// 上游映射名会让按模型维度的对账与看板出现两套口径。
	logModel := relayInfo.OriginModelName
	if extraContent != "" {
		logContent += ", " + extraContent
	}
	other := GenerateWssOtherInfo(ctx, relayInfo, usage, modelRatio, groupRatio,
		completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), cacheRatio, modelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	if imageTokensCharged {
		// 与文本、音频路径的日志键一致：image_output 表示进入计费的输入图像 token。
		other["image"] = true
		other["image_ratio"] = imageRatio
		other["image_output"] = usage.InputTokenDetails.ImageTokens
	}
	if tieredResult != nil {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)
	}
	MarkUsageStatsFailure(ctx, relayInfo, quota, usageStatsErr, other)
	MarkSettleFailure(ctx, relayInfo, quota, settleErr, other)
	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     usage.InputTokens,
		CompletionTokens: usage.OutputTokens,
		ModelName:        logModel,
		TokenName:        tokenName,
		Quota:            quota,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(useTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
}

func CalcOpenRouterCacheCreateTokens(usage dto.Usage, priceData types.PriceData) int {
	if priceData.CacheCreationRatio == 1 {
		return 0
	}
	quotaPrice := priceData.ModelRatio / common.QuotaPerUnit
	promptCacheCreatePrice := quotaPrice * priceData.CacheCreationRatio
	promptCacheReadPrice := quotaPrice * priceData.CacheRatio
	completionPrice := quotaPrice * priceData.CompletionRatio

	cost, _ := usage.Cost.(float64)
	totalPromptTokens := float64(usage.PromptTokens)
	completionTokens := float64(usage.CompletionTokens)
	promptCacheReadTokens := float64(usage.PromptTokensDetails.CachedTokens)

	return int(math.Round((cost -
		totalPromptTokens*quotaPrice +
		promptCacheReadTokens*(quotaPrice-promptCacheReadPrice) -
		completionTokens*completionPrice) /
		(promptCacheCreatePrice - quotaPrice)))
}

func PostAudioConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, extraContent string) {
	// 错误路径上调用方可能没有 usage：与文本路径的 nil 语义保持一致，
	// 按零用量结算（差额结算会把整笔预扣退回），而不是空指针崩溃。
	if usage == nil {
		usage = &dto.Usage{}
	}
	var tieredUsedVars map[string]bool
	if snap := relayInfo.TieredBillingSnapshot; snap != nil {
		tieredUsedVars = billingexpr.UsedVars(snap.ExprString)
	}
	var tieredResult *billingexpr.TieredResult
	tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, BuildTieredTokenParams(usage, false, tieredUsedVars))
	if tieredOk {
		tieredResult = tieredRes
	}

	useTimeSeconds := time.Now().Unix() - relayInfo.StartTime.Unix()
	textInputTokens := usage.PromptTokensDetails.TextTokens
	textOutTokens := usage.CompletionTokenDetails.TextTokens

	audioInputTokens := usage.PromptTokensDetails.AudioTokens
	audioOutTokens := usage.CompletionTokenDetails.AudioTokens

	// text_tokens 在上游 usage 里是可选字段：早期 gpt-4o-audio-preview 与
	// 部分 OpenAI 兼容实现只报总量与 audio_tokens。缺省时按 0 计价会让整段
	// 文本输入与文本输出免费（音频路径与文本路径对同一 usage 金额相差极大）。
	// 显式给出时保持上游口径；缺省时按「总量 − 音频 − 图像」回推。图像 token
	// 从文本里扣除后必须按冻结 ImageRatio 单独计价（见 calculateAudioQuota），
	// 否则图像输入在音频路径等于免费，与文字路径口径不一致。
	derivedTextInput := usage.PromptTokens - audioInputTokens - usage.PromptTokensDetails.ImageTokens
	if textInputTokens <= 0 && derivedTextInput > 0 {
		textInputTokens = derivedTextInput
		usage.PromptTokensDetails.TextTokens = derivedTextInput
	}
	derivedTextOutput := usage.CompletionTokens - audioOutTokens - usage.CompletionTokenDetails.ImageTokens
	if textOutTokens <= 0 && derivedTextOutput > 0 {
		textOutTokens = derivedTextOutput
		usage.CompletionTokenDetails.TextTokens = derivedTextOutput
	}

	tokenName := ctx.GetString("token_name")
	frozenRatios := relayInfo.PriceData.RatiosFrozen
	completionRatio := decimal.NewFromFloat(pickRatio(frozenRatios, relayInfo.PriceData.CompletionRatio, func() float64 {
		return ratio_setting.GetCompletionRatio(relayInfo.OriginModelName)
	}))
	audioRatio := decimal.NewFromFloat(pickRatio(frozenRatios, relayInfo.PriceData.AudioRatio, func() float64 {
		return ratio_setting.GetAudioRatio(relayInfo.OriginModelName)
	}))
	audioCompletionRatio := decimal.NewFromFloat(pickRatio(frozenRatios, relayInfo.PriceData.AudioCompletionRatio, func() float64 {
		return ratio_setting.GetAudioCompletionRatio(relayInfo.OriginModelName)
	}))
	// 图像倍率只在没有冻结快照时回查实时配置。0 是合法倍率（未定价模型
	// fail-closed），存在性由 RatiosFrozen 表达，不能用 0 值判缺失。
	imageRatio := pickRatio(frozenRatios, relayInfo.PriceData.ImageRatio, func() float64 {
		imageRatio, _ := ratio_setting.GetImageRatio(relayInfo.OriginModelName)
		return imageRatio
	})

	modelRatio := relayInfo.PriceData.ModelRatio
	groupRatio := relayInfo.PriceData.GroupRatioInfo.GroupRatio
	modelPrice := relayInfo.PriceData.ModelPrice
	usePrice := relayInfo.PriceData.UsePrice
	// 计价与日志必须同一个 CacheRatio：结算按冻结快照折算命中缓存的输入，
	// 日志若固定写 0，用户看到的账单没有缓存折扣依据。
	cacheRatio := pickRatio(frozenRatios, relayInfo.PriceData.CacheRatio, func() float64 {
		cacheRatio, _ := ratio_setting.GetCacheRatio(relayInfo.OriginModelName)
		return cacheRatio
	})

	quotaInfo := QuotaInfo{
		InputDetails: TokenDetails{
			TextTokens:  textInputTokens,
			AudioTokens: audioInputTokens,
		},
		OutputDetails: TokenDetails{
			TextTokens:  textOutTokens,
			AudioTokens: audioOutTokens,
		},
		ModelName:            relayInfo.OriginModelName,
		UsePrice:             usePrice,
		ModelPrice:           modelPrice,
		ModelRatio:           modelRatio,
		GroupRatio:           groupRatio,
		CompletionRatio:      completionRatio.InexactFloat64(),
		AudioRatio:           audioRatio.InexactFloat64(),
		AudioCompletionRatio: audioCompletionRatio.InexactFloat64(),
		CacheRatio:           cacheRatio,
		ImageRatio:           imageRatio,
		ImageTokens:          usage.PromptTokensDetails.ImageTokens,
		CachedTokens:         usage.PromptTokensDetails.CachedTokens,
		HasFrozenRatios:      relayInfo.PriceData.RatiosFrozen,
	}

	quota := calculateAudioQuota(quotaInfo)
	if tieredOk {
		quota = tieredQuota
	}

	totalTokens := usage.TotalTokens
	var logContent string
	if !usePrice {
		logContent = fmt.Sprintf("模型倍率 %.2f，补全倍率 %.2f，音频倍率 %.2f，音频补全倍率 %.2f，分组倍率 %.2f",
			modelRatio, completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), groupRatio)
	} else {
		logContent = fmt.Sprintf("模型价格 %.2f，分组倍率 %.2f", modelPrice, groupRatio)
	}
	// 图像分项只在 ImageRatio 真正参与额度计算时写入：按次计费与分档表达式
	// 分别按 ModelPrice 或 img/img_o 计价，日志写 ImageRatio 会与实际金额不符。
	imageTokensCharged := !usePrice && !tieredOk && usage.PromptTokensDetails.ImageTokens != 0
	if imageTokensCharged {
		logContent += fmt.Sprintf("，图像输入 %d tokens，图像倍率 %.2f", usage.PromptTokensDetails.ImageTokens, imageRatio)
	}

	var usageStatsErr error
	// record all the consume log even if quota is 0
	if totalTokens == 0 {
		// in this case, must be some error happened
		// we cannot just return, because we may have to return the pre-consumed quota
		quota = 0
		logContent += "（可能是上游超时）"
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, "+
			"tokenId %d, model %s， pre-consumed quota %d", relayInfo.UserId, relayInfo.ChannelId, relayInfo.TokenId, relayInfo.OriginModelName, relayInfo.FinalPreConsumedQuota))
	} else {
		usageStatsErr = RecordUsageStats(relayInfo.UserId, relayInfo.ChannelId, quota)
	}

	settleErr := SettleBilling(ctx, relayInfo, quota)

	logModel := relayInfo.OriginModelName
	if extraContent != "" {
		logContent += ", " + extraContent
	}
	other := GenerateAudioOtherInfo(ctx, relayInfo, usage, modelRatio, groupRatio,
		completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), cacheRatio, modelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	if imageTokensCharged {
		// 与文本路径 calculateTextQuotaSummary 的日志键保持一致：
		// image_output 沿用文本路径命名，含义是进入计费的输入图像 token。
		other["image"] = true
		other["image_ratio"] = imageRatio
		other["image_output"] = usage.PromptTokensDetails.ImageTokens
	}
	if tieredResult != nil {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)
	}
	MarkUsageStatsFailure(ctx, relayInfo, quota, usageStatsErr, other)
	MarkSettleFailure(ctx, relayInfo, quota, settleErr, other)
	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		ModelName:        logModel,
		TokenName:        tokenName,
		Quota:            quota,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(useTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
	if recordSample := perfmetrics.CaptureRelaySample(relayInfo, true, int64(usage.CompletionTokens)); recordSample != nil {
		releasePendingSample := perfmetrics.BeginPendingSample()
		gopool.Go(func() {
			defer releasePendingSample()
			recordSample()
		})
	}
}

func PreConsumeTokenQuota(relayInfo *relaycommon.RelayInfo, quota int) error {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if relayInfo.IsPlayground {
		return nil
	}
	if !relayInfo.TokenUnlimited {
		err := model.DecreaseTokenQuotaGuarded(relayInfo.TokenId, relayInfo.TokenKey, quota)
		if err != nil {
			if errors.Is(err, model.ErrTokenQuotaInsufficient) {
				return fmt.Errorf("token quota is not enough, need quota: %s", logger.FormatQuota(quota))
			}
			return err
		}
	} else {
		err := model.DecreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, quota)
		if err != nil {
			return err
		}
	}
	return nil
}

func PostConsumeQuota(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int, sendEmail bool) (err error) {

	// 1) Consume from wallet quota OR subscription item
	if relayInfo != nil && relayInfo.BillingSource == BillingSourceSubscription {
		if relayInfo.SubscriptionId == 0 {
			return errors.New("subscription id is missing")
		}
		delta := int64(quota)
		if delta != 0 {
			if err := model.PostConsumeUserSubscriptionDelta(relayInfo.SubscriptionId, delta); err != nil {
				return err
			}
			relayInfo.SubscriptionPostDelta += delta
		}
	} else {
		// Wallet
		if quota > 0 {
			err = model.DecreaseUserQuota(relayInfo.UserId, quota, false)
		} else {
			err = model.IncreaseUserQuota(relayInfo.UserId, -quota, false)
		}
		if err != nil {
			return err
		}
	}

	if !relayInfo.IsPlayground {
		if quota > 0 {
			err = model.DecreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, quota)
		} else {
			err = model.IncreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, -quota)
		}
		if err != nil {
			return err
		}
	}

	if sendEmail {
		if (quota + preConsumedQuota) != 0 {
			checkAndSendQuotaNotify(relayInfo, quota, preConsumedQuota)
		}
	}

	return nil
}

// PostConsumeQuotaGuarded与 PostConsumeQuota相同，但扣费在 SQL层带余额
// 守卫，且令牌层失败时回滚已扣的资金来源。
//
// 用于 Midjourney这类「先调上游、回来再按固定价格同步扣费」的路径：准入
// 检查读到的余额与真正扣减之间没有锁，并发请求都能通过检查。不带守卫的
// 扣减会把余额扣成负数；而「钱包已扣、令牌层失败」留下的半截状态又会被
// 调用方用 rowQuota=0掩盖（任务行不留可退款金额），失败退款不会回补钱包。
func PostConsumeQuotaGuarded(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int, sendEmail bool) error {
	if relayInfo == nil {
		return errors.New("relayInfo is nil")
	}
	//负额度是结算退款，不涉及新的扣减，沿用原实现。
	if quota <= 0 {
		return PostConsumeQuota(relayInfo, quota, preConsumedQuota, sendEmail)
	}

	if relayInfo.BillingSource == BillingSourceSubscription {
		if relayInfo.SubscriptionId == 0 {
			return errors.New("subscription id is missing")
		}
		if err := model.PostConsumeUserSubscriptionDelta(relayInfo.SubscriptionId, int64(quota)); err != nil {
			return err
		}
		relayInfo.SubscriptionPostDelta += int64(quota)
	} else {
		if err := model.DecreaseUserQuotaGuarded(relayInfo.UserId, quota); err != nil {
			return err
		}
	}

	if !relayInfo.IsPlayground {
		var tokenErr error
		if relayInfo.TokenUnlimited {
			tokenErr = model.DecreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, quota)
		} else {
			tokenErr = model.DecreaseTokenQuotaGuarded(relayInfo.TokenId, relayInfo.TokenKey, quota)
		}
		if tokenErr != nil {
			if rollbackErr := rollbackFundingCharge(relayInfo, quota); rollbackErr != nil {
				message := fmt.Sprintf("rollback funding charge failed after token quota error (userId=%d, quota=%d, requestId=%s): %s",
					relayInfo.UserId, quota, relayInfo.RequestId, rollbackErr.Error())
				common.SysError(message)
				// 资金回滚失败时钱包已少额度，任务行又按扣费失败清零，异步退款
				// 路径覆盖不到它。把回滚错误并进返回值，调用方 MarkSettleFailure
				// 会把它写进消费日志 other，留下可对账的记录。
				return fmt.Errorf("%w; %s", tokenErr, message)
			}
			return tokenErr
		}
	}

	if sendEmail {
		if (quota + preConsumedQuota) != 0 {
			checkAndSendQuotaNotify(relayInfo, quota, preConsumedQuota)
		}
	}
	return nil
}

// rollbackFundingCharge退还 PostConsumeQuotaGuarded已扣的资金来源。
func rollbackFundingCharge(relayInfo *relaycommon.RelayInfo, quota int) error {
	if relayInfo.BillingSource == BillingSourceSubscription {
		if err := model.PostConsumeUserSubscriptionDelta(relayInfo.SubscriptionId, -int64(quota)); err != nil {
			return err
		}
		relayInfo.SubscriptionPostDelta -= int64(quota)
		return nil
	}
	return model.IncreaseUserQuota(relayInfo.UserId, quota, false)
}

func checkAndSendQuotaNotify(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int) {
	gopool.Go(func() {
		userSetting := relayInfo.UserSetting
		threshold := common.QuotaRemindThreshold
		if userSetting.QuotaWarningThreshold != 0 {
			threshold = int(userSetting.QuotaWarningThreshold)
		}

		//noMoreQuota := userCache.Quota-(quota+preConsumedQuota) <= 0
		quotaTooLow := false
		consumeQuota := quota + preConsumedQuota
		if relayInfo.UserQuota-consumeQuota < threshold {
			quotaTooLow = true
		}
		if quotaTooLow {
			prompt := "您的额度即将用尽"
			topUpLink := fmt.Sprintf("%s/console/topup", system_setting.ServerAddress)

			// 根据通知方式生成不同的内容格式
			var content string
			var values []interface{}

			notifyType := userSetting.NotifyType
			if notifyType == "" {
				notifyType = dto.NotifyTypeEmail
			}

			if notifyType == dto.NotifyTypeBark {
				// Bark推送使用简短文本，不支持HTML
				content = "{{value}}，剩余额度：{{value}}，请及时充值"
				values = []interface{}{prompt, logger.FormatQuota(relayInfo.UserQuota)}
			} else if notifyType == dto.NotifyTypeGotify {
				content = "{{value}}，当前剩余额度为 {{value}}，请及时充值。"
				values = []interface{}{prompt, logger.FormatQuota(relayInfo.UserQuota)}
			} else {
				// 默认内容格式，适用于Email和Webhook（支持HTML）
				content = "{{value}}，当前剩余额度为 {{value}}，为了不影响您的使用，请及时充值。<br/>充值链接：<a href='{{value}}'>{{value}}</a>"
				values = []interface{}{prompt, logger.FormatQuota(relayInfo.UserQuota), topUpLink, topUpLink}
			}

			err := NotifyUser(relayInfo.UserId, relayInfo.UserEmail, relayInfo.UserSetting, dto.NewNotify(dto.NotifyTypeQuotaExceed, prompt, content, values))
			if err != nil {
				common.SysError(fmt.Sprintf("failed to send quota notify to user %d: %s", relayInfo.UserId, err.Error()))
			}
		}
	})
}

func checkAndSendSubscriptionQuotaNotify(relayInfo *relaycommon.RelayInfo) {
	gopool.Go(func() {
		if relayInfo == nil {
			return
		}
		if relayInfo.SubscriptionId == 0 || relayInfo.SubscriptionAmountTotal <= 0 {
			return
		}

		userSetting := relayInfo.UserSetting
		threshold := common.QuotaRemindThreshold
		if userSetting.QuotaWarningThreshold != 0 {
			threshold = int(userSetting.QuotaWarningThreshold)
		}

		usedAfter := relayInfo.SubscriptionAmountUsedAfterPreConsume + relayInfo.SubscriptionPostDelta
		remaining := relayInfo.SubscriptionAmountTotal - usedAfter
		if remaining >= int64(threshold) {
			return
		}

		prompt := "您的订阅额度即将用尽"
		topUpLink := fmt.Sprintf("%s/console/topup", system_setting.ServerAddress)

		var content string
		var values []interface{}
		notifyType := userSetting.NotifyType
		if notifyType == "" {
			notifyType = dto.NotifyTypeEmail
		}

		if notifyType == dto.NotifyTypeBark {
			content = "{{value}}，剩余额度：{{value}}，请及时充值"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining))}
		} else if notifyType == dto.NotifyTypeGotify {
			content = "{{value}}，当前剩余额度为 {{value}}，请及时充值。"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining))}
		} else {
			content = "{{value}}，当前剩余额度为 {{value}}，为了不影响您的使用，请及时充值。<br/>充值链接：<a href='{{value}}'>{{value}}</a>"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining)), topUpLink, topUpLink}
		}

		if err := NotifyUser(relayInfo.UserId, relayInfo.UserEmail, relayInfo.UserSetting, dto.NewNotify(dto.NotifyTypeQuotaExceed, prompt, content, values)); err != nil {
			common.SysError(fmt.Sprintf("failed to send subscription quota notify to user %d: %s", relayInfo.UserId, err.Error()))
		}
	})
}
