package common

import "sync/atomic"

// 出厂邮箱域名白名单。只在包初始化时构造，之后不再改写；显式发布空列表会
// 存成空切片而不是 nil，避免空列表被误当成「未配置」回退到出厂值。
var defaultEmailDomainWhitelist = []string{
	"gmail.com",
	"163.com",
	"126.com",
	"qq.com",
	"outlook.com",
	"hotmail.com",
	"icloud.com",
	"yahoo.com",
	"foxmail.com",
}

// 白名单在中继/注册热路径上被无锁读取，而管理端保存设置会整体替换切片。
// 切片头是三字（指针/长度/容量），直接赋值与并发读取构成数据竞争，撕裂读
// 可能把新指针和旧长度拼在一起。写方解析出新切片后原子发布，读者只 Load
// 当前指针；已发布的切片不再被改写，因此读取端无需加锁。快照只读，调用方
// 不得修改返回切片（需要修改时先复制）。
var emailDomainWhitelist atomic.Pointer[[]string]

func init() {
	emailDomainWhitelist.Store(&defaultEmailDomainWhitelist)
}

// SetEmailDomainWhitelist 原子发布新的邮箱域名白名单。
func SetEmailDomainWhitelist(list []string) {
	if list == nil {
		list = []string{}
	}
	emailDomainWhitelist.Store(&list)
}

// EmailDomainWhitelistSnapshot 返回当前白名单快照，只读。
func EmailDomainWhitelistSnapshot() []string {
	pointer := emailDomainWhitelist.Load()
	if pointer == nil {
		return nil
	}
	return *pointer
}
