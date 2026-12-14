package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 管理员建号与自助注册共享同一套身份规则：email 不是唯一索引，先查后插在
// 并发下会写出两个同邮箱账号，之后按邮箱重置密码会因命中多行而拒绝。
func TestCreateUserDoesNotCreateDuplicateEmailConcurrently(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	gin.SetMode(gin.TestMode)

	originalRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = originalRedisEnabled })

	router := gin.New()
	router.POST("/api/user", func(c *gin.Context) {
		c.Set("role", common.RoleAdminUser)
		CreateUser(c)
	})

	email := "admin-created-shared@example.com"
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, name := range []string{"admin-made-a", "admin-made-b"} {
		wg.Add(1)
		go func(username string) {
			defer wg.Done()
			body := `{"username":"` + username + `","password":"12345678","email":"` + email + `"}`
			req := httptest.NewRequest(http.MethodPost, "/api/user", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			<-start
			router.ServeHTTP(httptest.NewRecorder(), req)
		}(name)
	}
	close(start)
	wg.Wait()

	var count int64
	require.NoError(t, model.DB.Unscoped().Model(&model.User{}).Where("email = ?", email).Count(&count).Error)
	require.Equal(t, int64(1), count, "two admin creates must not claim the same email twice")
}
