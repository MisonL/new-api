package constant

var StreamingTimeout int
var DifyDebug bool
var MaxFileDownloadMB int
var StreamScannerMaxBufferMB int
var ForceStreamOption bool
var CountToken bool
var GetMediaToken bool
var GetMediaTokenNotStream bool
var UpdateTask bool
var MaxRequestBodyMB int

// RelayIdleConnTimeout 共享中继 Transport 保留空闲连接的上限秒数；0 表示不设（Go 的
// 语义是永不过期）。直连与显式代理（http/https、socks5）共用同一个取值。
var RelayIdleConnTimeout int

// RelayMaxConnsPerHost 单个上游主机的在途连接上限；0 表示不限制（保持既有行为）。
// 非 0 时超出部分的请求在 Transport 内排队等待空闲连接，不新建连接也不报错。
var RelayMaxConnsPerHost int

// RelayResponseHeaderTimeout 共享中继 Transport 等待上游响应头的秒数；0 表示不设
var RelayResponseHeaderTimeout int
var AnonymousRequestBodyLimitKB int
var AzureDefaultAPIVersion string
var NotifyLimitCount int
var NotificationLimitDurationMinute int
var GenerateDefaultToken bool
var ErrorLogEnabled bool
var TaskQueryLimit int
var TaskTimeoutMinutes int

// temporary variable for sora patch, will be removed in future
var TaskPricePatches []string

// TrustedRedirectDomains is a list of trusted domains for redirect URL validation.
// Domains support subdomain matching (e.g., "example.com" matches "sub.example.com").
var TrustedRedirectDomains []string
