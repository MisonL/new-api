package common

import (
	"fmt"
	"os"
	"strconv"
)

func GetEnvOrDefault(env string, defaultValue int) int {
	if env == "" || os.Getenv(env) == "" {
		return defaultValue
	}
	num, err := strconv.Atoi(os.Getenv(env))
	if err != nil {
		SysError(fmt.Sprintf("failed to parse %s: %s, using default value: %d", env, err.Error(), defaultValue))
		return defaultValue
	}
	return num
}

// NormalizePositiveSeconds 把非正的定时秒数兜回默认值并留痕：0/负数会让
// 维护循环变成无休眠紧循环，持续全量重读数据库且没有错误提示。
func NormalizePositiveSeconds(value int, fallback int, name string) int {
	if value <= 0 {
		SysLog(fmt.Sprintf("%s must be positive, got %d; falling back to %d", name, value, fallback))
		return fallback
	}
	return value
}

// GetEnvOrDefaultAllowZero is GetEnvOrDefault with an explicit-zero channel: an
// unset or unparsable variable yields defaultValue, while a parsed "0" is
// returned as 0 so callers can give zero its own meaning (for example
// "disabled" for a limit).
func GetEnvOrDefaultAllowZero(env string, defaultValue int) int {
	if env == "" || os.Getenv(env) == "" {
		return defaultValue
	}
	num, err := strconv.Atoi(os.Getenv(env))
	if err != nil {
		SysError(fmt.Sprintf("failed to parse %s: %s, using default value: %d", env, err.Error(), defaultValue))
		return defaultValue
	}
	return num
}

// parseRequestIntervalSeconds 解析 POLLING_INTERVAL。空值表示未配置，返回 0
// （与历史行为一致，批量渠道操作不设间隔）；非数字必须留下日志，不能像
// strconv.Atoi 丢弃错误那样静默变成 0——那会取消部署者配置的上游请求节流。
func parseRequestIntervalSeconds(raw string) int {
	if raw == "" {
		return 0
	}
	num, err := strconv.Atoi(raw)
	if err != nil {
		SysError(fmt.Sprintf("failed to parse POLLING_INTERVAL=%q: %s, request interval disabled", raw, err.Error()))
		return 0
	}
	if num < 0 {
		SysError(fmt.Sprintf("POLLING_INTERVAL=%q is negative, request interval disabled", raw))
		return 0
	}
	return num
}

func GetEnvOrDefaultString(env string, defaultValue string) string {
	if env == "" || os.Getenv(env) == "" {
		return defaultValue
	}
	return os.Getenv(env)
}

func GetEnvOrDefaultBool(env string, defaultValue bool) bool {
	if env == "" || os.Getenv(env) == "" {
		return defaultValue
	}
	b, err := strconv.ParseBool(os.Getenv(env))
	if err != nil {
		SysError(fmt.Sprintf("failed to parse %s: %s, using default value: %t", env, err.Error(), defaultValue))
		return defaultValue
	}
	return b
}
