package model

import (
	"context"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func TestLogRetentionUnknownFilterDoesNotMatchAllLogs(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create([]Log{
		{Type: LogTypeUnknown, CreatedAt: 100},
		{Type: LogTypeConsume, CreatedAt: 100},
		{Type: LogTypeError, CreatedAt: 100},
	}).Error)

	count, err := CountLogsByFilter(LogFilter{
		LogType:      LogTypeUnknown,
		LogTypeSet:   true,
		EndTimestamp: 200,
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)

	deleted, err := DeleteLogsByFilterBatches(context.Background(), LogFilter{
		LogType:      LogTypeUnknown,
		LogTypeSet:   true,
		EndTimestamp: 200,
	}, 10, 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)

	var remaining []Log
	require.NoError(t, LOG_DB.Order("type asc").Find(&remaining).Error)
	require.Len(t, remaining, 2)
	require.Equal(t, LogTypeConsume, remaining[0].Type)
	require.Equal(t, LogTypeError, remaining[1].Type)
}

func TestDeleteLogsByFilterBatchesRespectsBatchBudget(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create([]Log{
		{Type: LogTypeConsume, CreatedAt: 100},
		{Type: LogTypeConsume, CreatedAt: 100},
		{Type: LogTypeConsume, CreatedAt: 100},
	}).Error)

	deleted, err := DeleteLogsByFilterBatches(context.Background(), LogFilter{
		LogType:      LogTypeConsume,
		EndTimestamp: 200,
	}, 2, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted)

	count, err := CountLogsByFilter(LogFilter{LogType: LogTypeConsume})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestDeleteLogsByFilterBatchesAllowsUnlimitedBatches(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create([]Log{
		{Type: LogTypeConsume, CreatedAt: 100},
		{Type: LogTypeConsume, CreatedAt: 100},
		{Type: LogTypeConsume, CreatedAt: 100},
	}).Error)

	deleted, err := DeleteLogsByFilterBatches(context.Background(), LogFilter{
		LogType:      LogTypeConsume,
		EndTimestamp: 200,
	}, 2, -1)
	require.NoError(t, err)
	require.EqualValues(t, 3, deleted)

	count, err := CountLogsByFilter(LogFilter{LogType: LogTypeConsume})
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestDeleteLogsByFilterBatchesSkipsNonMatchingRange(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create(&Log{Type: LogTypeError, CreatedAt: 100}).Error)
	require.NoError(t, LOG_DB.Transaction(func(tx *gorm.DB) error {
		for i := 0; i < 3000; i++ {
			if err := tx.Create(&Log{Type: LogTypeConsume, CreatedAt: 300}).Error; err != nil {
				return err
			}
		}
		return nil
	}))

	deleted, err := DeleteLogsByFilterBatches(context.Background(), LogFilter{
		LogType:      LogTypeError,
		LogTypeSet:   true,
		EndTimestamp: 200,
	}, 1, 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)

	count, err := CountLogsByFilter(LogFilter{LogType: LogTypeError})
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestDeleteLogsByFilterBatchesDoesNotForcePrimaryKeyOrder(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create(&Log{Type: LogTypeError, CreatedAt: 100}).Error)

	var batchSelects []string
	callbackName := "test:capture_log_delete_select"
	require.NoError(t, LOG_DB.Callback().Query().After("gorm:query").Register(
		callbackName,
		func(tx *gorm.DB) {
			if tx.Statement != nil && tx.Statement.Schema != nil && tx.Statement.Schema.Name == "Log" {
				batchSelects = append(batchSelects, tx.Statement.SQL.String())
			}
		},
	))
	t.Cleanup(func() {
		require.NoError(t, LOG_DB.Callback().Query().Remove(callbackName))
	})

	_, err := DeleteLogsByFilterBatches(context.Background(), LogFilter{
		LogType:      LogTypeError,
		LogTypeSet:   true,
		EndTimestamp: 200,
	}, 10, 1)
	require.NoError(t, err)
	require.NotEmpty(t, batchSelects)

	// ORDER BY id 会迫使数据库用主键扫描来过滤 type/created_at；待删行前缀越大，
	// 每批扫描成本越高。批次选择必须让过滤索引直接定位匹配行。
	for _, stmt := range batchSelects {
		require.NotContains(t, strings.ToUpper(stmt), "ORDER BY")
	}
}

func TestDeleteLogsByFilterBatchesStopsWhenDeleteMakesNoProgress(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create(&Log{Type: LogTypeConsume, CreatedAt: 100}).Error)
	callbackName := "test:block_log_delete"
	require.NoError(t, LOG_DB.Callback().Delete().Before("gorm:delete").Register(
		callbackName,
		func(tx *gorm.DB) {
			if tx.Statement != nil && tx.Statement.Schema != nil && tx.Statement.Schema.Name == "Log" {
				tx.Statement.SQL.Reset()
				tx.Statement.Vars = nil
				tx.Statement.AddClause(clause.Where{
					Exprs: []clause.Expression{clause.Expr{SQL: "1 = 0"}},
				})
			}
		},
	))
	t.Cleanup(func() {
		require.NoError(t, LOG_DB.Callback().Delete().Remove(callbackName))
	})

	deleted, err := DeleteLogsByFilterBatches(context.Background(), LogFilter{
		LogType:      LogTypeConsume,
		EndTimestamp: 200,
	}, 1, -1)

	require.Error(t, err)
	require.Contains(t, err.Error(), "made no progress")
	require.Zero(t, deleted)
}

