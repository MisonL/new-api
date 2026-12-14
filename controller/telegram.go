package controller

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// telegramMaxAuthAge bounds how long a widget-signed auth payload stays
// acceptable. Without it the signed query string is a permanent login
// credential for the account: any leak of the callback URL (browser history,
// proxy logs) could be replayed at any later time.
const telegramMaxAuthAge = 24 * time.Hour

// telegramClockSkew bounds how far into the future a signed auth_date may be.
// Without it a future timestamp (signable only by the token holder, but still)
// would stay inside the freshness window for as long as the timestamp lies
// ahead.
const telegramClockSkew = 5 * time.Minute

// telegramUsedAuth remembers consumed auth payloads so a valid signature
// cannot be replayed even within the freshness window. Keyed by the full
// signed hash; entries expire lazily. Widgets sign per-login data, so the
// set stays bounded by real logins.
//
// 这是 Redis 不可用时的进程内兜底。多实例部署下进程内集合各存一份，同一签名
// 可以在另一实例上重放；配置了 Redis 时以 SET NX 为准（跨实例唯一），Redis
// 不可用则显式失败——与桌面端 OAuth handoff 的"Redis 不可用即失败"同一约定，
// 不静默降级成各实例各放行一次。
var telegramUsedAuth sync.Map // map[string]time.Time (consumed at)

const telegramUsedAuthRedisPrefix = "telegram:used_auth:"

// telegramAuthOnce rejects a signature that was already consumed. A cleanup
// pass runs opportunistically; correctness does not depend on it, because an
// expired entry is rejected by the auth_date freshness check anyway.
// telegramUsedAuthSweepCounter 每 N 次消费顺带清扫一次过期条目：map 的注释
// 声称懒惰清理，但代码里从未实现——Redis 未启用时每次登录永久占一条。
var telegramUsedAuthSweepCounter atomic.Int64

func telegramAuthOnce(hash string) bool {
	consumed, ok := consumeTelegramAuthOnce(hash)
	if !ok {
		return false
	}
	if consumed == nil {
		return true
	}
	// Redis path: the SET NX is authoritative and already bounds replay across
	// instances; the in-process map only short-circuits obvious repeats.
	_, loaded := telegramUsedAuth.LoadOrStore(hash, time.Now())
	if !loaded && telegramUsedAuthSweepCounter.Add(1)%64 == 0 {
		cutoff := time.Now().Add(-telegramMaxAuthAge)
		telegramUsedAuth.Range(func(key, value any) bool {
			if at, ok := value.(time.Time); ok && at.Before(cutoff) {
				telegramUsedAuth.Delete(key)
			}
			return true
		})
	}
	return !loaded
}

// consumeTelegramAuthOnce returns (consumed, allowed):
//   - Redis enabled: (nil, false) on replay or error, (nil, true) on success.
//   - Redis disabled: (marker, true) so the caller falls back to the in-process
//     map; replay is caught there.
func consumeTelegramAuthOnce(hash string) (marker *struct{}, allowed bool) {
	if !common.RedisEnabled || common.RDB == nil {
		return &struct{}{}, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ok, err := common.RDB.SetNX(ctx, telegramUsedAuthRedisPrefix+hash, time.Now().Unix(), telegramMaxAuthAge).Result()
	if err != nil {
		common.SysError("telegram auth one-time check unavailable: " + err.Error())
		return nil, false
	}
	if !ok {
		return nil, false
	}
	return nil, true
}

func TelegramBind(c *gin.Context) {
	if !common.TelegramOAuthEnabled {
		c.JSON(200, gin.H{
			"message": "管理员未开启通过 Telegram 登录以及注册",
			"success": false,
		})
		return
	}
	// 与 TelegramLogin 同理：签名 payload 只能证明它由 bot 签发，不能证明
	// 绑定动作来自本浏览器。缺少会话内 state 时，攻击者把自己的签名 payload
	// 拼成绑定链接送进受害者浏览器，受害者账号就会被绑到攻击者的 Telegram，
	// 之后攻击者可用 Telegram 登录进入受害者账户（登录 CSRF）。
	if !validateOAuthState(c, c.Query("state")) {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "OAuth state 校验失败，请刷新页面后重试",
		})
		return
	}
	params := c.Request.URL.Query()
	if !checkTelegramAuthorization(params, common.TelegramBotToken) {
		c.JSON(200, gin.H{
			"message": "无效的请求",
			"success": false,
		})
		return
	}
	telegramId := telegramParamID(params)
	if telegramId == "" {
		c.JSON(200, gin.H{
			"message": "无效的请求",
			"success": false,
		})
		return
	}
	// telegram_id 只有普通索引：两个会话并发绑定同一 Telegram 时，双方都
	// 读到「未占用」再各自整行 Update，同一身份落进两个账户，之后用该
	// Telegram 登录时 First 查询任意选边就是接管面。查重与写入放进与密码
	// 注册同一把身份键锁；会话解析放进锁内，保证「检查-写入」原子。
	user, sessionErr := getSessionUser(c)
	if sessionErr != nil {
		c.JSON(200, gin.H{
			"message": sessionErr.Error(),
			"success": false,
		})
		return
	}
	// telegram_id 只有普通索引：两个会话并发绑定同一 Telegram 时，双方都
	// 读到「未占用」再各自整行 Update，同一身份落进两个账户，之后经该
	// Telegram 登录时 First 查询任意选边就是接管面。查重与写进放进同一把
	// 身份键锁，与密码注册同机制。
	if err := bindTelegramIdentity(c.Request.Context(), user, telegramId); err != nil {
		message := err.Error()
		if errors.Is(err, errOAuthIdentityAlreadyTaken) {
			message = "该 Telegram 账户已被绑定"
		} else if errors.Is(err, common.ErrKeyLockTimeout) {
			message = "该身份正在完成登录或绑定，请稍后重试"
		}
		c.JSON(200, gin.H{
			"message": message,
			"success": false,
		})
		return
	}
	// 绑定成功即消费 state：nonce 只为这一次绑定服务，留存在会话里
	// 等于可重放。失败路径不消费，用户换一个 payload 重试仍然可行。
	consumeOAuthState(c)

	// XHR 调用（axios 跟随 302 拿到 HTML 无法解析）返回 JSON；浏览器整页
	// 跳转保持 302 到个人资料页。
	if strings.Contains(c.GetHeader("Accept"), "application/json") {
		c.JSON(200, gin.H{
			"message": "",
			"success": true,
			"data":    "bind",
		})
		return
	}
	c.Redirect(302, "/console/personal")
}

