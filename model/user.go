package model

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/bytedance/gopkg/util/gopool"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const UserNameMaxLength = 20

// User if you add sensitive fields, don't forget to clean them in setupLogin function.
// Otherwise, the sensitive information will be saved on local storage in plain text!
type User struct {
	Id               int    `json:"id"`
	Username         string `json:"username" gorm:"unique" validate:"max=20"`
	Password         string `json:"password" gorm:"not null;" validate:"min=8,max=20"`
	OriginalPassword string `json:"original_password" gorm:"-:all"` // this field is only for Password change verification, don't save it to database!
	DisplayName      string `json:"display_name" gorm:"index" validate:"max=20"`
	Role             int    `json:"role" gorm:"type:int;default:1"`   // admin, common
	Status           int    `json:"status" gorm:"type:int;default:1"` // enabled, disabled
	Email            string `json:"email" gorm:"index" validate:"max=50"`
	GitHubId         string `json:"github_id" gorm:"column:github_id;index"`
	DiscordId        string `json:"discord_id" gorm:"column:discord_id;index"`
	OidcId           string `json:"oidc_id" gorm:"column:oidc_id;index"`
	WeChatId         string `json:"wechat_id" gorm:"column:wechat_id;index"`
	TelegramId       string `json:"telegram_id" gorm:"column:telegram_id;index"`
	VerificationCode string `json:"verification_code" gorm:"-:all"` // this field is only for Email verification, don't save it to database!
	// json:"-" keeps the system-management token out of every serialised User
	// (self info, admin user lists): an admin reading /api/user/self of the
	// root account must not obtain root's token. The owner reads their token
	// through the explicit generate/GET endpoints, which return the field
	// directly, so Go-level access stays intact.
	AccessToken     *string        `json:"-" gorm:"type:char(32);column:access_token;uniqueIndex"` // this token is for system management
	Quota           int            `json:"quota" gorm:"type:int;default:0"`
	UsedQuota       int            `json:"used_quota" gorm:"type:int;default:0;column:used_quota"` // used quota
	RequestCount    int            `json:"request_count" gorm:"type:int;default:0;"`               // request number
	Group           string         `json:"group" gorm:"type:varchar(64);default:'default'"`
	AffCode         string         `json:"aff_code" gorm:"type:varchar(32);column:aff_code;uniqueIndex"`
	AffCount        int            `json:"aff_count" gorm:"type:int;default:0;column:aff_count"`
	AffQuota        int            `json:"aff_quota" gorm:"type:int;default:0;column:aff_quota"`           // 邀请剩余额度
	AffHistoryQuota int            `json:"aff_history_quota" gorm:"type:int;default:0;column:aff_history"` // 邀请历史额度
	InviterId       int            `json:"inviter_id" gorm:"type:int;column:inviter_id;index"`
	DeletedAt       gorm.DeletedAt `gorm:"index"`
	LinuxDOId       string         `json:"linux_do_id" gorm:"column:linux_do_id;index"`
	Setting         string         `json:"setting" gorm:"type:text;column:setting"`
	Remark          string         `json:"remark,omitempty" gorm:"type:varchar(255)" validate:"max=255"`
	StripeCustomer  string         `json:"stripe_customer" gorm:"type:varchar(64);column:stripe_customer;index"`
	CreatedAt       int64          `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	LastLoginAt     int64          `json:"last_login_at" gorm:"default:0;column:last_login_at"`
	// SessionEpoch 是会话世代：签发的会话记住签发时的值，鉴权时与当前值比对。
	// 密码修改或重置会递增它，使该用户此前在所有设备上签发的会话立即失效。
	// 不需要在任何响应里出现，json:"-" 避免它进入用户序列化输出。
	SessionEpoch int64 `json:"-" gorm:"not null;default:0;column:session_epoch"`
	// SchemaVersion 是用户行每次权威变更的单调版本号，不参与序列化。用户缓存
	// 用它（而不是「读库时刻」）判断回填快照是否仍是最新：权威写库的同一事务
	// 里递增它，回填比对缓存里的版本号，严格更大才允许整体重建缓存。
	SchemaVersion int64 `json:"-" gorm:"not null;default:0;column:schema_version"`
}

func (user *User) ToBaseUser() *UserBase {
	cache := &UserBase{
		Id:            user.Id,
		Group:         user.Group,
		Quota:         user.Quota,
		Role:          user.Role,
		Status:        user.Status,
		Username:      user.Username,
		Setting:       user.Setting,
		Email:         user.Email,
		SessionEpoch:  user.SessionEpoch,
		SchemaVersion: user.SchemaVersion,
	}
	return cache
}

func (user *User) GetAccessToken() string {
	if user.AccessToken == nil {
		return ""
	}
	return *user.AccessToken
}

func (user *User) SetAccessToken(token string) {
	user.AccessToken = &token
}

func (user *User) GetSetting() dto.UserSetting {
	setting := dto.UserSetting{}
	if user.Setting != "" {
		err := common.Unmarshal([]byte(user.Setting), &setting)
		if err != nil {
			common.SysLog("failed to unmarshal setting: " + err.Error())
		}
	}
	return setting
}

// UpdateSettingOnly 只写 setting 列并在同一事务里递增 schema_version。
//
// 偏好保存是读改写：调用方先 GetUserById 拿到整行、改 setting 再 Save。
// 走整对象 Update 会把读到的旧 Status/Role/Group 一并写回，管理员在这两次
// 读取之间禁用或降权用户时，旧值会被偏好保存覆盖并重新进缓存。
func (user *User) UpdateSettingOnly(setting dto.UserSetting) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&User{}).Where("id = ?", user.Id).
			UpdateColumn("setting", string(settingBytes)).Error; err != nil {
			return err
		}
		return bumpUserSchemaVersionTx(tx, user.Id)
	}); err != nil {
		return err
	}
	// 提交后重新读整行再写缓存：此时 Status/Role 是库里的当前值，不是调用方
	// 手上的旧快照。版本号比较会拦住并发变更：若管理员在这两步之间禁用，
	// 对方已把缓存版本推进到更高值，这次写入只会补缺失字段。
	var row User
	if err := DB.First(&row, user.Id).Error; err != nil {
		return err
	}
	return updateUserCache(row)
}

func (user *User) SetSetting(setting dto.UserSetting) {
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		common.SysLog("failed to marshal setting: " + err.Error())
		return
	}
	user.Setting = string(settingBytes)
}

// ForAdminView 返回一份可安全下发给管理员界面（用户列表/用户详情）的副本。
//
// 管理员没有查看或使用他人通知凭据的需要：webhook_secret、gotify_token 和
// 带设备 key 的 bark_url 只对该用户本人有意义，一旦随列表下发就等于所有
// 管理员共享了这些凭据。原对象不被修改，计费等内部路径仍读到完整设置。
func (user *User) ForAdminView() *User {
	if user == nil || user.Setting == "" {
		return user
	}
	view := *user
	setting := view.GetSetting()
	setting.WebhookSecret = ""
	setting.GotifyToken = ""
	setting.BarkUrl = ""
	view.SetSetting(setting)
	return &view
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfigForRole(userRole int) string {
	defaultConfig := map[string]interface{}{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]interface{}{
		"enabled":    true,
		"playground": true,
		"chat":       true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]interface{}{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]interface{}{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := common.Marshal(defaultConfig)
	if err != nil {
		common.SysLog("生成默认边栏配置失败: " + err.Error())
		return ""
	}

	return string(configBytes)
}

// CheckUserExistOrDeleted check if user exist or deleted, if not exist, return false, nil, if deleted or exist, return true, nil
func CheckUserExistOrDeleted(username string, email string) (bool, error) {
	var user User

	// err := DB.Unscoped().First(&user, "username = ? or email = ?", username, email).Error
	// check email if empty
	var err error
	if email == "" {
		err = DB.Unscoped().First(&user, "username = ?", username).Error
	} else {
		err = DB.Unscoped().First(&user, "username = ? or email = ?", username, email).Error
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// not exist, return false, nil
			return false, nil
		}
		// other error, return false, err
		return false, err
	}
	// exist, return true, nil
	return true, nil
}

func GetMaxUserId() int {
	var user User
	DB.Unscoped().Last(&user)
	return user.Id
}

// UserListFilter 是用户列表的服务端筛选条件。前端的状态/角色/分组筛选
// 此前只在已拉取的那一页内生效，分页总数却按全量用户统计：筛选后页码仍按
// 全量显示，翻页可能得到空页。Count 与取数必须共用同一组条件。
type UserListFilter struct {
	Keyword string
	Group   string
	// Status 取值 "1" / "2" / "deleted"；多个值之间是 OR 关系。
	Status []string
	// Role 取值 "1" / "10" / "100"；多个值之间是 OR 关系。
	Role []string
}

func (filter UserListFilter) apply(db *gorm.DB) *gorm.DB {
	includeDeleted := false
	for _, status := range filter.Status {
		if status == "deleted" {
			includeDeleted = true
		}
	}
	// 未筛选状态时保持旧行为：软删除用户仍出现在列表里（前端据此显示
	// 「已删除」徽章、允许管理员清理）。只有明确筛选启用/禁用时才排除墓碑行。
	query := db.Unscoped()
	if filter.Keyword != "" {
		like := "%" + filter.Keyword + "%"
		condition := "username LIKE ? OR email LIKE ? OR display_name LIKE ?"
		if keywordInt, err := strconv.Atoi(filter.Keyword); err == nil {
			condition = "id = ? OR " + condition
			query = query.Where(condition, keywordInt, like, like, like)
		} else {
			query = query.Where(condition, like, like, like)
		}
	}
	if filter.Group != "" {
		query = query.Where(commonGroupCol+" = ?", filter.Group)
	}
	// deleted 指软删除行；与启用/禁用一起选中时按 OR 合并。未选任何状态
	// 时上面已按旧行为返回全部行。
	statusValues := make([]int, 0, len(filter.Status))
	for _, status := range filter.Status {
		if status == "deleted" {
			continue
		}
		if value, err := strconv.Atoi(status); err == nil {
			statusValues = append(statusValues, value)
		}
	}
	switch {
	case includeDeleted && len(statusValues) > 0:
		query = query.Where("deleted_at IS NOT NULL OR status IN ?", statusValues)
	case includeDeleted:
		query = query.Where("deleted_at IS NOT NULL")
	case len(statusValues) > 0:
		query = query.Where("deleted_at IS NULL AND status IN ?", statusValues)
	}
	if len(filter.Role) > 0 {
		roles := make([]int, 0, len(filter.Role))
		for _, role := range filter.Role {
			if value, err := strconv.Atoi(role); err == nil {
				roles = append(roles, value)
			}
		}
		if len(roles) > 0 {
			query = query.Where("role IN ?", roles)
		}
	}
	return query
}

// ListUsers 按筛选条件统计并返回一页用户；Count 与取数使用同一组条件。
func ListUsers(filter UserListFilter, offset int, limit int) ([]*User, int64, error) {
	var total int64
	query := filter.apply(DB.Model(&User{}))
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	users := make([]*User, 0)
	if err := query.Omit("password").Order("id desc").Offset(offset).Limit(limit).Find(&users).Error; err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

func GetUserById(id int, selectAll bool) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	user := User{Id: id}
	var err error = nil
	if selectAll {
		err = DB.First(&user, "id = ?", id).Error
	} else {
		err = DB.Omit("password").First(&user, "id = ?", id).Error
	}
	return &user, err
}

// GetUserByIdUnscoped returns a user row including soft-deleted ones. The
// identity checks (IsEmailAlreadyTaken and friends) are deliberately unscoped
// so a deleted account's identity cannot be silently reclaimed, which also
// means a soft-deleted row keeps its email / OAuth id reserved. Admin hard
// delete is the only path that releases those values, so it must be able to
// see the tombstone row that a scoped read hides.
func GetUserByIdUnscoped(id int) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	user := User{Id: id}
	if err := DB.Unscoped().Omit("password").First(&user, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func GetUserIdentityById(id int) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	user := User{}
	err := DB.Select("id", "username", "role", "status", "group", "session_epoch").
		First(&user, "id = ?", id).Error
	return &user, err
}

// ResolveInviterIdByAffCode 把注册请求里的邀请码解析为邀请人 ID。空码和
// 查不到对应账号的码都表示「不带邀请人注册」，返回 (0, nil)；数据库故障
// 必须如实返回错误——一次读抖动若被当成「无效邀请码」，注册会静默丢掉
// 邀请关系与双方奖励，且没有任何补发路径。
func ResolveInviterIdByAffCode(affCode string) (int, error) {
	affCode = strings.TrimSpace(affCode)
	if affCode == "" {
		return 0, nil
	}
	inviterId, err := GetUserIdByAffCode(affCode)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, nil
		}
		return 0, err
	}
	return inviterId, nil
}

func GetUserIdByAffCode(affCode string) (int, error) {
	if affCode == "" {
		return 0, errors.New("affCode 为空！")
	}
	var user User
	err := DB.Select("id").First(&user, "aff_code = ?", affCode).Error
	return user.Id, err
}

func DeleteUserById(id int) (err error) {
	if id == 0 {
		return errors.New("id 为空！")
	}
	user := User{Id: id}
	return user.Delete()
}

func HardDeleteUserById(id int) error {
	if id == 0 {
		return errors.New("id 为空！")
	}
	err := DB.Unscoped().Delete(&User{}, "id = ?", id).Error
	return err
}

// inviteUser credits the inviter with one more invite. All three counters are
// maintained with SQL-level relative updates: a full-row DB.Save would write
// the pre-read snapshot back and revert any settlement (quota = quota - ?)
// that landed between the read and the write.
// creditInviteeQuota 发放「使用邀请码注册」赠额。失败必须显式记录：此前
// 错误被 `_ =` 丢弃、日志照样写「使用邀请码赠送 X」，用户实际一分没拿到，
// 而这条赠送没有任何自动补发路径。
func creditInviteeQuota(userId int, inviterId int) {
	if inviterId == 0 || common.QuotaForInvitee <= 0 {
		return
	}
	if err := IncreaseUserQuota(userId, common.QuotaForInvitee, true); err != nil {
		common.SysError(fmt.Sprintf("failed to credit invitee %d with %d quota: %s", userId, common.QuotaForInvitee, err.Error()))
		return
	}
	RecordLog(userId, LogTypeSystem, fmt.Sprintf("使用邀请码赠送 %s", logger.LogQuota(common.QuotaForInvitee)))
}

func inviteUser(inviterId int) (err error) {
	if inviterId == 0 {
		return errors.New("id 为空！")
	}
	result := DB.Model(&User{}).Where("id = ?", inviterId).Updates(map[string]interface{}{
		"aff_count": gorm.Expr("aff_count + ?", 1),
		"aff_quota": gorm.Expr("aff_quota + ?", common.QuotaForInviter),
		// 列名来自 User 的 gorm tag：aff_history_quota 的 column 是 aff_history。
		"aff_history": gorm.Expr("aff_history + ?", common.QuotaForInviter),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("inviter %d not found", inviterId)
	}
	return nil
}

func (user *User) TransferAffQuotaToQuota(quota int) error {
	// 检查quota是否小于最小额度
	if float64(quota) < common.QuotaPerUnit {
		return fmt.Errorf("转移额度最小为%s！", logger.LogQuota(int(common.QuotaPerUnit)))
	}

	// 开始数据库事务
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer tx.Rollback() // 确保在函数退出时事务能回滚

	// 加锁查询用户以确保数据一致性
	err := forUpdate(tx).First(&user, user.Id).Error
	if err != nil {
		return err
	}

	// 再次检查用户的AffQuota是否足够
	if user.AffQuota < quota {
		return errors.New("邀请额度不足！")
	}

	// 更新用户额度。相对更新在 SQL 层完成增减并携带 sufficiency guard：与
	// 加锁查询之间的窗口内其他扣减不会把 aff_quota 打成负数——guard 不满足
	// 时语句影响 0 行，按余额不足处理。
	result := tx.Model(user).Where("aff_quota >= ?", quota).Updates(map[string]interface{}{
		"aff_quota": gorm.Expr("aff_quota - ?", quota),
		"quota":     gorm.Expr("quota + ?", quota),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("邀请额度不足！")
	}

	// 提交事务
	if err := tx.Commit().Error; err != nil {
		return err
	}
	// 事务里直接写 quota 列，不经过 IncreaseUserQuota 的缓存增量。不失效
	// 缓存时，转移成功后最长一个 TTL（默认 60s）内 GetUserQuota 仍读旧余额，
	// 请求会被判"额度不足"，而读库的接口已经显示新余额。
	InvalidateUserQuotaAfterRecharge(user.Id)
	return nil
}

func (user *User) Insert(inviterId int) error {
	var err error
	if user.Password != "" {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}
	user.Quota = common.QuotaForNewUser
	//user.SetAccessToken(common.GetUUID())
	user.AffCode = common.GetRandomString(4)

	// 初始化用户设置，包括默认的边栏配置
	if user.Setting == "" {
		defaultSetting := dto.UserSetting{}
		// 这里暂时不设置SidebarModules，因为需要在用户创建后根据角色设置
		user.SetSetting(defaultSetting)
	}

	result := DB.Create(user)
	if result.Error != nil {
		return result.Error
	}

	// 用户创建成功后，根据角色初始化边栏配置
	// 需要重新获取用户以确保有正确的ID和Role
	var createdUser User
	if err := DB.Where("username = ?", user.Username).First(&createdUser).Error; err == nil {
		// 生成基于角色的默认边栏配置
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser)))
	}
	if inviterId != 0 {
		creditInviteeQuota(user.Id, inviterId)
		if common.QuotaForInviter > 0 {
			//_ = IncreaseUserQuota(inviterId, common.QuotaForInviter)
			RecordLog(inviterId, LogTypeSystem, fmt.Sprintf("邀请用户赠送 %s", logger.LogQuota(common.QuotaForInviter)))
			if err := inviteUser(inviterId); err != nil {
				common.SysLog(fmt.Sprintf("failed to credit inviter %d: %s", inviterId, err.Error()))
			}
			RecordInvitationRegisterReward(inviterId, user.Id, common.QuotaForInviter)
		}
	}
	return nil
}

// InsertWithTx inserts a new user within an existing transaction.
// This is used for OAuth registration where user creation and binding need to be atomic.
// Post-creation tasks (sidebar config, logs, inviter rewards) are handled after the transaction commits.
func (user *User) InsertWithTx(tx *gorm.DB, inviterId int) error {
	var err error
	if user.Password != "" {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}
	user.Quota = common.QuotaForNewUser
	user.AffCode = common.GetRandomString(4)

	// 初始化用户设置
	if user.Setting == "" {
		defaultSetting := dto.UserSetting{}
		user.SetSetting(defaultSetting)
	}

	result := tx.Create(user)
	if result.Error != nil {
		return result.Error
	}

	return nil
}

// FinalizeOAuthUserCreation performs post-transaction tasks for OAuth user creation.
// This should be called after the transaction commits successfully.
func (user *User) FinalizeOAuthUserCreation(inviterId int) {
	// 用户创建成功后，根据角色初始化边栏配置
	var createdUser User
	if err := DB.Where("id = ?", user.Id).First(&createdUser).Error; err == nil {
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser)))
	}
	if inviterId != 0 {
		creditInviteeQuota(user.Id, inviterId)
		if common.QuotaForInviter > 0 {
			RecordLog(inviterId, LogTypeSystem, fmt.Sprintf("邀请用户赠送 %s", logger.LogQuota(common.QuotaForInviter)))
			if err := inviteUser(inviterId); err != nil {
				common.SysLog(fmt.Sprintf("failed to credit inviter %d: %s", inviterId, err.Error()))
			}
			RecordInvitationRegisterReward(inviterId, user.Id, common.QuotaForInviter)
		}
	}
}

// billingColumns are the columns the settlement and affiliate paths maintain
// with SQL-level relative updates (quota = quota - ?). A caller's stale User
// snapshot must never write them back wholesale: within the window between
// the snapshot read and the write, a concurrent settle would have the
// relative decrement silently reverted (and the cache refreshed with the
// reverted value). User.Update omits them; these columns only change through
// IncreaseUserQuota / DecreaseUserQuota / DeltaUpdateUserQuota and friends.
var billingColumns = []string{
	"Quota", "UsedQuota", "RequestCount", "AffQuota", "AffCount", "AffHistoryQuota",
}

// userUpdateOmittedColumns 是 Update 整对象回写时必须跳过的全部列。SessionEpoch
// 由密码变更用 SQL 相对更新递增：若允许快照回写，并发改密码期间读到的旧快照
// 会把已递增的世代写回去，等于把刚吊销的会话重新放行。
//
// Password 同理必须跳过，但理由不同：Update 的入参是调用方自己的快照，常见
// 路径是「管理员读到用户（含哈希）→ 用户重置密码 → 管理员保存资料」，此时
// 快照里的旧哈希会被整对象回写，而这条路径不递增世代——旧密码重新可登录。
// 改密码只走 updatePassword=true 分支里的显式单列写入。
//
// Status 与 Role 是管理员裁决，Update 的调用方（资料编辑、OAuth 登录同步）
// 手里是若干秒前的快照：整对象回写会把并发发生的禁用或角色调整悄悄回滚。
// 这两列只走 UpdateUserStatus / UpdateUserRole 的目标写入。
var userUpdateOmittedColumns = append(append([]string{}, billingColumns...), "SessionEpoch", "Password", "Status", "Role")

// updateUserColumnAndRefresh 以单列写入修改用户的一个受控字段，与 Update 一样
// 在事务内推进 schema 版本后整行回读刷新缓存。
func updateUserColumnAndRefresh(userId int, column string, value any) error {
	if userId == 0 {
		return errors.New("user id is empty")
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&User{}).Where("id = ?", userId).UpdateColumn(column, value).Error; err != nil {
			return err
		}
		return bumpUserSchemaVersionTx(tx, userId)
	}); err != nil {
		return err
	}
	var row User
	if err := DB.First(&row, userId).Error; err != nil {
		return err
	}
	return updateUserCache(row)
}

// UpdateUserStatus 是用户启用/禁用的唯一写入路径：不允许整对象快照改写该列。
func UpdateUserStatus(userId int, status int) error {
	return updateUserColumnAndRefresh(userId, "status", status)
}

// UpdateUserRole 是用户角色的唯一写入路径：不允许整对象快照改写该列。
func UpdateUserRole(userId int, role int) error {
	return updateUserColumnAndRefresh(userId, "role", role)
}

// bumpUserSessionEpoch 递增用户的会话世代，使该用户此前签发的会话全部失效。
// 用 SQL 相对更新而不是读写快照：并发改密码时两次递增都必须生效。
// BumpUserSessionEpoch 递增会话世代，吊销该用户已签发的全部会话。改密/重置
// 走 bumpUserSessionEpoch（内部路径），安全相关的解绑类操作走这条公开入口。
func BumpUserSessionEpoch(userId int) error {
	return bumpUserSessionEpoch(userId)
}

func bumpUserSessionEpoch(userId int) error {
	if err := bumpUserSessionEpochTx(DB, userId); err != nil {
		return err
	}
	if !common.RedisEnabled {
		return nil
	}
	// 吊销类入口没有随后的整对象回写；缓存里的世代与版本号必须在事务提交后
	// 单独提升，否则回填会拿提交前的旧行把已吊销的会话写回缓存。
	var row User
	if err := DB.Select("session_epoch", "schema_version").First(&row, userId).Error; err != nil {
		return err
	}
	if _, err := common.RedisHSetFieldIfGreater(getUserCacheKey(userId), "SessionEpoch", row.SessionEpoch, time.Duration(common.RedisKeyCacheSeconds())*time.Second); err != nil {
		return err
	}
	return raiseUserCacheSchemaVersionIfPresent(userId, row.SchemaVersion)
}

// bumpUserSessionEpochTx 是 bumpUserSessionEpoch 的事务内版本。改密码与递增
// 世代必须同一事务：密码先提交、世代后失败时，新密码已生效而旧会话仍能通过
// 鉴权，受害者改密码无法把盗号者赶下线。
func bumpUserSessionEpochTx(tx *gorm.DB, userId int) error {
	if userId <= 0 {
		return nil
	}
	return tx.Model(&User{}).Where("id = ?", userId).
		Updates(map[string]interface{}{
			"session_epoch":  gorm.Expr("session_epoch + 1"),
			"schema_version": gorm.Expr("schema_version + 1"),
		}).Error
}

// bumpUserSchemaVersionTx 在权威变更的同一事务里递增缓存版本号，缓存回填据此
// 识别过期快照。放在事务内是必须的：与数据变更分两次提交时，两次提交之间读库
// 的回填看到的仍是旧版本号，却可能读到还没提交的旧数据，随后被整体重建。
//
// 只负责提升缓存里的版本号：哈希不存在时什么都不写，由下次读库回填按数据库
// 版本建立。步骤顺序也不能反——若先写版本号再写字段，读者会看到「新版本 +
// 旧内容」，回填反而会被版本号挡住，旧内容一直留到 TTL 结束。
func bumpUserSchemaVersionTx(tx *gorm.DB, userId int) error {
	if userId <= 0 {
		return nil
	}
	return tx.Model(&User{}).Where("id = ?", userId).
		UpdateColumn("schema_version", gorm.Expr("schema_version + 1")).Error
}

// raiseUserCacheSchemaVersionIfPresent 把缓存哈希里的版本号提升到新值，
// 哈希不存在时不创建它。数据行已读回、但要改的字段这次没变（权威写入不会
// 重写该字段）时，用它让缓存里的旧值失效。
func raiseUserCacheSchemaVersionIfPresent(userId int, schemaVersion int64) error {
	if !common.RedisEnabled {
		return nil
	}
	ttl := time.Duration(common.RedisKeyCacheSeconds()) * time.Second
	_, err := common.RedisHSetFieldIfGreater(getUserCacheKey(userId), "SchemaVersion", schemaVersion, ttl)
	return err
}

func (user *User) Update(updatePassword bool) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}
	var err error
	if updatePassword {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}
	newUser := *user
	// First 的错误不能丢弃：软删除行返回 not found，Updates 会命中 0 行且
	// 不报错，随后 updateUserCache 仍会把调用方快照（例如 ManageUser 的
	// enable）写进 Redis，让已删除用户在缓存 TTL 内重新通过鉴权。
	if err = DB.First(user, user.Id).Error; err != nil {
		return err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit(userUpdateOmittedColumns...).Model(user).Updates(newUser).Error; err != nil {
			return err
		}
		if updatePassword {
			// Password 在 Omit 列表里，必须在这里显式落库；与世代递增同事务，
			// 避免「新密码已生效、旧会话仍有效」的中间态。
			if err := tx.Model(user).UpdateColumn("password", newUser.Password).Error; err != nil {
				return err
			}
			if err := bumpUserSessionEpochTx(tx, user.Id); err != nil {
				return err
			}
		}
		return bumpUserSchemaVersionTx(tx, user.Id)
	})
	if err != nil {
		return err
	}
	// 缓存版本号（数据库事务里）与缓存内容（下一行整对象回写）必须按这个顺序：
	// 版本号先提升，整对象回写才能绕过回填的「严格更大」判定；反过来先写内容
	// 再升版本，两个版本相同，回填会拒绝建立缓存。
	if err = DB.First(user, user.Id).Error; err != nil {
		return err
	}

	// Update cache
	return updateUserCache(*user)
}

func (user *User) Edit(updatePassword bool) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}
	var err error
	if updatePassword {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}

	newUser := *user
	updates := map[string]interface{}{
		"username":     newUser.Username,
		"display_name": newUser.DisplayName,
		"group":        newUser.Group,
		"remark":       newUser.Remark,
	}
	if updatePassword {
		updates["password"] = newUser.Password
	}

	if err = DB.First(user, user.Id).Error; err != nil {
		return err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(user).Updates(updates).Error; err != nil {
			return err
		}
		if updatePassword {
			if err := bumpUserSessionEpochTx(tx, user.Id); err != nil {
				return err
			}
		}
		return bumpUserSchemaVersionTx(tx, user.Id)
	})
	if err != nil {
		return err
	}
	if err = DB.First(user, user.Id).Error; err != nil {
		return err
	}
	// 同上：版本号先于整对象回写提升。

	// Update cache
	return updateUserCache(*user)
}

func (user *User) ClearBinding(bindingType string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}

	bindingColumnMap := map[string]string{
		"email":    "email",
		"github":   "github_id",
		"discord":  "discord_id",
		"oidc":     "oidc_id",
		"wechat":   "wechat_id",
		"telegram": "telegram_id",
		"linuxdo":  "linux_do_id",
	}

	column, ok := bindingColumnMap[bindingType]
	if !ok {
		return errors.New("invalid binding type")
	}

	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&User{}).Where("id = ?", user.Id).Update(column, "").Error; err != nil {
			return err
		}
		return bumpUserSchemaVersionTx(tx, user.Id)
	}); err != nil {
		return err
	}

	if err := DB.Where("id = ?", user.Id).First(user).Error; err != nil {
		return err
	}

	// ClearBinding 不经过 Update/Edit，事务里已提升版本号；这里再把缓存里的
	// 版本号提高，让随后的整对象回写绕过回填判定。
	if err := raiseUserCacheSchemaVersionIfPresent(user.Id, user.SchemaVersion); err != nil {
		return err
	}
	return updateUserCache(*user)
}

func (user *User) Delete() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	if err := DB.Delete(user).Error; err != nil {
		return err
	}

	// 清除缓存
	return invalidateUserCache(user.Id)
}

func (user *User) HardDelete() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	err := DB.Unscoped().Delete(user).Error
	return err
}

// ValidateAndFill check password & user status
func (user *User) ValidateAndFill() (err error) {
	// When querying with struct, GORM will only query with non-zero fields,
	// that means if your field's value is 0, '', false or other zero values,
	// it won't be used to build query conditions
	password := user.Password
	username := strings.TrimSpace(user.Username)
	if username == "" || password == "" {
		return ErrUserEmptyCredentials
	}
	// find by username or email
	err = DB.Where("username = ? OR email = ?", username, username).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 「用户不存在」与「密码错误」必须付出相同代价：只差一次
			// bcrypt 比较的响应时间足以让匿名调用方枚举有效账号。用固定
			// 伪哈希走一次真实的 bcrypt 比较，不把密码或用户是否存在写进
			// 分支耗时；生成器只在首次调用时执行。
			common.ValidatePasswordAndHash(password, dummyPasswordHash())
			return ErrInvalidCredentials
		}
		return fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	okay := common.ValidatePasswordAndHash(password, user.Password)
	if !okay || user.Status != common.UserStatusEnabled {
		return ErrInvalidCredentials
	}
	return nil
}

// dummyPasswordHash 返回一份固定的 bcrypt 伪哈希，供「用户不存在」分支
// 走一次与密码错误分支代价相同的比较。内容是一个随机盐加空口令的哈希，
// 只用于耗时均衡，绝不代表任何真实凭据、也绝不参与放行判定。sync.Once
// 保证只生成一次，进程内后续调用直接复用。
var (
	dummyPasswordHashOnce  sync.Once
	dummyPasswordHashValue string
)

func dummyPasswordHash() string {
	dummyPasswordHashOnce.Do(func() {
		hash, err := bcrypt.GenerateFromPassword([]byte(""), bcrypt.DefaultCost)
		if err != nil {
			// 生成失败时回退到一个固定的合法 bcrypt 哈希串（cost 与生产
			// 一致），保证比较路径仍然存在、耗时均衡不被跳过。
			dummyPasswordHashValue = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
			return
		}
		dummyPasswordHashValue = string(hash)
	})
	return dummyPasswordHashValue
}

// FillUserById 按 id 回填用户基本字段。密码哈希不在回填范围内：调用方只需要
// 身份与状态字段，而带着密码哈希的快照一旦被 Save/Update 这类整对象写入
// 回写，就会把用户刚改过的新密码覆盖成旧哈希。需要密码哈希的少量路径应显式
// 查询 password 列。
func (user *User) FillUserById() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	return DB.Omit("password").Where(User{Id: user.Id}).First(user).Error
}

func (user *User) FillUserByEmail() error {
	if user.Email == "" {
		return errors.New("email 为空！")
	}
	DB.Where(User{Email: user.Email}).First(user)
	return nil
}

func (user *User) FillUserByGitHubId() error {
	if user.GitHubId == "" {
		return errors.New("GitHub id 为空！")
	}
	DB.Where(User{GitHubId: user.GitHubId}).First(user)
	return nil
}

// UpdateGitHubId updates the user's GitHub ID (used for migration from login to numeric ID)
func (user *User) UpdateGitHubId(newGitHubId string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}
	return DB.Model(user).Update("github_id", newGitHubId).Error
}

func (user *User) FillUserByDiscordId() error {
	if user.DiscordId == "" {
		return errors.New("discord id 为空！")
	}
	DB.Where(User{DiscordId: user.DiscordId}).First(user)
	return nil
}

func (user *User) FillUserByOidcId() error {
	if user.OidcId == "" {
		return errors.New("oidc id 为空！")
	}
	DB.Where(User{OidcId: user.OidcId}).First(user)
	return nil
}

func (user *User) FillUserByWeChatId() error {
	if user.WeChatId == "" {
		return errors.New("WeChat id 为空！")
	}
	DB.Where(User{WeChatId: user.WeChatId}).First(user)
	return nil
}

func (user *User) FillUserByTelegramId() error {
	if user.TelegramId == "" {
		return errors.New("Telegram id 为空！")
	}
	err := DB.Where(User{TelegramId: user.TelegramId}).First(user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.New("该 Telegram 账户未绑定")
	}
	return nil
}

// identityInUse 报告身份列是否已被占用。身份检查刻意包含软删行
// （Unscoped，见 IsEmailAlreadyTaken 等调用点），所以它必须只回答"有没有"，
// 而不是精确比对行数：原实现写成 `Find(&User{}).RowsAffected == 1`，一旦目的
// 地从结构体换成切片（真实匹配 2 行就报 2），判定会立刻从"已占用"翻转为
// "空闲"，把重复身份当成可用身份放行。这里改成计数的 `> 0`，语义就是
// "是否被占用"，不再依赖 RowsAffected 的计数行为。
//
// 计数失败时判为已占用，与 IsLinuxDOIdAlreadyTaken 的既有写法一致
// （`First` 返回非 NotFound 错误即视为已占用），不是这里新引入的约定。
func identityInUse(query *gorm.DB) bool {
	var count int64
	if err := query.Model(&User{}).Count(&count).Error; err != nil {
		// 统计失败时保守判定为已占用：身份检查是安全边界，宁可拒绝注册也不能
		// 在数据库异常时把已占用身份放行。
		return true
	}
	return count > 0
}

func IsEmailAlreadyTaken(email string) bool {
	return identityInUse(DB.Unscoped().Where("email = ?", email))
}

// IsEmailTakenByOther 报告邮箱是否已被除 excludeUserId 之外的账户占用。
// 绑定邮箱时必须排除调用者自己那一行：账户已经持有该地址时（例如 OAuth 登录
// 同步写入后再走一次绑定确认），IsEmailAlreadyTaken 会把自己算成占用者，
// 把幂等的重复绑定判成冲突。
func IsEmailTakenByOther(email string, excludeUserId int) bool {
	return identityInUse(DB.Unscoped().Where("email = ? AND id <> ?", email, excludeUserId))
}

func IsWeChatIdAlreadyTaken(wechatId string) bool {
	return identityInUse(DB.Unscoped().Where("wechat_id = ?", wechatId))
}

func IsGitHubIdAlreadyTaken(githubId string) bool {
	return identityInUse(DB.Unscoped().Where("github_id = ?", githubId))
}

func IsDiscordIdAlreadyTaken(discordId string) bool {
	return identityInUse(DB.Unscoped().Where("discord_id = ?", discordId))
}

func IsOidcIdAlreadyTaken(oidcId string) bool {
	//与其他身份检查一致用 Unscoped：软删除行保留墓碑身份，硬删是唯一
	//释放路径。用 scoped查询会让已注销账户的 OIDC ID被他人重新注册。
	return identityInUse(DB.Unscoped().Where("oidc_id = ?", oidcId))
}

func IsTelegramIdAlreadyTaken(telegramId string) bool {
	return identityInUse(DB.Unscoped().Where("telegram_id = ?", telegramId))
}

// ResetUserPasswordByEmail 重写某个邮箱对应账户的密码。email 非唯一索引，
// 按 email 直接 UPDATE 会改写所有匹配行，而调用方会把新生成的明文密码返回
// 给请求者，共享地址即跨账户接管。绑定与注册侧的复查只保证新数据不产生重复，
// 历史重复行仍可能存在，因此这里必须 fail-closed：匹配到非墓碑行不等于 1
// 时拒绝，而不是挑一行或全改。
func ResetUserPasswordByEmail(email string, password string) error {
	email = strings.TrimSpace(email)
	if email == "" || password == "" {
		return errors.New("邮箱地址或密码为空！")
	}
	// 默认作用域已排除墓碑行：已注销账户的邮箱不应挡住在用账户的重置。
	var users []User
	if err := DB.Where("email = ?", email).Limit(2).Find(&users).Error; err != nil {
		return err
	}
	if len(users) == 0 {
		return errors.New("该邮箱未关联可用账户，无法重置密码")
	}
	if len(users) > 1 {
		return errors.New("该邮箱关联了多个账户，出于安全考虑拒绝重置密码")
	}
	hashedPassword, err := common.Password2Hash(password)
	if err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&User{}).Where("id = ?", users[0].Id).Update("password", hashedPassword).Error; err != nil {
			return err
		}
		return bumpUserSessionEpochTx(tx, users[0].Id)
	}); err != nil {
		return err
	}
	// 重置密码后必须同步缓存里的世代，否则缓存 TTL 内旧的世代仍会放行
	// 已吊销的会话。
	var updated User
	if err := DB.First(&updated, users[0].Id).Error; err != nil {
		return err
	}
	if err := raiseUserCacheSchemaVersionIfPresent(updated.Id, updated.SchemaVersion); err != nil {
		return err
	}
	return updateUserCache(updated)
}

func IsAdmin(userId int) bool {
	if userId == 0 {
		return false
	}
	var user User
	err := DB.Where("id = ?", userId).Select("role").Find(&user).Error
	if err != nil {
		common.SysLog("no such user " + err.Error())
		return false
	}
	return user.Role >= common.RoleAdminUser
}

//// IsUserEnabled checks user status from Redis first, falls back to DB if needed
//func IsUserEnabled(id int, fromDB bool) (status bool, err error) {
//	defer func() {
//		// Update Redis cache asynchronously on successful DB read
//		if shouldUpdateRedis(fromDB, err) {
//			gopool.Go(func() {
//				if err := updateUserStatusCache(id, status); err != nil {
//					common.SysError("failed to update user status cache: " + err.Error())
//				}
//			})
//		}
//	}()
//	if !fromDB && common.RedisEnabled {
//		// Try Redis first
//		status, err := getUserStatusCache(id)
//		if err == nil {
//			return status == common.UserStatusEnabled, nil
//		}
//		// Don't return error - fall through to DB
//	}
//	fromDB = true
//	var user User
//	err = DB.Where("id = ?", id).Select("status").Find(&user).Error
//	if err != nil {
//		return false, err
//	}
//
//	return user.Status == common.UserStatusEnabled, nil
//}

func ValidateAccessToken(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	token = strings.Replace(token, "Bearer ", "", 1)
	user := &User{}
	err := DB.Where("access_token = ?", token).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	return user, nil
}

// GetUserQuota gets quota from Redis first, falls back to DB if needed
func GetUserQuota(id int, fromDB bool) (quota int, err error) {
	var cacheGeneration int64
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			generation := cacheGeneration
			gopool.Go(func() {
				if err := updateUserQuotaCacheAtGeneration(id, quota, generation); err != nil {
					common.SysLog("failed to update user quota cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		quota, err := getUserQuotaCache(id)
		if err == nil {
			return quota, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	// 世代必须在读库之前捕获：读库之后、写入之前若发生失效（充值/兑换
	// DEL 整条哈希），旧快照不允许把陈旧额度重建回缓存。
	cacheGeneration = userCacheGeneration(id)
	err = DB.Model(&User{}).Where("id = ?", id).Select("quota").Find(&quota).Error
	if err != nil {
		return 0, err
	}
	// 批量模式下待落盘增量只存在于内存队列，DB 值不等于逻辑余额；回源结果
	// 必须叠加它，否则准入判定会低估余额（退款后误拒）。极小窗口：flush
	// 刚取走增量但事务未提交时，读到的历史值不含该增量（保守方向）。
	return quota + pendingUserQuotaDelta(id), nil
}

func GetUserUsedQuota(id int) (quota int, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("used_quota").Find(&quota).Error
	return quota, err
}

func GetUserEmail(id int) (email string, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("email").Find(&email).Error
	return email, err
}

// GetUserGroup gets group from Redis first, falls back to DB if needed
func GetUserGroup(id int, fromDB bool) (group string, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserGroupCache(id, group); err != nil {
					common.SysLog("failed to update user group cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		group, err := getUserGroupCache(id)
		if err == nil {
			return group, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select(commonGroupCol).Find(&group).Error
	if err != nil {
		return "", err
	}

	return group, nil
}

// GetUserSetting gets setting from Redis first, falls back to DB if needed
func GetUserSetting(id int, fromDB bool) (settingMap dto.UserSetting, err error) {
	var setting string
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserSettingCache(id, setting); err != nil {
					common.SysLog("failed to update user setting cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		setting, err := getUserSettingCache(id)
		if err == nil {
			return setting, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	// can be nil setting
	var safeSetting sql.NullString
	err = DB.Model(&User{}).Where("id = ?", id).Select("setting").Find(&safeSetting).Error
	if err != nil {
		return settingMap, err
	}
	if safeSetting.Valid {
		setting = safeSetting.String
	} else {
		setting = ""
	}
	userBase := &UserBase{
		Setting: setting,
	}
	return userBase.GetSetting(), nil
}

func IncreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if !db && common.BatchUpdateEnabled {
		// 批量模式：数据库写入延迟到 flush，缓存必须立即反映增量。
		cacheAdjustUserQuotaAsync(id, quota)
		addNewRecord(BatchUpdateTypeUserQuota, id, quota)
		return nil
	}
	// 先写库、成功后再动缓存：反过来时若写库失败，缓存会多出一笔永不落库
	// 的额度，用户据此继续消费，DB 余额可被扣成负数。
	if err := increaseUserQuota(id, quota); err != nil {
		return err
	}
	cacheAdjustUserQuotaAsync(id, quota)
	return nil
}

func increaseUserQuota(id int, quota int) (err error) {
	result := DB.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota + ?", quota))
	if result.Error != nil {
		return result.Error
	}
	// 命中 0行的两种语义：MySQL 默认不开 clientFoundRows，命中行但值未变
	// 也报0。所以只有回探确认目标行不存在才算丢账，否则正常返回。
	if result.RowsAffected == 0 && !quotaTargetExists(&User{}, id) {
		return fmt.Errorf("%w: user %d", ErrQuotaTargetMissing, id)
	}
	return nil
}

func DecreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if !db && common.BatchUpdateEnabled {
		cacheAdjustUserQuotaAsync(id, -quota)
		addNewRecord(BatchUpdateTypeUserQuota, id, -quota)
		return nil
	}
	// 同 IncreaseUserQuota：先写库，成功后再动缓存，避免写库失败时缓存被误扣、
	// 用户被误判为额度不足。
	if err := decreaseUserQuota(id, quota); err != nil {
		return err
	}
	cacheAdjustUserQuotaAsync(id, -quota)
	return nil
}

// cacheAdjustUserQuotaAsync 异步把额度增量写进用户缓存。仅在数据库写入成功后
// 调用（批量更新模式除外，其落库被延迟）。
func cacheAdjustUserQuotaAsync(id int, delta int) {
	if !common.RedisEnabled {
		return
	}
	gopool.Go(func() {
		if err := cacheIncrUserQuota(id, int64(delta)); err != nil {
			common.SysLog("failed to adjust user quota cache: " + err.Error())
		}
	})
}

func decreaseUserQuota(id int, quota int) (err error) {
	result := DB.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota - ?", quota))
	if result.Error != nil {
		return result.Error
	}
	// 同increaseUserQuota ：0行且回探不存在才判丢账。
	if result.RowsAffected == 0 && !quotaTargetExists(&User{}, id) {
		return fmt.Errorf("%w: user %d", ErrQuotaTargetMissing, id)
	}
	return nil
}

// ErrUserQuotaInsufficient 表示带守卫的额度扣减因余额不足被拒绝。
var ErrUserQuotaInsufficient = errors.New("user quota is insufficient")

// DecreaseUserQuotaGuarded 在 SQL 层带余额守卫地扣减用户额度：只有余额足以
// 覆盖本次扣减时语句才生效，否则返回 ErrUserQuotaInsufficient 且不改动余额。
//
// 预扣费此前是"读余额 → Go 里比较 → 相对扣减"三步，并发请求都能通过准入
// 检查，随后各自扣减，把余额扣成负数。守卫让准入判定与扣减在同一条语句里
// 完成，与 TransferAffQuotaToQuota 的既有写法一致。
func DecreaseUserQuotaGuarded(id int, quota int) error {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if quota == 0 {
		return nil
	}
	// 批量模式下该用户的额度增量还在内存队列里，而守卫直查 DB：退款后立即
	// 重试会被按旧 DB 值误拒（伪 403），在途扣减则会让守卫按虚高余额放行
	// （flush 后余额为负）。扣减前先把该用户的待落盘增量写库；失败时放回
	// 队列并返回错误，绝不按陈旧 DB 值继续判定。
	if err := flushUserQuotaDelta(id); err != nil {
		return err
	}
	result := DB.Model(&User{}).
		Where("id = ? AND quota >= ?", id, quota).
		Update("quota", gorm.Expr("quota - ?", quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrUserQuotaInsufficient
	}
	if common.RedisEnabled {
		gopool.Go(func() {
			if err := cacheDecrUserQuota(id, int64(quota)); err != nil {
				common.SysLog("failed to decrease user quota cache: " + err.Error())
			}
		})
	}
	return nil
}

func DeltaUpdateUserQuota(id int, delta int) (err error) {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return IncreaseUserQuota(id, delta, false)
	} else {
		return DecreaseUserQuota(id, -delta, false)
	}
}

//func GetRootUserEmail() (email string) {
//	DB.Model(&User{}).Where("role = ?", common.RoleRootUser).Select("email").Find(&email)
//	return email
//}

func GetRootUser() (user *User) {
	DB.Where("role = ?", common.RoleRootUser).First(&user)
	return user
}

func UpdateUserLastLoginAt(id int) {
	if err := DB.Model(&User{}).Where("id = ?", id).Update("last_login_at", common.GetTimestamp()).Error; err != nil {
		common.SysLog("failed to update user last_login_at: " + err.Error())
	}
}

// UpdateUserUsedQuota 只累加用户的已用额度，不动请求计数。用于任务退款/
// 差额下调的统计回退：回退不是一次新请求，累加请求数的通用入口会造出
// 幽灵计数。
func UpdateUserUsedQuota(id int, quota int) error {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		return nil
	}
	return updateUserUsedQuotaAndRequestCount(id, quota, 0)
}

// UpdateUserUsedQuotaAndRequestCount 累加用户的已用额度与请求数。
// 增量更新没有可回放的来源，写入失败必须返回给调用方，才能写进消费日志
// 并定位到具体请求；只在服务端打一行日志时无法对账。
func UpdateUserUsedQuotaAndRequestCount(id int, quota int) error {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		addNewRecord(BatchUpdateTypeRequestCount, id, 1)
		return nil
	}
	return updateUserUsedQuotaAndRequestCount(id, quota, 1)
}

func updateUserUsedQuotaAndRequestCount(id int, quota int, count int) error {
	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"request_count": gorm.Expr("request_count + ?", count),
		},
	).Error
	if err != nil {
		common.SysLog(fmt.Sprintf("failed to update user used quota and request count: userId=%d, delta_quota=%d, delta_count=%d, error=%v", id, quota, count, err))
		return err
	}
	return nil
}

// GetUsernameById gets username from Redis first, falls back to DB if needed
func GetUsernameById(id int, fromDB bool) (username string, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserNameCache(id, username); err != nil {
					common.SysLog("failed to update user name cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		username, err := getUserNameCache(id)
		if err == nil {
			return username, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select("username").Find(&username).Error
	if err != nil {
		return "", err
	}

	return username, nil
}

func IsLinuxDOIdAlreadyTaken(linuxDOId string) bool {
	var user User
	err := DB.Unscoped().Where("linux_do_id = ?", linuxDOId).First(&user).Error
	return !errors.Is(err, gorm.ErrRecordNotFound)
}

func (user *User) FillUserByLinuxDOId() error {
	if user.LinuxDOId == "" {
		return errors.New("linux do id is empty")
	}
	err := DB.Where("linux_do_id = ?", user.LinuxDOId).First(user).Error
	return err
}

func RootUserExists() bool {
	var user User
	err := DB.Where("role = ?", common.RoleRootUser).First(&user).Error
	if err != nil {
		return false
	}
	return true
}
