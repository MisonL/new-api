/**
 * 系统设置保存后的相关查询失效规则。
 *
 * 从 use-update-option.ts 抽出为纯函数，便于单测校验键集合：漏掉一个键的
 * 后果是保存后界面继续显示旧值，只有等 staleTime 过期（最长 5 分钟）或刷新
 * 才生效，而且没有任何提示。对应的后台字段来源：
 * - ['status']：controller/misc.go GetStatus
 * - ['notice']：controller/misc.go GetNotice（独立接口，不在 status 里）
 * - ['pricing']：controller/pricing.go GetPricing
 * - ['user-groups'] / ['user-self-groups']：密钥表单的分组列表
 */

export const STATUS_RELATED_KEYS = [
  'theme.frontend',
  'HeaderNavModules',
  'SidebarModulesAdmin',
  'Chats',
  'console_setting.announcements',
  'console_setting.announcements_enabled',
  'console_setting.api_info',
  'console_setting.api_info_enabled',
  'console_setting.faq',
  'console_setting.faq_enabled',
  'console_setting.uptime_kuma_enabled',
  'LogConsumeEnabled',
  'QuotaPerUnit',
  'USDExchangeRate',
  'DisplayInCurrencyEnabled',
  'DisplayTokenStatEnabled',
  'general_setting.quota_display_type',
  'general_setting.custom_currency_symbol',
  'general_setting.custom_currency_exchange_rate',
  // 充值价格：定价页按 status.price 换算币种，钱包充值页直接显示。
  'Price',
  // 密钥表单的自动分组默认开关读 status.default_use_auto_group。
  'DefaultUseAutoGroup',
  // 签到入口读 status.checkin_enabled。
  'checkin_setting.enabled',
  // 登录/注册页与演示模式读 status.self_use_mode_enabled / demo_site_enabled。
  'SelfUseModeEnabled',
  'DemoSiteEnabled',
  // 注册开关与邮箱验证读 status.register_enabled / password_register_enabled /
  // email_verification，登录注册页据此渲染。
  'RegisterEnabled',
  'PasswordRegisterEnabled',
  'EmailVerificationEnabled',
  // Turnstile 组件读 status.turnstile_check / turnstile_site_key。
  'TurnstileCheckEnabled',
  // 登录页 Passkey 按钮读 status.passkey_login。
  'passkey.enabled',
  // 性能面板入口读 status.perf_metrics_enabled。
  'perf_metrics_setting.enabled',
  // 登录注册页的协议勾选读 status.user_agreement_enabled /
  // privacy_policy_enabled，后台按这两个文本是否为空派生。
  'legal.user_agreement',
  'legal.privacy_policy',
]

// /api/pricing 的查询 staleTime 为 5 分钟，且没有其它失效点。
export const PRICING_RELATED_KEYS = [
  'ModelRatio',
  'CompletionRatio',
  'ModelPrice',
  'CacheRatio',
  'CreateCacheRatio',
  'ImageRatio',
  'AudioRatio',
  'AudioCompletionRatio',
  'GroupRatio',
  'TopupGroupRatio',
  'UserUsableGroups',
  'GroupGroupRatio',
  'GroupSpecialUsableGroup',
  'AutoGroups',
  'DefaultUseAutoGroup',
  'ExposeRatioEnabled',
]

const GROUP_PRICING_KEYS = [
  'GroupRatio',
  'TopupGroupRatio',
  'UserUsableGroups',
  'GroupGroupRatio',
  'GroupSpecialUsableGroup',
  'AutoGroups',
  'DefaultUseAutoGroup',
]

/** 返回保存某个设置键后需要失效的查询键（不含总是失效的 system-options）。 */
export function invalidatedQueryKeys(key: string): string[][] {
  const keys: string[][] = []
  if (STATUS_RELATED_KEYS.includes(key)) {
    keys.push(['status'])
  }
  // 公告横幅走独立接口 ['notice']，不在 status 里；只失效 status 时铃铛
  // 要等 5 分钟 staleTime 过期才会更新。
  if (key === 'Notice') {
    keys.push(['notice'])
  }
  if (
    PRICING_RELATED_KEYS.includes(key) ||
    key.startsWith('billing_setting.')
  ) {
    keys.push(['pricing'])
  }
  if (GROUP_PRICING_KEYS.includes(key)) {
    keys.push(['user-groups'])
    keys.push(['user-self-groups'])
  }
  return keys
}
