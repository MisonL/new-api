package model

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"gorm.io/gorm"
)

// 存量渠道的 pass_headers 清单分不清"模板自动生成"与"管理员手写"：旧前端在每次
// 保存渠道时都会把一份过时的预设清单并进 param_override。这次一次性迁移按头名
// 归属把预设名标成 source=template，其余头名留在 manual，之后透传模式才能按
// 来源摘除模板头（spec §5.10）。
//
// 迁移只重排操作、只加来源标记，不增删任何头名：拆分前的原文快照落盘，回滚时
// 按快照原样还原。

const (
	// migrationChannelCodexPassthroughSourceOptionKey 是迁移完成的 marker。
	migrationChannelCodexPassthroughSourceOptionKey = "migration.channel_codex_passthrough_source.20261219"
	// migrationChannelCodexPassthroughCursorOptionKey 是断点续跑的进度游标。
	migrationChannelCodexPassthroughCursorOptionKey = "migration.channel_codex_passthrough_source.20261219.cursor"
)

// codexPassthroughMigrationBatchSize 是每批处理的渠道数。批内任何渠道失败都会
// 回滚整批，游标停在批前，下次启动从这一批续跑。
var codexPassthroughMigrationBatchSize = 100

// ChannelParamOverrideSnapshot 保存被迁移改写的渠道在迁移前的 param_override 原文。
// 回滚只按这份快照原样写回：反向拆分不是字节级可逆的恢复路径。
type ChannelParamOverrideSnapshot struct {
	Id            int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId     int    `json:"channel_id" gorm:"index;not null"`
	ParamOverride string `json:"param_override" gorm:"type:text"`
	CreatedAt     int64  `json:"created_at" gorm:"bigint"`
}

// CodexPassthroughMigrationReport 是迁移与 dry-run 预览的结论。
type CodexPassthroughMigrationReport struct {
	// Scanned 是落在扫描范围内的渠道数（策略选中了 Codex 系 profile）。
	Scanned int
	// Updated 是 param_override 被重写的渠道数（dry-run 时是"将被重写"）。
	Updated int
	// Split 是发生了混合操作拆分的渠道数。
	Split int
	// Failed 是因数据库写入失败而回滚的渠道数。
	Failed int
	// Unreadable 是 param_override 内容无法解析、被跳过并登记的渠道数。这类渠道不需要
	// （也无法）改写，不能因此把整批和后续渠道永久卡住。
	Unreadable int
	// Backups 是写入快照表的行数。
	Backups         int
	ErrorsByChannel map[int]string
}

// errCodexPassthroughUnreadable 标记"渠道内容问题"而不是"数据库问题"：前者跳过并继续，
// 后者必须整批回滚并停在游标处，等人工介入。
var errCodexPassthroughUnreadable = errors.New("param_override 内容无法解析")

