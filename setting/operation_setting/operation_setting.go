package operation_setting

import (
	"strings"
	"sync/atomic"
)

var DemoSiteEnabled = false
var SelfUseModeEnabled = false

// 出厂自动禁用关键词。只在包初始化时构造，之后不再改写。
var defaultAutomaticDisableKeywords = []string{
	"Your credit balance is too low",
	"This organization has been disabled.",
	"You exceeded your current quota",
	"Permission denied",
	"The security token included in the request is invalid",
	"Operation not allowed",
	"Your account is not authorized",
}

// 关键词列表在中继热路径上被无锁读取（渠道自动禁用判定），管理端保存设置会
// 整体替换切片；直接赋值与并发读取构成数据竞争。写方解析出新切片后原子
// 发布，读者只 Load 当前指针；已发布的切片不再被改写。快照只读，调用方
// 不得修改返回切片。
var automaticDisableKeywords atomic.Pointer[[]string]

func init() {
	automaticDisableKeywords.Store(&defaultAutomaticDisableKeywords)
}

// AutomaticDisableKeywordsSnapshot 返回当前关键词快照，只读。
func AutomaticDisableKeywordsSnapshot() []string {
	pointer := automaticDisableKeywords.Load()
	if pointer == nil {
		return nil
	}
	return *pointer
}

func AutomaticDisableKeywordsToString() string {
	return strings.Join(AutomaticDisableKeywordsSnapshot(), "\n")
}

func AutomaticDisableKeywordsFromString(s string) {
	keywords := make([]string, 0)
	for _, keyword := range strings.Split(s, "\n") {
		keyword = strings.ToLower(strings.TrimSpace(keyword))
		if keyword != "" {
			keywords = append(keywords, keyword)
		}
	}
	automaticDisableKeywords.Store(&keywords)
}