func TestCountLogsWithPayloadAuditFieldsByFilterScopesPayloadKind(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create([]Log{
		{
			Type:      LogTypeConsume,
			CreatedAt: 100,
			Other: common.MapToJsonStr(map[string]any{
				"request_content": "request-body",
			}),
		},
		{
			Type:      LogTypeConsume,
			CreatedAt: 100,
			Other: common.MapToJsonStr(map[string]any{
				"response_content": "response-body",
			}),
		},
		{
			Type:      LogTypeConsume,
			CreatedAt: 300,
			Other: common.MapToJsonStr(map[string]any{
				"request_content": "new-request-body",
			}),
		},
	}).Error)

	requestCount, err := CountLogsWithPayloadAuditFieldsByFilter(LogFilter{EndTimestamp: 200}, true, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, requestCount)

	responseCount, err := CountLogsWithPayloadAuditFieldsByFilter(LogFilter{EndTimestamp: 200}, false, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, responseCount)
}

func TestCountLogsWithPayloadAuditFieldsByFilterRequiresExactPayloadKey(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create([]Log{
		{
			Type:      LogTypeConsume,
			CreatedAt: 100,
			Other: common.MapToJsonStr(map[string]any{
				"not_request_content": "not-a-payload",
			}),
		},
		{
			Type:      LogTypeConsume,
			CreatedAt: 100,
			Other: common.MapToJsonStr(map[string]any{
				"request_content": "payload",
			}),
		},
	}).Error)

	count, err := CountLogsWithPayloadAuditFieldsByFilter(LogFilter{EndTimestamp: 200}, true, false)

	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestClearPayloadAuditFieldsByFilterBatchesRespectsBatchBudget(t *testing.T) {
	truncateTables(t)

	payload := common.MapToJsonStr(map[string]any{
		"request_content": "body",
	})
	require.NoError(t, LOG_DB.Create([]Log{
		{Type: LogTypeConsume, CreatedAt: 100, Other: "{}"},
		{Type: LogTypeConsume, CreatedAt: 100, Other: "{}"},
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
	}).Error)

	updated, err := ClearPayloadAuditFieldsByFilterBatches(
		context.Background(),
		LogFilter{EndTimestamp: 200},
		true,
		false,
		2,
		1,
	)
	require.NoError(t, err)
	require.EqualValues(t, 2, updated)

	remaining, err := CountLogsWithPayloadAuditFieldsByFilter(LogFilter{EndTimestamp: 200}, true, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, remaining)
}

func TestClearPayloadAuditFieldsByFilterBatchesDefaultsZeroMaxBatchesToOne(t *testing.T) {
	truncateTables(t)

	payload := common.MapToJsonStr(map[string]any{
		"request_content": "body",
	})
	require.NoError(t, LOG_DB.Create([]Log{
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
	}).Error)

	updated, err := ClearPayloadAuditFieldsByFilterBatches(
		context.Background(),
		LogFilter{EndTimestamp: 200},
		true,
		false,
		2,
		0,
	)
	require.NoError(t, err)
	require.EqualValues(t, 2, updated)

	remaining, err := CountLogsWithPayloadAuditFieldsByFilter(LogFilter{EndTimestamp: 200}, true, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, remaining)
}

func TestClearPayloadAuditFieldsByFilterClearsAllMatchingBatches(t *testing.T) {
	truncateTables(t)

	payload := common.MapToJsonStr(map[string]any{
		"request_content": "body",
	})
	require.NoError(t, LOG_DB.Create([]Log{
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
		{Type: LogTypeConsume, CreatedAt: 100, Other: payload},
	}).Error)

	updated, err := ClearPayloadAuditFieldsByFilter(
		context.Background(),
		LogFilter{EndTimestamp: 200},
		true,
		false,
		2,
	)
	require.NoError(t, err)
	require.EqualValues(t, 3, updated)

	remaining, err := CountLogsWithPayloadAuditFieldsByFilter(LogFilter{EndTimestamp: 200}, true, false)
	require.NoError(t, err)
	require.Zero(t, remaining)
}

func TestDeleteLogsByFilterBatchSelectUsesIndexOnSQLite(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Transaction(func(tx *gorm.DB) error {
		for i := 0; i < 2000; i++ {
			logType := LogTypeConsume
			if i%4 == 0 {
				logType = LogTypeError
			}
			if err := tx.Create(&Log{Type: logType, CreatedAt: int64(i)}).Error; err != nil {
				return err
			}
		}
		return nil
	}))

	rows, err := LOG_DB.Raw(
		"EXPLAIN QUERY PLAN SELECT logs.id FROM logs WHERE logs.type = ? AND logs.created_at <= ? LIMIT ?",
		LogTypeError, 1500, 10,
	).Rows()
	require.NoError(t, err)
	defer rows.Close()

	var details []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notUsed, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	plan := strings.Join(details, "\n")

	require.Contains(t, plan, "idx_logs_type_created_at",
		"batch selection must use the type/created_at index: %s", plan)
	require.NotContains(t, strings.ToUpper(plan), "TEMP B-TREE",
		"batch selection must not sort the whole table: %s", plan)
}