// MigrateCodexPassthroughSources 按头名归属拆分存量渠道的 pass_headers 操作。
//
// 启动时自动执行；dryRun 只统计不写库，也不写 marker。全部成功后才写完成 marker；
// 有渠道失败时该批回滚、游标停在批前、marker 不写，下次启动从断点续跑。
func MigrateCodexPassthroughSources(dryRun bool) (CodexPassthroughMigrationReport, error) {
	report := CodexPassthroughMigrationReport{ErrorsByChannel: map[int]string{}}
	if DB == nil {
		return report, errors.New("database is not initialized")
	}
	var marker Option
	if err := DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error; err == nil {
		return report, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return report, err
	}
	if !dryRun {
		if err := DB.AutoMigrate(&ChannelParamOverrideSnapshot{}); err != nil {
			return report, err
		}
	}

	cursor := loadCodexPassthroughMigrationCursor()
	for {
		var batch []Channel
		if err := DB.Where("id > ?", cursor).Order("id ASC").Limit(codexPassthroughMigrationBatchSize).Find(&batch).Error; err != nil {
			return report, err
		}
		if len(batch) == 0 {
			break
		}
		if dryRun {
			for index := range batch {
				if err := applyCodexPassthroughAttribution(&batch[index], &report, nil); err != nil {
					report.ErrorsByChannel[batch[index].Id] = err.Error()
					report.Failed++
				}
			}
			cursor = batch[len(batch)-1].Id
			continue
		}
		batchReport := CodexPassthroughMigrationReport{ErrorsByChannel: map[int]string{}}
		batchErr := DB.Transaction(func(tx *gorm.DB) error {
			for index := range batch {
				if err := applyCodexPassthroughAttribution(&batch[index], &batchReport, tx); err != nil {
					batchReport.ErrorsByChannel[batch[index].Id] = err.Error()
					if errors.Is(err, errCodexPassthroughUnreadable) {
						// 内容问题：跳过这一条，批内其他渠道继续。
						batchReport.Unreadable++
						continue
					}
					batchReport.Failed++
					return err
				}
			}
			return nil
		})
		if batchErr != nil {
			// 整批已回滚：这一批保持原值，游标停在批前，marker 不写。批内的写入类计数
			// 不并入报告，否则日志会宣称比实际提交的多改了渠道（回滚窗口里没人能核对）；
			// 但失败与跳过的计数与错误清单要保留，运维得知道是哪几个渠道。
			report.Failed += batchReport.Failed
			report.Unreadable += batchReport.Unreadable
			report.ErrorsByChannel = mergeMigrationErrors(report.ErrorsByChannel, batchReport.ErrorsByChannel)
			return report, nil
		}
		// 批提交成功后才累计计数：回滚批的写入不得出现在报告里。
		report.Scanned += batchReport.Scanned
		report.Updated += batchReport.Updated
		report.Split += batchReport.Split
		report.Backups += batchReport.Backups
		report.Unreadable += batchReport.Unreadable
		report.Failed += batchReport.Failed
		report.ErrorsByChannel = mergeMigrationErrors(report.ErrorsByChannel, batchReport.ErrorsByChannel)
		cursor = batch[len(batch)-1].Id
		if err := saveCodexPassthroughMigrationCursor(cursor); err != nil {
			return report, err
		}
	}
	if report.Failed > 0 {
		return report, nil
	}
	if dryRun {
		return report, nil
	}
	if err := DB.Save(&Option{Key: migrationChannelCodexPassthroughSourceOptionKey, Value: "done"}).Error; err != nil {
		return report, err
	}
	// 游标只服务断点续跑：marker 落下后它再没有读取方，也没有别的路径回收，留着
	// 会让 options 里长期挂着一行看起来像「还有一轮没跑完」的进度。marker 已写成功
	// 才删，中途失败时游标必须留在原位。
	if err := DB.Where(KeyColumn()+" = ?", migrationChannelCodexPassthroughCursorOptionKey).Delete(&Option{}).Error; err != nil {
		return report, err
	}
	return report, nil
}

// CodexPassthroughSourceMigrationCompleted reports whether the one-time source
// attribution migration finished.
//
// marker 不存在即视为迁移没跑完：保存期对显式 passthrough_mode 的写入以它作为
// 前置条件（spec §5.10）。数据库未初始化时按未完成处理。
func CodexPassthroughSourceMigrationCompleted() bool {
	if DB == nil {
		return false
	}
	var marker Option
	return DB.First(&marker, KeyColumn()+" = ?", migrationChannelCodexPassthroughSourceOptionKey).Error == nil
}

