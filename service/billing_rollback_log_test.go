package service

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func setupBillingRollbackLogTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	// -count=N会重跑同一函数：DSN必须每次唯一，否则上一轮的共享内存库
	//仍存活，AutoMigrate与固定主键插入直接撞上遗留行。
	dsn := fmt.Sprintf("file:%s_%d?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"), time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: gormlogger.New(log.New(io.Discard, "", 0), gormlogger.Config{
			LogLevel:                  gormlogger.Warn,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		}),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Log{}, &model.QuotaRefundRecord{}))
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousRedis := common.RedisEnabled
	previousBatch := common.BatchUpdateEnabled
	model.DB = db
	model.LOG_DB = db
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.RedisEnabled = previousRedis
		common.BatchUpdateEnabled = previousBatch
	})
	return db
}

// preConsumeFailingFunding模拟资金来源预扣失败（会话创建失败，不会挂到
// relayInfo上）。
type preConsumeFailingFunding struct{}

func (preConsumeFailingFunding) Source() string       { return BillingSourceWallet }
func (preConsumeFailingFunding) PreConsume(int) error { return errors.New("injected funding failure") }
func (preConsumeFailingFunding) Settle(int) error     { return nil }
func (preConsumeFailingFunding) Refund() error        { return nil }

// 预扣令牌成功后资金来源失败、令牌回滚又失败：会话不会挂到 relayInfo，
// 调用方不会再走 Refund。这笔缺口必须留下持久化错误日志，不能只进 stderr。
func TestPreConsumeTokenRollbackFailureIsRecorded(t *testing.T) {
	db := setupBillingRollbackLogTestDB(t)
	require.NoError(t, db.Create(&model.User{Id: 61, Username: "rollback-log", Quota: 0}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id: 61, UserId: 61, Key: "sk-rollback-log", Name: "probe",
		RemainQuota: 1000, Status: common.TokenStatusEnabled,
	}).Error)

	//只让「增加 remain_quota」的回滚失败；首次预扣（减少）不受影响。
	require.NoError(t, db.Exec(
		`CREATE TRIGGER token_refund_fail BEFORE UPDATE ON tokens WHEN NEW.remain_quota > OLD.remain_quota BEGIN SELECT RAISE(ABORT, 'injected token refund failure'); END;`,
	).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Exec("DROP TRIGGER IF EXISTS token_refund_fail").Error)
	})

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{UserId: 61, TokenId: 61, TokenKey: "sk-rollback-log", RequestId: "req-rollback-log"}
	session := &BillingSession{relayInfo: info, funding: preConsumeFailingFunding{}}
	apiErr := session.preConsume(c, 100)
	require.NotNil(t, apiErr)

	var logRow model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeError).Order("id desc").First(&logRow).Error)
	require.Contains(t, logRow.Content, "预扣退款失败")
	require.Contains(t, logRow.Content, "token_preconsume_rollback")
	require.Contains(t, logRow.Content, "req-rollback-log")
}

// 结算时资金已提交、令牌调整失败会让令牌剩余额度多记 delta。这一刻只能
// 留痕不能回滚资金，但痕迹必须是可检索的持久化日志，而不是进程 stderr。
func TestSettleTokenFailureIsRecorded(t *testing.T) {
	db := setupBillingRollbackLogTestDB(t)
	require.NoError(t, db.Create(&model.User{Id: 62, Username: "settle-log", Quota: 1000}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id: 62, UserId: 62, Key: "sk-settle-log", Name: "probe",
		RemainQuota: 1000, Status: common.TokenStatusEnabled,
	}).Error)
	require.NoError(t, db.Exec(
		`CREATE TRIGGER token_settle_fail BEFORE UPDATE ON tokens BEGIN SELECT RAISE(ABORT, 'injected token settle failure'); END;`,
	).Error)
	t.Cleanup(func() {
		require.NoError(t, db.Exec("DROP TRIGGER IF EXISTS token_settle_fail").Error)
	})

	info := &relaycommon.RelayInfo{UserId: 62, TokenId: 62, TokenKey: "sk-settle-log", RequestId: "req-settle-log"}
	session := &BillingSession{
		relayInfo:        info,
		funding:          &WalletFunding{userId: 62},
		preConsumedQuota: 100,
	}
	require.Error(t, session.Settle(150))

	var logRow model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeError).Order("id desc").First(&logRow).Error)
	require.Contains(t, logRow.Content, "over-credited")
	require.Contains(t, logRow.Content, "req-settle-log")
}
