package controller

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// Telegram 与微信的身份列（telegram_id、wechat_id）同样只有普通索引。
// 两个登录会话并发绑定同一外部身份时，各自先读到「未占用」再整行
// Update，同一身份落进两个账户；之后经该身份登录时 First 查询任意选边
// 就是接管面。查重与写入必须放进同一把身份键锁。
//
// 单轮并发在 SQLite 上可能被写锁意外串行化而漏判，因此跑多轮：键锁在
// 位时每一轮都必须恰好一个认领成功，任何一轮出现双认领即为回归。
func TestConcurrentTelegramBindClaimsIdentityOnce(t *testing.T) {
	setupHeaderPolicyControllerTestDB(t, &model.User{})

	const rounds = 20
	const racers = 8
	for round := range rounds {
		base := 9811 + round*racers
		telegramID := fmt.Sprintf("tg-conc-id-%d", round)
		users := make([]*model.User, racers)
		for i := range users {
			users[i] = &model.User{
				Id: base + i, Username: fmt.Sprintf("tg-conc-%d-%d", round, i), Password: "test-password",
				AffCode: fmt.Sprintf("tg-conc-aff-%d-%d", round, i), Group: "default", Status: common.UserStatusEnabled,
			}
			require.NoError(t, model.DB.Create(users[i]).Error)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, racers)
		for i, user := range users {
			wg.Add(1)
			go func(index int, target *model.User) {
				defer wg.Done()
				<-start
				errs[index] = bindTelegramIdentity(context.Background(), target, telegramID)
			}(i, user)
		}
		close(start)
		wg.Wait()

		var bound []model.User
		require.NoError(t, model.DB.Where("telegram_id = ?", telegramID).Find(&bound).Error)
		require.Len(t, bound, 1,
			"第%d轮: 同一 Telegram 身份不得同时挂进多个账户", round)

		successes := 0
		for _, err := range errs {
			if err == nil {
				successes++
			}
		}
		require.Equal(t, 1, successes, "第%d轮: 8路并发绑定只允许一个成功认领", round)
	}
}

func TestConcurrentWeChatBindClaimsIdentityOnce(t *testing.T) {
	setupHeaderPolicyControllerTestDB(t, &model.User{})

	const rounds = 20
	const racers = 8
	for round := range rounds {
		base := 9811 + round*racers
		wechatID := fmt.Sprintf("wx-conc-id-%d", round)
		users := make([]*model.User, racers)
		for i := range users {
			users[i] = &model.User{
				Id: base + i, Username: fmt.Sprintf("wx-conc-%d-%d", round, i), Password: "test-password",
				AffCode: fmt.Sprintf("wx-conc-aff-%d-%d", round, i), Group: "default", Status: common.UserStatusEnabled,
			}
			require.NoError(t, model.DB.Create(users[i]).Error)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, racers)
		for i, user := range users {
			wg.Add(1)
			go func(index int, target *model.User) {
				defer wg.Done()
				<-start
				errs[index] = bindWeChatIdentity(context.Background(), target, wechatID)
			}(i, user)
		}
		close(start)
		wg.Wait()

		var bound []model.User
		require.NoError(t, model.DB.Where("wechat_id = ?", wechatID).Find(&bound).Error)
		require.Len(t, bound, 1,
			"第%d轮: 同一微信身份不得同时挂进多个账户", round)

		successes := 0
		for _, err := range errs {
			if err == nil {
				successes++
			}
		}
		require.Equal(t, 1, successes, "第%d轮: 8路并发绑定只允许一个成功认领", round)
	}
}