// runCodexPassthroughSourceMigration 在启动时执行一次来源拆分迁移。
// NEW_API_CODEX_PASSTHROUGH_MIGRATION_DRY_RUN=true 时切到只读预览：只打日志，
// 不写库也不写 marker，因此仍受"marker 未完成"的保存期门禁约束（spec §5.10）。
func runCodexPassthroughSourceMigration() error {
	dryRun := strings.EqualFold(strings.TrimSpace(os.Getenv("NEW_API_CODEX_PASSTHROUGH_MIGRATION_DRY_RUN")), "true")
	report, err := MigrateCodexPassthroughSources(dryRun)
	if err != nil {
		return err
	}
	common.SysLog(fmt.Sprintf(
		"codex passthrough source migration: dry_run=%t scanned=%d updated=%d split=%d failed=%d backups=%d",
		dryRun, report.Scanned, report.Updated, report.Split, report.Failed, report.Backups,
	))
	for channelID, message := range report.ErrorsByChannel {
		common.SysError(fmt.Sprintf("codex passthrough source migration failed for channel %d: %s", channelID, message))
	}
	return nil
}

// applyCodexPassthroughAttribution 处理单个渠道。tx 为 nil 时是 dry-run：只统计不写库。
func applyCodexPassthroughAttribution(channel *Channel, report *CodexPassthroughMigrationReport, tx *gorm.DB) error {
	strategy := channel.GetOtherSettings().HeaderProfileStrategy
	presetNames := relaycommon.CodexPresetHeaderNamesForStrategy(strategy)
	if len(presetNames) == 0 {
		// 非 Codex profile 的渠道不在迁移范围内：不改写、不进报告（spec §5.10）。
		return nil
	}
	report.Scanned++
	if channel.ParamOverride == nil || strings.TrimSpace(*channel.ParamOverride) == "" {
		return nil
	}
	parsed := map[string]interface{}{}
	if err := common.UnmarshalJsonStr(*channel.ParamOverride, &parsed); err != nil {
		// 内容问题不是数据库问题：包上哨兵让调用方跳过并登记，而不是回滚整批并永久
		// 停在游标处（一个坏损渠道会把全部署的显式模式门禁卡死）。
		return fmt.Errorf("param_override 格式错误: %w", errors.Join(errCodexPassthroughUnreadable, err))
	}
	operations, ok := parsed["operations"].([]interface{})
	if !ok || len(operations) == 0 {
		return nil
	}
	attributed := relaycommon.AttributePassThroughOperations(operations, presetNames)
	if reflect.DeepEqual(operations, attributed) {
		return nil
	}
	parsed["operations"] = attributed
	raw, err := common.Marshal(parsed)
	if err != nil {
		return fmt.Errorf("param_override 序列化失败: %w", err)
	}
	report.Updated++
	if len(attributed) > len(operations) {
		report.Split++
	}
	if tx == nil {
		return nil
	}
	snapshot := ChannelParamOverrideSnapshot{
		ChannelId:     channel.Id,
		ParamOverride: *channel.ParamOverride,
		CreatedAt:     common.GetTimestamp(),
	}
	if err := tx.Create(&snapshot).Error; err != nil {
		return fmt.Errorf("写入 param_override 快照失败: %w", err)
	}
	report.Backups++
	if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).Update("param_override", string(raw)).Error; err != nil {
		return fmt.Errorf("更新 param_override 失败: %w", err)
	}
	return nil
}

func loadCodexPassthroughMigrationCursor() int {
	var option Option
	if err := DB.First(&option, KeyColumn()+" = ?", migrationChannelCodexPassthroughCursorOptionKey).Error; err != nil {
		return 0
	}
	var cursor int
	if err := common.UnmarshalJsonStr(option.Value, &cursor); err != nil {
		return 0
	}
	return cursor
}

func saveCodexPassthroughMigrationCursor(cursor int) error {
	value, err := common.Marshal(cursor)
	if err != nil {
		return err
	}
	return DB.Save(&Option{Key: migrationChannelCodexPassthroughCursorOptionKey, Value: string(value)}).Error
}

// mergeMigrationErrors 把批内错误并入总报告，保留先出现的记录。
func mergeMigrationErrors(target map[int]string, batch map[int]string) map[int]string {
	if target == nil {
		target = map[int]string{}
	}
	for channelID, message := range batch {
		if _, exists := target[channelID]; exists {
			continue
		}
		target[channelID] = message
	}
	return target
}
