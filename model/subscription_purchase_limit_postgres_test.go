package model

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 限购判定是「计数 -> 插入」。两个订单回调各自开事务时，若不加用户行锁，
// 两边都会在对方提交前读到「未满额」，然后各自发一张订阅，MaxPurchasePerUser
// 被绕过。SQLite 没有行锁（forUpdate 退化为普通查询），这条竞态只能在真实
// PostgreSQL 上验证：第二个事务必须阻塞在用户行锁上，等第一个提交后再计数。
func setupSubscriptionPurchaseLimitPostgresDB(t *testing.T) {
	t.Helper()

	dsn := postgresSequenceTestDSN()
	if dsn == "" {
		skipWithoutDSN(t, nil, "三库语义未覆盖，本机无真实数据库")
	}

	schemaName := "subscription_purchase_limit_test_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	rootDB := openPostgresSequenceTestDB(t, dsn)
	require.NoError(t, rootDB.Exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, schemaName)).Error)
	t.Cleanup(func() {
		_ = rootDB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schemaName)).Error
		closeGormDB(rootDB)
	})

	testDB := openPostgresSequenceTestDB(t, postgresDSNWithSearchPath(t, dsn, schemaName))
	setupPostgresSequenceModelDB(t, testDB)
	require.NoError(t, DB.AutoMigrate(&User{}, &SubscriptionPlan{}, &UserSubscription{}))
}

func TestCreateUserSubscriptionPurchaseLimitSerializesOnUserRowPostgres(t *testing.T) {
	setupSubscriptionPurchaseLimitPostgresDB(t)

	const userId = 9701
	require.NoError(t, DB.Create(&User{Id: userId, Username: "pg-purchase-limit", Quota: 0}).Error)
	plan := &SubscriptionPlan{
		Id:                 970102,
		Title:              "pg-purchase-limit",
		DurationUnit:       "month",
		DurationValue:      1,
		Enabled:            true,
		TotalAmount:        1000,
		QuotaResetPeriod:   SubscriptionResetNever,
		MaxPurchasePerUser: 1,
	}
	require.NoError(t, DB.Create(plan).Error)

	// 第一个事务完成发放但不提交，用户行锁一直被它持有。
	tx1 := DB.Begin()
	require.NoError(t, tx1.Error)
	committed := false
	t.Cleanup(func() {
		if !committed {
			_ = tx1.Rollback().Error
		}
	})
	first, err := CreateUserSubscriptionFromPlanTx(tx1, userId, plan, "probe")
	require.NoError(t, err)
	require.NotNil(t, first)

	done := make(chan error, 1)
	go func() {
		done <- DB.Transaction(func(tx *gorm.DB) error {
			_, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, "probe")
			return err
		})
	}()

	select {
	case err := <-done:
		t.Fatalf("第二个并发发放没有被用户行锁阻塞（返回 %v）：限购可被并发回调绕过", err)
	case <-time.After(500 * time.Millisecond):
	}

	require.NoError(t, tx1.Commit().Error)
	committed = true

	select {
	case err := <-done:
		require.ErrorContains(t, err, "已达到该套餐购买上限")
	case <-time.After(20 * time.Second):
		t.Fatal("持有者提交后，第二个发放仍未完成")
	}

	var count int64
	require.NoError(t, DB.Model(&UserSubscription{}).
		Where("user_id = ? AND plan_id = ?", userId, plan.Id).Count(&count).Error)
	require.Equal(t, int64(1), count, "限购为 1 时不得发出第二张订阅")
}
