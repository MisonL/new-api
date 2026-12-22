package common

import "errors"

// reasoning_effort 在跨协议转换阶段的两类失败，语义不同，调用方的处置也不同：
//
//   - ErrReasoningEffortInvalid：客户端传来的档位本身不在取值表里。换任何渠道都不会
//     变好，应作为 400 客户端错误返回，并允许跳过重试。
//   - ErrReasoningEffortUnsupportedByModel：档位有效，但当前命中的模型渠道表达不了
//     （例如只认 thinking.budget_tokens 的 Claude 渠道收到 max）。同一请求换一个
//     OpenAI 型渠道可能成功，因此不能标成 SkipRetry。
var (
	ErrReasoningEffortInvalid            = errors.New("reasoning_effort 取值无效")
	ErrReasoningEffortUnsupportedByModel = errors.New("reasoning_effort 档位不被当前模型渠道支持")
)
