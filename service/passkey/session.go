package passkey

import (
	"errors"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	webauthn "github.com/go-webauthn/webauthn/webauthn"
)

// sessionConsumedKeyPrefix 标记某个挑战已经用掉。cookie store 的会话由客户端
// 持有，PopSessionData 只是让响应下发一个删除了该键的 Cookie：截获的旧 Cookie
// 里挑战仍完整存在。平台认证器的签名计数常常恒为 0（双零计数不触发克隆
// 警告），同一份 assertion 因此可以被旧 Cookie 反复重放。这里在完成验证成功
// 后往 Cookie 里写一个按挑战绑定的已消费标记，并整体重签：只持有完成之前那份
// Cookie 的请求看不到标记，无法通过完成接口。
func sessionConsumedKey(challenge string) string {
	return "passkey_consumed:" + challenge
}

// SessionConsumedMarkerKey 暴露已消费标记的 session 键，供调用方把它与
// PasskeyReady 等标记写进同一次 session.Save。
func SessionConsumedMarkerKey(challenge string) string {
	return sessionConsumedKey(challenge)
}

// MarkSessionChallengeConsumed 在完成验证成功后把该挑战标记为已消费。
func MarkSessionChallengeConsumed(c *gin.Context, challenge string) error {
	if challenge == "" || c == nil {
		return nil
	}
	session := sessions.Default(c)
	session.Set(sessionConsumedKey(challenge), common.GetTimestamp())
	return session.Save()
}

// SessionChallengeConsumed 报告该挑战是否已经成功完成过。
func SessionChallengeConsumed(c *gin.Context, challenge string) bool {
	if challenge == "" || c == nil {
		return false
	}
	return sessions.Default(c).Get(sessionConsumedKey(challenge)) != nil
}

var errSessionNotFound = errors.New("Passkey 会话不存在或已过期")

func SaveSessionData(c *gin.Context, key string, data *webauthn.SessionData) error {
	session := sessions.Default(c)
	if data == nil {
		session.Delete(key)
		return session.Save()
	}
	payload, err := common.Marshal(data)
	if err != nil {
		return err
	}
	session.Set(key, string(payload))
	return session.Save()
}

func PopSessionData(c *gin.Context, key string) (*webauthn.SessionData, error) {
	session := sessions.Default(c)
	raw := session.Get(key)
	if raw == nil {
		return nil, errSessionNotFound
	}
	session.Delete(key)
	_ = session.Save()
	var data webauthn.SessionData
	switch value := raw.(type) {
	case string:
		if err := common.Unmarshal([]byte(value), &data); err != nil {
			return nil, err
		}
	case []byte:
		if err := common.Unmarshal(value, &data); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("Passkey 会话格式无效")
	}
	return &data, nil
}