func TelegramLogin(c *gin.Context) {
	if !common.TelegramOAuthEnabled {
		c.JSON(200, gin.H{
			"message": "管理员未开启通过 Telegram 登录以及注册",
			"success": false,
		})
		return
	}
	// 与微信登录同理：签名 payload 只能证明它由 bot 签发，不能证明它来自
	// 发起登录的浏览器。要求会话内的 state，挡住把攻击者自己的 payload
	// 拼成链接送进受害者浏览器的登录 CSRF。
	if !validateOAuthState(c, c.Query("state")) {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "OAuth state 校验失败，请刷新页面后重试",
		})
		return
	}
	params := c.Request.URL.Query()
	if !checkTelegramAuthorization(params, common.TelegramBotToken) {
		c.JSON(200, gin.H{
			"message": "无效的请求",
			"success": false,
		})
		return
	}

	telegramId := telegramParamID(params)
	if telegramId == "" {
		c.JSON(200, gin.H{
			"message": "无效的请求",
			"success": false,
		})
		return
	}
	user := model.User{TelegramId: telegramId}
	if err := user.FillUserByTelegramId(); err != nil {
		c.JSON(200, gin.H{
			"message": err.Error(),
			"success": false,
		})
		return
	}
	setupLogin(&user, c)
}

// bindTelegramIdentity 在身份键锁内完成「查重 -> 写入」，两个会话并发绑
// 定同一 Telegram 时后者显式失败。
func bindTelegramIdentity(ctx context.Context, user *model.User, telegramId string) error {
	return common.WithKeyLocks(ctx,
		[]string{"oauth:identity:telegram:" + strings.TrimSpace(telegramId)},
		registerIdentityLockTimeout, registerIdentityLockTTL, func() error {
			if model.IsTelegramIdAlreadyTaken(telegramId) {
				return errOAuthIdentityAlreadyTaken
			}
			user.TelegramId = telegramId
			return user.Update(false)
		})
}

func checkTelegramAuthorization(params map[string][]string, token string) bool {
	// fail-closed：开关启用而 token 被清空时，HMAC 钥匙退化为 sha256("")
	// 这一公开常量，任何人可离线伪造合法签名接管绑定账户。宁可拒绝全部
	// 请求，也不接受可伪造的"验证"。
	if strings.TrimSpace(token) == "" {
		return false
	}

	// Freshness: a signed payload older than telegramMaxAuthAge is rejected
	// even with a valid HMAC (see telegramMaxAuthAge).
	if vals, ok := params["auth_date"]; ok && len(vals) > 0 {
		if ts, err := strconv.ParseInt(strings.TrimSpace(vals[0]), 10, 64); err == nil {
			age := time.Since(time.Unix(ts, 0))
			if age > telegramMaxAuthAge || age < -telegramClockSkew {
				return false
			}
		} else {
			return false
		}
	} else {
		return false
	}

	strs := []string{}
	var hash = ""
	for k, v := range params {
		if k == "hash" {
			hash = v[0]
			continue
		}
		// state 由网关自己追加，不是 widget 签名载荷的一部分。
		if k == "state" {
			continue
		}
		strs = append(strs, k+"="+v[0])
	}
	sort.Strings(strs)
	var imploded = ""
	for _, s := range strs {
		if imploded != "" {
			imploded += "\n"
		}
		imploded += s
	}
	sha256hash := sha256.New()
	io.WriteString(sha256hash, token)
	hmachash := hmac.New(sha256.New, sha256hash.Sum(nil))
	io.WriteString(hmachash, imploded)
	ss := hex.EncodeToString(hmachash.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(hash), []byte(ss)) != 1 {
		return false
	}
	// One-time consumption: a valid signature is spent on first use.
	return telegramAuthOnce(hash)
}

// telegramParamID extracts the widget-signed "id" parameter. The verifier
// requires its presence implicitly (a missing id changes the signed payload),
// but callers index params["id"][0] directly; a crafted-but-valid signature
// without an id would panic on the index. Empty means "absent or empty".
func telegramParamID(params map[string][]string) string {
	vals, ok := params["id"]
	if !ok || len(vals) == 0 {
		return ""
	}
	return vals[0]
}
