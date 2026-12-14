package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// 桌面端 OAuth 绑定的发起只校验了当时的会话世代，而回调与浏览器确认发生在
// 10 分钟 TTL 内。这期间用户改密会递增 SessionEpoch：改密前窃取的会话签发的
// 请求若仍能完成绑定，攻击者就能把自己的 IdP 账号挂进目标账户（未开 2FA 时
// 等于持久接管）。发起时记录的世代必须与提交时的当前世代一致。
func TestEnsureDesktopBindSessionStillCurrent(t *testing.T) {
	bindRequest := &desktopOAuthRequest{Mode: desktopOAuthModeBind, BindUserID: 42, BindSessionEpoch: 7}

	require.NoError(t, ensureDesktopBindSessionStillCurrent(bindRequest, &model.User{Id: 42, SessionEpoch: 7}))

	err := ensureDesktopBindSessionStillCurrent(bindRequest, &model.User{Id: 42, SessionEpoch: 8})
	require.ErrorIs(t, err, errDesktopBindSessionRevoked,
		"a password change between request creation and completion must invalidate the bind")

	// 登录模式不受影响：它不绑定第三方身份，改密后重新登录本来就是正常的。
	loginRequest := &desktopOAuthRequest{Mode: desktopOAuthModeLogin, BindSessionEpoch: 7}
	require.NoError(t, ensureDesktopBindSessionStillCurrent(loginRequest, &model.User{Id: 42, SessionEpoch: 99}))

	require.ErrorIs(t, ensureDesktopBindSessionStillCurrent(bindRequest, nil), errDesktopBindSessionRevoked)
	require.ErrorIs(t, ensureDesktopBindSessionStillCurrent(nil, &model.User{Id: 42}), errDesktopBindSessionRevoked)
}

// 发起绑定时必须把当时的会话世代写进请求记录，否则上面那条校验永远看到 0。
func TestCreateDesktopOAuthRequestRecordsBindSessionEpoch(t *testing.T) {
	resetDesktopOAuthStoreForTest(newMemoryDesktopOAuthStore())
	t.Cleanup(func() { resetDesktopOAuthStoreForTest(nil) })

	request, err := createDesktopOAuthRequest("epoch-oauth", desktopOAuthModeBind, 42, 7, "")
	require.NoError(t, err)
	require.EqualValues(t, 7, request.BindSessionEpoch)

	stored, found, err := getDesktopOAuthRequestByHandoff(request.HandoffToken)
	require.NoError(t, err)
	require.True(t, found)
	require.EqualValues(t, 7, stored.BindSessionEpoch, "the epoch must survive the store round-trip")
}
