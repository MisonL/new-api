package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
)

type CodexCredentialRefreshOptions struct {
	ResetCaches bool
}

type CodexOAuthKey struct {
	IDToken      string `json:"id_token,omitempty"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`

	AccountID   string `json:"account_id,omitempty"`
	LastRefresh string `json:"last_refresh,omitempty"`
	Email       string `json:"email,omitempty"`
	Type        string `json:"type,omitempty"`
	Expired     string `json:"expired,omitempty"`
}

func parseCodexOAuthKey(raw string) (*CodexOAuthKey, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("codex channel: empty oauth key")
	}
	var key CodexOAuthKey
	if err := common.Unmarshal([]byte(raw), &key); err != nil {
		return nil, errors.New("codex channel: invalid oauth key json")
	}
	return &key, nil
}

func RefreshCodexChannelCredential(ctx context.Context, channelID int, opts CodexCredentialRefreshOptions) (*CodexOAuthKey, *model.Channel, error) {
	ch, err := model.GetChannelById(channelID, true)
	if err != nil {
		return nil, nil, err
	}
	if ch == nil {
		return nil, nil, fmt.Errorf("channel not found")
	}
	if ch.Type != constant.ChannelTypeCodex {
		return nil, nil, fmt.Errorf("channel type is not Codex")
	}

	// 刷新是「读凭证 -> 外部换 token -> 写回」的三段式，中间可能有几秒。
	// 期间管理员可能已经换成另一套凭证：无条件按 id 写回会把新凭证整块覆盖
	// 成旧账号刷新后的结果，已切换的账号重新变回渠道凭证。写回必须比对原值。
	originalKey := strings.TrimSpace(ch.Key)

	oauthKey, err := parseCodexOAuthKey(originalKey)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(oauthKey.RefreshToken) == "" {
		return nil, nil, fmt.Errorf("codex channel: refresh_token is required to refresh credential")
	}

	refreshCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	res, err := RefreshCodexOAuthTokenWithProxy(refreshCtx, oauthKey.RefreshToken, ch.GetSetting().Proxy)
	if err != nil {
		return nil, nil, err
	}

	oauthKey.AccessToken = res.AccessToken
	oauthKey.RefreshToken = res.RefreshToken
	oauthKey.LastRefresh = time.Now().Format(time.RFC3339)
	oauthKey.Expired = res.ExpiresAt.Format(time.RFC3339)
	if strings.TrimSpace(oauthKey.Type) == "" {
		oauthKey.Type = "codex"
	}

	if strings.TrimSpace(oauthKey.AccountID) == "" {
		if accountID, ok := ExtractCodexAccountIDFromJWT(oauthKey.AccessToken); ok {
			oauthKey.AccountID = accountID
		}
	}
	if strings.TrimSpace(oauthKey.Email) == "" {
		if email, ok := ExtractEmailFromJWT(oauthKey.AccessToken); ok {
			oauthKey.Email = email
		}
	}

	encoded, err := common.Marshal(oauthKey)
	if err != nil {
		return nil, nil, err
	}

	if err := writeBackCodexCredential(ch.Id, originalKey, string(encoded)); err != nil {
		return nil, nil, err
	}

	if opts.ResetCaches {
		model.InitChannelCache()
		ResetProxyClientCache()
	}

	return oauthKey, ch, nil
}

var errCodexCredentialChangedDuringRefresh = errors.New("codex channel: 凭证在刷新期间已被修改，请重新发起刷新")

// writeBackCodexCredential 只在渠道 key 仍是刷新开始时读到的那一份时才写回。
// 条件由 SQL 的 WHERE 承担，不依赖先读后判（那是两步，仍有窗口）。
func writeBackCodexCredential(channelID int, originalKey string, newKey string) error {
	result := model.DB.Model(&model.Channel{}).
		Where("id = ? AND key = ?", channelID, originalKey).
		Update("key", newKey)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	// RowsAffected 为 0 有两种来源：条件没匹配（凭证已被改写）或新值与旧值
	// 完全相同（MySQL 的「changed rows」语义）。重新读一次区分，避免把
	// 「token 没变化」误报成冲突。
	var stored string
	if err := model.DB.Model(&model.Channel{}).Where("id = ?", channelID).Pluck("key", &stored).Error; err != nil {
		return err
	}
	if stored == originalKey {
		return nil
	}
	return errCodexCredentialChangedDuringRefresh
}
