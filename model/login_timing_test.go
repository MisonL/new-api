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
// 断言口径：先在本机标定一次 bcrypt 比较的代价 C（不同硬件从 60ms 到
// 500ms），再要求「不存在用户」的均值进入「密码错误」均值的 C/2 邻域、
// 且自身不低于 C/4。未修复时前者差距约等于整个 C，后者是 1ms 量级。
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

	// 标定：本机一次哈希比较的代价。首次调用含库热身，弃掉后取 3 次最小值。
	require.False(t, common.ValidatePasswordAndHash("warmup-password", string(hash)))
	hashCost := time.Duration(1 << 62)
	for i := 0; i < 3; i++ {
		start := time.Now()
		require.False(t, common.ValidatePasswordAndHash("definitely-wrong-password", string(hash)))
		if d := time.Since(start); d < hashCost {
			hashCost = d
		}
	}
	require.Positive(t, hashCost, "哈希标定必须耗时为正")

	sample := func(username string, pass string) time.Duration {
		u := &User{Username: username, Password: pass}
		start := time.Now()
		err := u.ValidateAndFill()
		elapsed := time.Since(start)
		require.ErrorIs(t, err, ErrInvalidCredentials, "两个分支都必须是凭据错误")
		return elapsed
	}

	const rounds = 5
	var missingTotal, wrongTotal time.Duration
	for i := 0; i < rounds; i++ {
		missingTotal += sample("no-such-user-"+string(rune('a'+i)), password)
		wrongTotal += sample(user.Username, "definitely-wrong-password")
	}
	meanMissing := missingTotal / rounds
	meanWrong := wrongTotal / rounds

	t.Logf("calibrated hash cost %v; meanMissing %v, meanWrong %v", hashCost, meanMissing, meanWrong)

	require.Less(t, absDuration(meanWrong-meanMissing), hashCost/2,
		"不存在用户与密码错误的失败耗时不得有可判别的差距（%v vs %v）", meanMissing, meanWrong)
	require.Greater(t, meanMissing, hashCost/4,
		"用户不存在分支没有付出哈希比较的代价，耗时枚举仍然可行")
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
