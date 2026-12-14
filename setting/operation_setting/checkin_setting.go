package operation_setting

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
)

// CheckinSetting 签到功能配置
type CheckinSetting struct {
	Enabled  bool `json:"enabled"`   // 是否启用签到功能
	MinQuota int  `json:"min_quota"` // 签到最小额度奖励
	MaxQuota int  `json:"max_quota"` // 签到最大额度奖励
}

// 默认配置
var checkinSetting = CheckinSetting{
	Enabled:  false, // 默认关闭
	MinQuota: 1000,  // 默认最小额度 1000 (约 0.002 USD)
	MaxQuota: 10000, // 默认最大额度 10000 (约 0.02 USD)
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("checkin_setting", &checkinSetting)
}

// GetCheckinSetting 指针 getter 只保留给测试播种配置；生产代码读
// CheckinSettingSnapshot，避免与写锁内的逐字段重写构成数据竞争。
func GetCheckinSetting() *CheckinSetting {
	return &checkinSetting
}

// CheckinSettingSnapshot 返回当前签到配置的浅拷贝。
func CheckinSettingSnapshot() CheckinSetting {
	if snapshot, ok := config.SnapshotOf[CheckinSetting]("checkin_setting"); ok {
		return snapshot
	}
	return checkinSetting
}

// IsCheckinEnabled 是否启用签到功能
func IsCheckinEnabled() bool {
	return CheckinSettingSnapshot().Enabled
}

// GetCheckinQuotaRange 获取签到额度范围
func GetCheckinQuotaRange() (min, max int) {
	snapshot := CheckinSettingSnapshot()
	return snapshot.MinQuota, snapshot.MaxQuota
}

// NormalizeCheckinQuota 校验并归一化签到额度配置。
//
// 签到奖励直接加到用户 quota 上，负的 min_quota 等于签到扣钱；min > max 时
// MaxQuota > MinQuota 不成立，实际固定发 min。前端表单的 min(0) 只保护 UI，
// 后台配置接口必须自己拒绝。
func NormalizeCheckinQuota(field string, value string) (int, error) {
	quota, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, errors.New("签到额度必须是整数")
	}
	if quota < 0 {
		return 0, errors.New("签到额度不能为负数")
	}
	snapshot := CheckinSettingSnapshot()
	minQuota, maxQuota := snapshot.MinQuota, snapshot.MaxQuota
	switch field {
	case "min_quota":
		minQuota = quota
	case "max_quota":
		maxQuota = quota
	default:
		return 0, errors.New("未知的签到配置项")
	}
	if minQuota < 0 || maxQuota < 0 {
		return 0, errors.New("签到额度不能为负数")
	}
	if maxQuota < minQuota {
		return 0, errors.New("签到最大额度不能小于最小额度")
	}
	return quota, nil
}
