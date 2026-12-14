package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// 失败登录的两个分支耗时差可被匿名调用方用于枚举有效账号：「密码错误」
// 付一次 bcrypt 比较，「用户不存在」原本只做一次索引查询直接返回。修复
// 后不存在的用户也要付一次同代价的哈希比较（与固定伪哈希），两个分支的
// 耗时不再有可判别的差距。
//
// 断言口径：两分支各取 9 轮样本的最小值直接对比。取最小值而非均值：高
// 负载机器上均值被调度毛刺系统性抬高且抖动大，最小值是噪声下真实代价的
// 稳健估计。不用独立标定值做绝对基准：标定本身同样带噪（实测 3 次最小
// 值在 76ms 到 260ms 间波动），而两分支在同机同时段测量天然共享环境噪声。
// 未修复时「用户不存在」只有一次索引查询（亚毫秒），与密码错误的一次
// bcrypt 比较差 2-3 个数量级；修复后两者都是同一次比较，比值应接近 1。
// 高负载下单轮样本可能整体被毛刺覆盖（实测 12 轮里有 1 轮某分支的最小值
// 仍被抬高到 204ms），故阈值取 10 倍：对「未修复」仍有 10-40 倍判据余量。
func TestValidateAndFillMissingUserPaysHashCost(t *testing.T) {
	db := openTestDB(t, &User{})
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })

	const password = "a-sufficiently-long-test-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	require.NoError(t, err)
	user := &User{Username: "timing-equalizer", Password: string(hash), Status: common.UserStatusEnabled}
	require.NoError(t, DB.Create(user).Error)

	// 预热：首次「用户不存在」调用会触发 dummyPasswordHash 的一次性生成
	// （bcrypt.GenerateFromPassword 与比较同量级），必须排除在采样之外，
	// 否则首个样本多付一次生成代价，均值被系统性抬高、探针误报。
	warmMissing := &User{Username: "warmup-no-such-user", Password: password}
	require.ErrorIs(t, warmMissing.ValidateAndFill(), ErrInvalidCredentials)

	sample := func(username string, pass string) time.Duration {
		u := &User{Username: username, Password: pass}
		start := time.Now()
		err := u.ValidateAndFill()
		elapsed := time.Since(start)
		require.ErrorIs(t, err, ErrInvalidCredentials, "两个分支都必须是凭据错误")
		return elapsed
	}

	const rounds = 9
	minMissing := time.Duration(1 << 62)
	minWrong := time.Duration(1 << 62)
	for i := 0; i < rounds; i++ {
		if d := sample("no-such-user-"+string(rune('a'+i)), password); d < minMissing {
			minMissing = d
		}
		if d := sample(user.Username, "definitely-wrong-password"); d < minWrong {
			minWrong = d
		}
	}

	t.Logf("minMissing %v, minWrong %v over %d rounds", minMissing, minWrong, rounds)

	require.Greater(t, minMissing, minWrong/10,
		"用户不存在分支耗时不足密码错误分支的十分之一，耗时枚举仍然可行（%v vs %v）", minMissing, minWrong)
	require.Less(t, minMissing, minWrong*10,
		"用户不存在分支耗时超过密码错误分支的十倍，均衡方向异常（%v vs %v）", minMissing, minWrong)
}
