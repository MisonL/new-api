package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

type wechatLoginResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

func getWeChatIdByCode(code string) (string, error) {
	if code == "" {
		return "", errors.New("无效的参数")
	}
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/api/wechat/user?code=%s", common.WeChatServerAddress, url.QueryEscape(code)), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", common.WeChatServerToken)
	client := http.Client{
		Timeout: 5 * time.Second,
	}
	httpResponse, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer httpResponse.Body.Close()
	var res wechatLoginResponse
	err = common.DecodeJson(httpResponse.Body, &res)
	if err != nil {
		return "", err
	}
	if !res.Success {
		return "", errors.New(res.Message)
	}
	if res.Data == "" {
		return "", errors.New("验证码错误或已过期")
	}
	return res.Data, nil
}

func WeChatAuth(c *gin.Context) {
	if !common.WeChatAuthEnabled {
		c.JSON(http.StatusOK, gin.H{
			"message": "管理员未开启通过微信登录以及注册",
			"success": false,
		})
		return
	}
	// 微信登录是公开 GET，必须绑定发起登录的浏览器：state 由 /api/oauth/state
	// 写进会话，前端在提交 code 时带回。否则攻击者用自己的微信拿到 code，
	// 把 /api/oauth/wechat?code=... 送进受害者浏览器，就把受害者登进了
	// 攻击者账号（登录 CSRF）。
	if !validateOAuthState(c, c.Query("state")) {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": "OAuth state 校验失败，请刷新页面后重试",
		})
		return
	}
	code := c.Query("code")
	wechatId, err := getWeChatIdByCode(code)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"message": err.Error(),
			"success": false,
		})
		return
	}
	user := model.User{
		WeChatId: wechatId,
	}
	if model.IsWeChatIdAlreadyTaken(wechatId) {
		err := user.FillUserByWeChatId()
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		if user.Id == 0 {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "用户已注销",
			})
			return
		}
	} else {
		if common.RegisterEnabled {
			user.Username = "wechat_" + strconv.Itoa(model.GetMaxUserId()+1)
			user.DisplayName = "WeChat User"
			user.Role = common.RoleCommonUser
			user.Status = common.UserStatusEnabled

			if err := user.Insert(0); err != nil {
				c.JSON(http.StatusOK, gin.H{
					"success": false,
					"message": err.Error(),
				})
				return
			}
		} else {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "管理员关闭了新用户注册",
			})
			return
		}
	}

	if user.Status != common.UserStatusEnabled {
		c.JSON(http.StatusOK, gin.H{
			"message": "用户已被封禁",
			"success": false,
		})
		return
	}
	setupLogin(&user, c)
}

type wechatBindRequest struct {
	Code string `json:"code"`
}

// bindWeChatIdentity 在身份键锁内完成「查重 -> 写入」：两个会话并发绑定
// 同一微信时后者显式失败，而不是双双静默成功留下两行同一身份。
func bindWeChatIdentity(ctx context.Context, user *model.User, wechatId string) error {
	return common.WithKeyLocks(ctx,
		[]string{"oauth:identity:wechat:" + strings.TrimSpace(wechatId)},
		registerIdentityLockTimeout, registerIdentityLockTTL, func() error {
			if model.IsWeChatIdAlreadyTaken(wechatId) {
				return errOAuthIdentityAlreadyTaken
			}
			user.WeChatId = wechatId
			return user.Update(false)
		})
}

func WeChatBind(c *gin.Context) {
	if !common.WeChatAuthEnabled {
		c.JSON(http.StatusOK, gin.H{
			"message": "管理员未开启通过微信登录以及注册",
			"success": false,
		})
		return
	}
	user, err := getSessionUser(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var req wechatBindRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "无效的请求",
		})
		return
	}
	code := req.Code
	wechatId, err := getWeChatIdByCode(code)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"message": err.Error(),
			"success": false,
		})
		return
	}
	// wechat_id 只有普通索引：两个会话并发绑定同一微信时，双方都读到
	// 「未占用」再各自整行 Update，同一身份落进两个账户，First 查询任意
	// 选边就是接管面。查重与写入放进与密码注册同一把身份键锁。
	claimErr := bindWeChatIdentity(c.Request.Context(), user, wechatId)
	if claimErr != nil {
		if errors.Is(claimErr, errOAuthIdentityAlreadyTaken) {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "该微信账号已被绑定",
			})
			return
		}
		if errors.Is(claimErr, common.ErrKeyLockTimeout) {
			common.ApiErrorMsg(c, "该身份正在完成登录或绑定，请稍后重试")
			return
		}
		common.ApiError(c, claimErr)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}
