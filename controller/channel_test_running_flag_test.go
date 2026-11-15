package controller

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// 运行标记在查库之前就置位，而负责清理它的 defer 只在后面的 gopool 闭包里。
// 查库失败直接返回会把标记永久留在 true：数据库恢复后自动与手动全量渠道
// 测试都只会得到「测试已在运行中」，直到进程重启。
func TestTestAllChannelsReleasesRunningFlagWhenChannelQueryFails(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	previous := testAllChannelsRunning
	t.Cleanup(func() {
		testAllChannelsLock.Lock()
		testAllChannelsRunning = previous
		testAllChannelsLock.Unlock()
	})
	testAllChannelsLock.Lock()
	testAllChannelsRunning = false
	testAllChannelsLock.Unlock()

	// resolveChannelTestUserID 找不到 root 用户时会先返回错误，那样根本走不到
	// 运行标记这段逻辑，用例会为错误的理由通过。
	rootUser := model.User{Username: "channel-test-root", Password: "Password123!", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&rootUser).Error)

	require.NoError(t, model.DB.Migrator().DropTable(&model.Channel{}))

	firstErr := testAllChannels(false)
	require.Error(t, firstErr, "channel query failure must surface as an error")

	testAllChannelsLock.Lock()
	running := testAllChannelsRunning
	testAllChannelsLock.Unlock()
	require.False(t, running, "running flag must be released when the channel query fails")

	secondErr := testAllChannels(false)
	require.Error(t, secondErr)
	require.False(t, strings.Contains(secondErr.Error(), "测试已在运行中"),
		"a later run must reach the query again instead of reporting a stuck running flag, got %q", secondErr.Error())
}
