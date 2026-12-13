package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/go-redis/redis/v8"
	"github.com/samber/hot"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Subscription duration units
const (
	SubscriptionDurationYear   = "year"
	SubscriptionDurationMonth  = "month"
	SubscriptionDurationDay    = "day"
	SubscriptionDurationHour   = "hour"
	SubscriptionDurationCustom = "custom"
)

// Subscription quota reset period
const (
	SubscriptionResetNever   = "never"
	SubscriptionResetDaily   = "daily"
	SubscriptionResetWeekly  = "weekly"
	SubscriptionResetMonthly = "monthly"
	SubscriptionResetCustom  = "custom"
)

var (
	ErrSubscriptionOrderNotFound      = errors.New("subscription order not found")
	ErrSubscriptionOrderStatusInvalid = errors.New("subscription order status invalid")
	// ErrNoActiveSubscription 表示用户当前没有任何可用订阅。调用方必须用
	// errors.Is 区分“确实没有订阅”和真正的数据库错误：把查询失败也当成
	// “无订阅”会让有订阅的用户被静默改走钱包，或误报额度不足。
	ErrNoActiveSubscription = errors.New("no active subscription")
	// ErrSubscriptionQuotaInsufficient 表示有活跃订阅但剩余可用额度不足。
	ErrSubscriptionQuotaInsufficient = errors.New("subscription quota insufficient")
)

const (
	subscriptionPlanCacheNamespace     = "new-api:subscription_plan:v1"
	subscriptionPlanInfoCacheNamespace = "new-api:subscription_plan_info:v1"
)

var (
	subscriptionPlanCacheOnce     sync.Once
	subscriptionPlanInfoCacheOnce sync.Once

	subscriptionPlanCache     *cachex.HybridCache[SubscriptionPlan]
	subscriptionPlanInfoCache *cachex.HybridCache[SubscriptionPlanInfo]
)

func subscriptionPlanCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_TTL", 300)
	if ttlSeconds <= 0 {
		ttlSeconds = 300
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanInfoCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_TTL", 120)
	if ttlSeconds <= 0 {
		ttlSeconds = 120
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_CAP", 5000)
	if capacity <= 0 {
		capacity = 5000
	}
	return capacity
}

func subscriptionPlanInfoCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_CAP", 10000)
	if capacity <= 0 {
		capacity = 10000
	}
	return capacity
}

func getSubscriptionPlanCache() *cachex.HybridCache[SubscriptionPlan] {
	subscriptionPlanCacheOnce.Do(func() {
		ttl := subscriptionPlanCacheTTL()
		subscriptionPlanCache = cachex.NewHybridCache[SubscriptionPlan](cachex.HybridCacheConfig[SubscriptionPlan]{
			Namespace: cachex.Namespace(subscriptionPlanCacheNamespace),
			RedisFunc: func() *redis.Client {
				if !common.RedisEnabled {
					return nil
				}
				return common.RDB
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlan]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlan] {
				return hot.NewHotCache[string, SubscriptionPlan](hot.LRU, subscriptionPlanCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanCache
}

func getSubscriptionPlanInfoCache() *cachex.HybridCache[SubscriptionPlanInfo] {
	subscriptionPlanInfoCacheOnce.Do(func() {
		ttl := subscriptionPlanInfoCacheTTL()
		subscriptionPlanInfoCache = cachex.NewHybridCache[SubscriptionPlanInfo](cachex.HybridCacheConfig[SubscriptionPlanInfo]{
			Namespace: cachex.Namespace(subscriptionPlanInfoCacheNamespace),
			RedisFunc: func() *redis.Client {
				if !common.RedisEnabled {
					return nil
				}
				return common.RDB
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlanInfo]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlanInfo] {
				return hot.NewHotCache[string, SubscriptionPlanInfo](hot.LRU, subscriptionPlanInfoCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanInfoCache
}

func subscriptionPlanCacheKey(id int) string {
	if id <= 0 {
		return ""
	}
	return strconv.Itoa(id)
}

// subscriptionPlanCacheVersionRedisKey 是跨实例失效版本：失效时 INCR，读侧
// 把版本拼进键名。L1 是进程内缓存，失效只能清本进程；其它实例凭版本变化
// 让旧键自然 miss 并回源（L2 已被失效清掉），不再各自等待 TTL。
const subscriptionPlanCacheVersionRedisKey = "new-api:subscription_plan_cache_ver"

// subscriptionPlanCacheVersion 返回当前失效版本。Redis 未启用或读取失败
// 按 0 处理（退化为旧的纯 TTL 语义，单实例部署不受影响）。版本必须每次
// 读取时现取：消费方 L1 命中不经过 Redis，进程内缓存版本会让失效延迟。
// subscriptionPlanVersionCacheTTL 是版本号的进程内缓存时长：版本读取在
// 订阅扣费的每次预扣路径上（SubscriptionFunding.PreConsume），每次直查
// Redis 会多一次往返。1 秒的本地缓存把往返降到每实例每秒一次，跨实例
// 失效传播放宽到 ≤1 秒（旧实现是各实例等各自 TTL，最长 300 秒）。
const subscriptionPlanVersionCacheTTL = time.Second

var subscriptionPlanVersionCache struct {
	mu      sync.Mutex
	value   int64
	expires time.Time
}

func subscriptionPlanCacheVersion() int64 {
	if !common.RedisEnabled || common.RDB == nil {
		return 0
	}
	now := time.Now()
	subscriptionPlanVersionCache.mu.Lock()
	if now.Before(subscriptionPlanVersionCache.expires) {
		version := subscriptionPlanVersionCache.value
		subscriptionPlanVersionCache.mu.Unlock()
		return version
	}
	subscriptionPlanVersionCache.mu.Unlock()

	version, err := common.RDB.Get(context.Background(), subscriptionPlanCacheVersionRedisKey).Int64()
	if err != nil {
		return 0
	}
	subscriptionPlanVersionCache.mu.Lock()
	if version > subscriptionPlanVersionCache.value {
		subscriptionPlanVersionCache.value = version
	}
	subscriptionPlanVersionCache.expires = now.Add(subscriptionPlanVersionCacheTTL)
	subscriptionPlanVersionCache.mu.Unlock()
	return version
}

func bumpSubscriptionPlanCacheVersion() {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	// 本实例的失效必须立即生效：INCR 后直接覆盖本地缓存，不等秒级窗口。
	version, err := common.RDB.Incr(context.Background(), subscriptionPlanCacheVersionRedisKey).Result()
	if err != nil {
		common.SysLog("failed to bump subscription plan cache version: " + err.Error())
		// Redis 写失败时本实例仍必须失效：清掉两层缓存，宁可多一次回源，
		// 也不继续供应计划管理页刚改掉的旧计划。
		_ = getSubscriptionPlanInfoCache().Purge()
		_ = getSubscriptionPlanCache().Purge()
		return
	}
	// 版本只升不降：两个并发失效各自的 INCR 回执可能乱序到达，旧版本号
	// 覆盖新值会让本实例回头读取已弃用的版本键。
	subscriptionPlanVersionCache.mu.Lock()
	if version > subscriptionPlanVersionCache.value {
		subscriptionPlanVersionCache.value = version
	}
	subscriptionPlanVersionCache.expires = time.Now().Add(subscriptionPlanVersionCacheTTL)
	subscriptionPlanVersionCache.mu.Unlock()
}

func versionedSubscriptionPlanCacheKey(planId int) string {
	key := subscriptionPlanCacheKey(planId)
	if key == "" {
		return ""
	}
	if version := subscriptionPlanCacheVersion(); version > 0 {
		return key + ":v" + strconv.FormatInt(version, 10)
	}
	return key
}

func versionedSubscriptionPlanInfoCacheKey(userSubscriptionId int) string {
	key := fmt.Sprintf("sub:%d", userSubscriptionId)
	if version := subscriptionPlanCacheVersion(); version > 0 {
		return key + ":v" + strconv.FormatInt(version, 10)
	}
	return key
}

func InvalidateSubscriptionPlanCache(planId int) {
	if planId <= 0 {
		return
	}
	// 先推进版本再清本进程缓存：别的实例的 L1 旧键从此不再命中。
	bumpSubscriptionPlanCacheVersion()
	cache := getSubscriptionPlanCache()
	_, _ = cache.DeleteMany([]string{subscriptionPlanCacheKey(planId)})
	infoCache := getSubscriptionPlanInfoCache()
	_ = infoCache.Purge()
}

// Subscription plan
type SubscriptionPlan struct {
	Id int `json:"id"`

	Title    string `json:"title" gorm:"type:varchar(128);not null"`
	Subtitle string `json:"subtitle" gorm:"type:varchar(255);default:''"`

	// Display money amount (follow existing code style: float64 for money)
	PriceAmount float64 `json:"price_amount" gorm:"type:decimal(10,6);not null;default:0"`
	Currency    string  `json:"currency" gorm:"type:varchar(8);not null;default:'USD'"`

	DurationUnit  string `json:"duration_unit" gorm:"type:varchar(16);not null;default:'month'"`
	DurationValue int    `json:"duration_value" gorm:"type:int;not null;default:1"`
	CustomSeconds int64  `json:"custom_seconds" gorm:"type:bigint;not null;default:0"`

	Enabled   bool `json:"enabled" gorm:"default:true"`
	SortOrder int  `json:"sort_order" gorm:"type:int;default:0"`

	StripePriceId  string `json:"stripe_price_id" gorm:"type:varchar(128);default:''"`
	CreemProductId string `json:"creem_product_id" gorm:"type:varchar(128);default:''"`

	// Max purchases per user (0 = unlimited)
	MaxPurchasePerUser int `json:"max_purchase_per_user" gorm:"type:int;default:0"`

	// Upgrade user group after purchase (empty = no change)
	UpgradeGroup string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`

	// Total quota (amount in quota units, 0 = unlimited)
	TotalAmount int64 `json:"total_amount" gorm:"type:bigint;not null;default:0"`

	// Quota reset period for plan
	QuotaResetPeriod        string `json:"quota_reset_period" gorm:"type:varchar(16);default:'never'"`
	QuotaResetCustomSeconds int64  `json:"quota_reset_custom_seconds" gorm:"type:bigint;default:0"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (p *SubscriptionPlan) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	p.CreatedAt = now
	p.UpdatedAt = now
	return nil
}

func (p *SubscriptionPlan) BeforeUpdate(tx *gorm.DB) error {
	p.UpdatedAt = common.GetTimestamp()
	return nil
}

// Subscription order (payment -> webhook -> create UserSubscription)
type SubscriptionOrder struct {
	Id     int     `json:"id"`
	UserId int     `json:"user_id" gorm:"index"`
	PlanId int     `json:"plan_id" gorm:"index"`
	Money  float64 `json:"money"`

	// unique 自带唯一索引，不再叠加普通 index（重复声明会在三库上各多建一条
	// 冗余索引；PG 上 users.username 的同款写法已能观察到这两条索引并存）。
	TradeNo         string `json:"trade_no" gorm:"unique;type:varchar(255)"`
	PaymentMethod   string `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string `json:"payment_provider" gorm:"type:varchar(50);default:''"`
	Status          string `json:"status"`
	CreateTime      int64  `json:"create_time"`
	CompleteTime    int64  `json:"complete_time"`

	ProviderPayload string `json:"provider_payload" gorm:"type:text"`

	// 下单时冻结的套餐 JSON快照；履约只认快照，历史订单为空时按现行套餐。
	PlanSnapshot string `json:"plan_snapshot" gorm:"type:text;column:plan_snapshot"`
}

func (o *SubscriptionOrder) Insert() error {
	if o.CreateTime == 0 {
		o.CreateTime = common.GetTimestamp()
	}
	if o.PlanSnapshot == "" && o.PlanId > 0 {
		// 下单瞬间冻结套餐：管理员在支付回调前改套餐规格时，已支付金额
		// 对应的权益必须仍是用户下单时看到的那一份。加载失败让下单显式
		//失败，不带空快照继续。
		plan, err := GetSubscriptionPlanById(o.PlanId)
		if err != nil {
			return err
		}
		snapshot, err := common.Marshal(plan)
		if err != nil {
			return err
		}
		o.PlanSnapshot = string(snapshot)
	}
	return DB.Create(o).Error
}

// SubscriptionPlanSnapshot 返回订单创建时冻结的套餐。历史订单没有快照时
// 回退按 PlanId读现行套餐：升级前创建的在途订单不能因为缺字段而拒付。
func (o *SubscriptionOrder) SubscriptionPlanSnapshot() (*SubscriptionPlan, error) {
	if strings.TrimSpace(o.PlanSnapshot) != "" {
		var plan SubscriptionPlan
		if err := common.UnmarshalJsonStr(o.PlanSnapshot, &plan); err != nil {
			return nil, fmt.Errorf("parse subscription plan snapshot: %w", err)
		}
		if plan.Id != o.PlanId {
			return nil, fmt.Errorf("subscription plan snapshot id mismatch: order=%d snapshot=%d", o.PlanId, plan.Id)
		}
		return &plan, nil
	}
	return GetSubscriptionPlanById(o.PlanId)
}

func (o *SubscriptionOrder) Update() error {
	return DB.Save(o).Error
}

func GetSubscriptionOrderByTradeNo(tradeNo string) *SubscriptionOrder {
	if tradeNo == "" {
		return nil
	}
	var order SubscriptionOrder
	if err := DB.Where("trade_no = ?", tradeNo).First(&order).Error; err != nil {
		return nil
	}
	return &order
}

// User subscription instance
type UserSubscription struct {
	Id     int `json:"id" gorm:"index:idx_user_sub_status_end_id,priority:3"`
	UserId int `json:"user_id" gorm:"index;index:idx_user_sub_active,priority:1"`
	PlanId int `json:"plan_id" gorm:"index"`

	AmountTotal int64 `json:"amount_total" gorm:"type:bigint;not null;default:0"`
	AmountUsed  int64 `json:"amount_used" gorm:"type:bigint;not null;default:0"`

	StartTime int64  `json:"start_time" gorm:"bigint"`
	EndTime   int64  `json:"end_time" gorm:"bigint;index;index:idx_user_sub_active,priority:3;index:idx_user_sub_status_end_id,priority:2"`
	Status    string `json:"status" gorm:"type:varchar(32);index;index:idx_user_sub_active,priority:2;index:idx_user_sub_status_end_id,priority:1"` // active/expired/cancelled

	Source string `json:"source" gorm:"type:varchar(32);default:'order'"` // order/admin

	LastResetTime int64 `json:"last_reset_time" gorm:"type:bigint;default:0"`
	NextResetTime int64 `json:"next_reset_time" gorm:"type:bigint;default:0;index"`
	// ResetSeq 是订阅的周期序号：每次周期重置（AmountUsed 归零）在行锁内
	// 自增。预扣记录冻结当时的序号，退款与结算据此判断周期归属。秒级
	// 时间戳无法区分同一秒内先预扣还是先重置，序号可以。
	ResetSeq int64 `json:"reset_seq" gorm:"type:bigint;not null;default:0"`

	UpgradeGroup  string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`
	PrevUserGroup string `json:"prev_user_group" gorm:"type:varchar(64);default:''"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (s *UserSubscription) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	s.CreatedAt = now
	s.UpdatedAt = now
	return nil
}

func (s *UserSubscription) BeforeUpdate(tx *gorm.DB) error {
	s.UpdatedAt = common.GetTimestamp()
	return nil
}

type SubscriptionSummary struct {
	Subscription *UserSubscription `json:"subscription"`
}

func calcPlanEndTime(start time.Time, plan *SubscriptionPlan) (int64, error) {
	if plan == nil {
		return 0, errors.New("plan is nil")
	}
	if plan.DurationValue <= 0 && plan.DurationUnit != SubscriptionDurationCustom {
		return 0, errors.New("duration_value must be > 0")
	}
	switch plan.DurationUnit {
	case SubscriptionDurationYear:
		return start.AddDate(plan.DurationValue, 0, 0).Unix(), nil
	case SubscriptionDurationMonth:
		return start.AddDate(0, plan.DurationValue, 0).Unix(), nil
	case SubscriptionDurationDay:
		return start.Add(time.Duration(plan.DurationValue) * 24 * time.Hour).Unix(), nil
	case SubscriptionDurationHour:
		return start.Add(time.Duration(plan.DurationValue) * time.Hour).Unix(), nil
	case SubscriptionDurationCustom:
		if plan.CustomSeconds <= 0 {
			return 0, errors.New("custom_seconds must be > 0")
		}
		return start.Add(time.Duration(plan.CustomSeconds) * time.Second).Unix(), nil
	default:
		return 0, fmt.Errorf("invalid duration_unit: %s", plan.DurationUnit)
	}
}

func NormalizeResetPeriod(period string) string {
	switch strings.TrimSpace(period) {
	case SubscriptionResetDaily, SubscriptionResetWeekly, SubscriptionResetMonthly, SubscriptionResetCustom:
		return strings.TrimSpace(period)
	default:
		return SubscriptionResetNever
	}
}

func calcNextResetTime(base time.Time, plan *SubscriptionPlan, endUnix int64) int64 {
	if plan == nil {
		return 0
	}
	period := NormalizeResetPeriod(plan.QuotaResetPeriod)
	if period == SubscriptionResetNever {
		return 0
	}
	var next time.Time
	switch period {
	case SubscriptionResetDaily:
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, 1)
	case SubscriptionResetWeekly:
		// Align to next Monday 00:00
		weekday := int(base.Weekday()) // Sunday=0
		// Convert to Monday=1..Sunday=7
		if weekday == 0 {
			weekday = 7
		}
		daysUntil := 8 - weekday
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, daysUntil)
	case SubscriptionResetMonthly:
		// Align to first day of next month 00:00
		next = time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, base.Location()).
			AddDate(0, 1, 0)
	case SubscriptionResetCustom:
		if plan.QuotaResetCustomSeconds <= 0 {
			return 0
		}
		next = base.Add(time.Duration(plan.QuotaResetCustomSeconds) * time.Second)
	default:
		return 0
	}
	if endUnix > 0 && next.Unix() > endUnix {
		return 0
	}
	return next.Unix()
}

func GetSubscriptionPlanById(id int) (*SubscriptionPlan, error) {
	return getSubscriptionPlanByIdTx(nil, id)
}

func getSubscriptionPlanByIdTx(tx *gorm.DB, id int) (*SubscriptionPlan, error) {
	if id <= 0 {
		return nil, errors.New("invalid plan id")
	}
	key := versionedSubscriptionPlanCacheKey(id)
	if key != "" {
		if cached, found, err := getSubscriptionPlanCache().Get(key); err == nil && found {
			return &cached, nil
		}
	}
	var plan SubscriptionPlan
	query := DB
	if tx != nil {
		query = tx
	}
	if err := query.Where("id = ?", id).First(&plan).Error; err != nil {
		return nil, err
	}
	_ = getSubscriptionPlanCache().SetWithTTL(key, plan, subscriptionPlanCacheTTL())
	return &plan, nil
}

func CountUserSubscriptionsByPlan(userId int, planId int) (int64, error) {
	if userId <= 0 || planId <= 0 {
		return 0, errors.New("invalid userId or planId")
	}
	var count int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND plan_id = ?", userId, planId).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func getUserGroupByIdTx(tx *gorm.DB, userId int) (string, error) {
	if userId <= 0 {
		return "", errors.New("invalid userId")
	}
	if tx == nil {
		tx = DB
	}
	var group string
	if err := tx.Model(&User{}).Where("id = ?", userId).Select(commonGroupCol).Find(&group).Error; err != nil {
		return "", err
	}
	return group, nil
}

func downgradeUserGroupForSubscriptionTx(tx *gorm.DB, sub *UserSubscription, now int64) (string, error) {
	if tx == nil || sub == nil {
		return "", errors.New("invalid downgrade args")
	}
	upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
	if upgradeGroup == "" {
		return "", nil
	}
	currentGroup, err := getUserGroupByIdTx(tx, sub.UserId)
	if err != nil {
		return "", err
	}
	if currentGroup != upgradeGroup {
		return "", nil
	}
	var activeSub UserSubscription
	activeQuery := tx.Where("user_id = ? AND status = ? AND end_time > ? AND id <> ? AND upgrade_group <> ''",
		sub.UserId, "active", now, sub.Id).
		Order("end_time desc, id desc").
		Limit(1).
		Find(&activeSub)
	if activeQuery.Error == nil && activeQuery.RowsAffected > 0 {
		return "", nil
	}
	prevGroup := resolveExpiredUpgradeChainTargetTx(tx, sub.UserId, sub.Id, strings.TrimSpace(sub.PrevUserGroup))
	if prevGroup == "" || prevGroup == currentGroup {
		return "", nil
	}
	if err := tx.Model(&User{}).Where("id = ?", sub.UserId).
		Update("group", prevGroup).Error; err != nil {
		return "", err
	}
	return prevGroup, nil
}

// resolveExpiredUpgradeChainTargetTx 沿 PrevUserGroup 展开链式升级。
// VIP 有效期内购买 SVIP 时，SVIP.PrevUserGroup 记录的是 VIP；两级都过期
// 后只回退到 VIP 会让用户永久保留中间档。这里在“目标分组本身也是某个
// 已过期订阅的升级目标”时继续回退，直到链首之前的分组。
func resolveExpiredUpgradeChainTargetTx(tx *gorm.DB, userId int, excludeSubId int, target string) string {
	seen := make(map[string]struct{}, 4)
	for i := 0; i < 16; i++ {
		if target == "" {
			break
		}
		if _, ok := seen[target]; ok {
			break
		}
		seen[target] = struct{}{}
		query := tx.Where("user_id = ? AND status = ? AND upgrade_group = ?", userId, "expired", target)
		if excludeSubId > 0 {
			query = query.Where("id <> ?", excludeSubId)
		}
		var prior UserSubscription
		if err := query.Order("end_time desc, id desc").Limit(1).Find(&prior).Error; err != nil || prior.Id == 0 {
			break
		}
		next := strings.TrimSpace(prior.PrevUserGroup)
		if next == "" || next == target {
			break
		}
		target = next
	}
	return target
}

func CreateUserSubscriptionFromPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, source string) (*UserSubscription, error) {
	if tx == nil {
		return nil, errors.New("tx is nil")
	}
	if plan == nil || plan.Id == 0 {
		return nil, errors.New("invalid plan")
	}
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	if plan.MaxPurchasePerUser > 0 {
		// 限购判定是「计数 → 插入」，必须先按用户行加锁再计数：不同订单
		// 回调各自的事务只锁自己的订单行，两条并发回调会都读到限额未满、
		// 各自发放订阅，绕过 MaxPurchasePerUser。锁用户行把同一用户的
		// 发放串行化；SQLite 没有行锁，由事务写锁兜底（见 forUpdate）。
		var buyer User
		if err := forUpdate(tx).Select("id").First(&buyer, userId).Error; err != nil {
			return nil, err
		}
		var count int64
		if err := tx.Model(&UserSubscription{}).
			Where("user_id = ? AND plan_id = ?", userId, plan.Id).
			Count(&count).Error; err != nil {
			return nil, err
		}
		if count >= int64(plan.MaxPurchasePerUser) {
			return nil, errors.New("已达到该套餐购买上限")
		}
	}
	nowUnix := GetDBTimestamp()
	now := time.Unix(nowUnix, 0)
	endUnix, err := calcPlanEndTime(now, plan)
	if err != nil {
		return nil, err
	}
	resetBase := now
	nextReset := calcNextResetTime(resetBase, plan, endUnix)
	lastReset := int64(0)
	if nextReset > 0 {
		lastReset = now.Unix()
	}
	upgradeGroup := strings.TrimSpace(plan.UpgradeGroup)
	prevGroup := ""
	if upgradeGroup != "" {
		currentGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return nil, err
		}
		if currentGroup != upgradeGroup {
			prevGroup = currentGroup
			if err := tx.Model(&User{}).Where("id = ?", userId).
				Update("group", upgradeGroup).Error; err != nil {
				return nil, err
			}
		}
	}
	sub := &UserSubscription{
		UserId:        userId,
		PlanId:        plan.Id,
		AmountTotal:   plan.TotalAmount,
		AmountUsed:    0,
		StartTime:     now.Unix(),
		EndTime:       endUnix,
		Status:        "active",
		Source:        source,
		LastResetTime: lastReset,
		NextResetTime: nextReset,
		ResetSeq:      1,
		UpgradeGroup:  upgradeGroup,
		PrevUserGroup: prevGroup,
		CreatedAt:     common.GetTimestamp(),
		UpdatedAt:     common.GetTimestamp(),
	}
	if err := tx.Create(sub).Error; err != nil {
		return nil, err
	}
	// 创建写透（写透在事务提交前执行：提交前可见的方向是 stale-true，billing
	// 回落钱包，无害；事务回滚则残留 stale-true ≤ TTL）。Redis 失败只记日志，
	// 不得让购买失败；但失败时必须删掉可能残留的旧负值——无订阅用户首次计费
	// 会回填一个带 TTL 的 0，若不删，购买成功后的 ≤TTL 内仍会被判定为无订阅
	// （stale-false，有金钱后果：subscription_first 回落钱包，同一请求被钱包
	// 与已购订阅双重扣费），且单调写协议阻止负值自愈。DEL 也失败时，读路径
	// 的「Redis 错误回源 DB」兜底。
	if cacheErr := setUserSubscriptionActiveUntilCache(userId, endUnix); cacheErr != nil {
		common.SysLog("failed to write through user subscription active cache: " + cacheErr.Error())
		invalidateUserSubscriptionActiveCache(userId)
	}
	return sub, nil
}

// Complete a subscription order (idempotent). Creates a UserSubscription snapshot from the plan.
// expectedPaymentProvider guards against cross-gateway callback attacks (empty skips the check).
// actualPaymentMethod updates the order's PaymentMethod to reflect the real payment type used (empty skips update).
func CompleteSubscriptionOrder(tradeNo string, providerPayload string, expectedPaymentProvider string, actualPaymentMethod string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}
	var logUserId int
	var logPlanTitle string
	var logMoney float64
	var logPaymentMethod string
	var upgradeGroup string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := forUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status == common.TopUpStatusSuccess {
			return nil
		}
		if order.Status != common.TopUpStatusPending {
			return ErrSubscriptionOrderStatusInvalid
		}
		plan, err := order.SubscriptionPlanSnapshot()
		if err != nil {
			return err
		}
		if !plan.Enabled {
			// still allow completion for already purchased orders
		}
		upgradeGroup = strings.TrimSpace(plan.UpgradeGroup)
		if actualPaymentMethod != "" && order.PaymentMethod != actualPaymentMethod {
			order.PaymentMethod = actualPaymentMethod
		}
		_, err = CreateUserSubscriptionFromPlanTx(tx, order.UserId, plan, "order")
		if err != nil {
			return err
		}
		if err := upsertSubscriptionTopUpTx(tx, &order); err != nil {
			return err
		}
		order.Status = common.TopUpStatusSuccess
		order.CompleteTime = common.GetTimestamp()
		if providerPayload != "" {
			order.ProviderPayload = providerPayload
		}
		if err := tx.Save(&order).Error; err != nil {
			return err
		}
		logUserId = order.UserId
		logPlanTitle = plan.Title
		logMoney = order.Money
		logPaymentMethod = order.PaymentMethod
		return nil
	})
	if err != nil {
		return err
	}
	if upgradeGroup != "" && logUserId > 0 {
		_ = UpdateUserGroupCache(logUserId, upgradeGroup)
	}
	if logUserId > 0 {
		msg := fmt.Sprintf("订阅购买成功，套餐: %s，支付金额: %.2f，支付方式: %s", logPlanTitle, logMoney, logPaymentMethod)
		RecordLog(logUserId, LogTypeTopup, msg)
	}
	return nil
}

func upsertSubscriptionTopUpTx(tx *gorm.DB, order *SubscriptionOrder) error {
	if tx == nil || order == nil {
		return errors.New("invalid subscription order")
	}
	now := common.GetTimestamp()
	var topup TopUp
	if err := tx.Where("trade_no = ?", order.TradeNo).First(&topup).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			topup = TopUp{
				UserId:          order.UserId,
				Amount:          0,
				Money:           order.Money,
				TradeNo:         order.TradeNo,
				PaymentMethod:   order.PaymentMethod,
				PaymentProvider: order.PaymentProvider,
				CreateTime:      order.CreateTime,
				CompleteTime:    now,
				Status:          common.TopUpStatusSuccess,
			}
			return tx.Create(&topup).Error
		}
		return err
	}
	topup.Money = order.Money
	if topup.PaymentMethod == "" {
		topup.PaymentMethod = order.PaymentMethod
	} else if topup.PaymentMethod != order.PaymentMethod {
		return ErrPaymentMethodMismatch
	}
	if topup.PaymentProvider == "" {
		topup.PaymentProvider = order.PaymentProvider
	} else if order.PaymentProvider != "" && topup.PaymentProvider != order.PaymentProvider {
		return ErrPaymentMethodMismatch
	}
	if topup.CreateTime == 0 {
		topup.CreateTime = order.CreateTime
	}
	topup.CompleteTime = now
	topup.Status = common.TopUpStatusSuccess
	return tx.Save(&topup).Error
}

func ExpireSubscriptionOrder(tradeNo string, expectedPaymentProvider string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := forUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status != common.TopUpStatusPending {
			return nil
		}
		order.Status = common.TopUpStatusExpired
		order.CompleteTime = common.GetTimestamp()
		return tx.Save(&order).Error
	})
}

// Admin bind (no payment). Creates a UserSubscription from a plan.
func AdminBindSubscription(userId int, planId int, sourceNote string) (string, error) {
	if userId <= 0 || planId <= 0 {
		return "", errors.New("invalid userId or planId")
	}
	plan, err := GetSubscriptionPlanById(planId)
	if err != nil {
		return "", err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		_, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, "admin")
		return err
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(plan.UpgradeGroup) != "" {
		_ = UpdateUserGroupCache(userId, plan.UpgradeGroup)
		return fmt.Sprintf("用户分组将升级到 %s", plan.UpgradeGroup), nil
	}
	return "", nil
}

// GetAllActiveUserSubscriptions returns all active subscriptions for a user.
func GetAllActiveUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var subs []UserSubscription
	err := DB.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs), nil
}

// HasActiveUserSubscription returns whether the user has any active subscription.
// This is a lightweight existence check to avoid heavy pre-consume transactions.
// ---- 订阅活跃态缓存 ----
//
// billing 的 subscription_first 偏好每次计费会话都会调 HasActiveUserSubscription，
// 原先每次一条 user_subscriptions SELECT。缓存值为该用户「active 订阅的最大
// end_time」（epoch 秒，0 等价于无 active 订阅），判定 = 值 > now。
//
// 写协议：
//   - 单调——所有填充（创建写透、读侧回源回填）都走 SET-if-greater，
//     防止「读侧先读到旧快照（0）→ 写透写入新值 → 读侧迟到回填把 0 盖回去」
//     的竞态重新引入 stale-false；
//   - 负方向（取消/删除/过期）只 DEL；DEL 失败时残留的 stale-true 无害
//     （billing 会拿到 ErrNoActiveSubscription 回落钱包，与真值一致）；
//   - 到期判定用缓存值内的 end_time 与 now 比较，不依赖失效钩子；
//   - 任何 Redis 错误一律回源 DB / 仅记日志，不产生新的失败模式。

const userSubscriptionActiveCacheSetIfGreaterScript = `
local current = tonumber(redis.call('GET', KEYS[1]) or '-1')
if tonumber(ARGV[1]) >= current then
	redis.call('SET', KEYS[1], ARGV[1])
	if tonumber(ARGV[2]) > 0 then
		redis.call('EXPIRE', KEYS[1], ARGV[2])
	end
	return 1
end
return 0
`

func userSubscriptionActiveCacheKey(userId int) string {
	return fmt.Sprintf("user:sub_active:%d", userId)
}

// setUserSubscriptionActiveUntilCache 单调写入「active 订阅最大 end_time」。
// 新值不小于现值（含相等时刷新 TTL）才写入。
func setUserSubscriptionActiveUntilCache(userId int, endTime int64) error {
	if userId <= 0 || !common.RedisEnabled {
		return nil
	}
	_, err := common.RDB.Eval(context.Background(), userSubscriptionActiveCacheSetIfGreaterScript,
		[]string{userSubscriptionActiveCacheKey(userId)},
		endTime, common.RedisKeyCacheSeconds()).Int()
	return err
}

// getUserSubscriptionActiveUntilCache 读取缓存值；ok=false 表示未命中
// （键缺失或 Redis 未启用），调用方应回源数据库。
func getUserSubscriptionActiveUntilCache(userId int) (int64, bool, error) {
	if userId <= 0 || !common.RedisEnabled {
		return 0, false, nil
	}
	endTime, err := common.RDB.Get(context.Background(), userSubscriptionActiveCacheKey(userId)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return endTime, true, nil
}

// invalidateUserSubscriptionActiveCache 失效「active 变 false」方向的缓存。
func invalidateUserSubscriptionActiveCache(userId int) {
	if userId <= 0 || !common.RedisEnabled {
		return
	}
	if err := common.RDB.Del(context.Background(), userSubscriptionActiveCacheKey(userId)).Err(); err != nil {
		common.SysLog("failed to invalidate user subscription active cache: " + err.Error())
	}
}

func HasActiveUserSubscription(userId int) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	if endTime, ok, err := getUserSubscriptionActiveUntilCache(userId); err == nil && ok {
		return endTime > now, nil
	}
	// 回源最大 end_time（不按时间过滤：MAX > now ⟺ EXISTS(end_time > now)）。
	var maxEndTime int64
	err := DB.Model(&UserSubscription{}).
		Select("COALESCE(MAX(end_time), 0)").
		Where("user_id = ? AND status = ?", userId, "active").
		Scan(&maxEndTime).Error
	if err != nil {
		return false, err
	}
	if cacheErr := setUserSubscriptionActiveUntilCache(userId, maxEndTime); cacheErr != nil {
		common.SysLog("failed to fill user subscription active cache: " + cacheErr.Error())
	}
	return maxEndTime > now, nil
}

// GetAllUserSubscriptions returns all subscriptions (active and expired) for a user.
func GetAllUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	var subs []UserSubscription
	err := DB.Where("user_id = ?", userId).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs), nil
}

func buildSubscriptionSummaries(subs []UserSubscription) []SubscriptionSummary {
	if len(subs) == 0 {
		return []SubscriptionSummary{}
	}
	result := make([]SubscriptionSummary, 0, len(subs))
	for _, sub := range subs {
		subCopy := sub
		result = append(result, SubscriptionSummary{
			Subscription: &subCopy,
		})
	}
	return result
}

// AdminInvalidateUserSubscription marks a user subscription as cancelled and ends it immediately.
func AdminInvalidateUserSubscription(userSubscriptionId int) (string, error) {
	if userSubscriptionId <= 0 {
		return "", errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	downgradeGroup := ""
	var userId int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := forUpdate(tx).
			Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		userId = sub.UserId
		if err := tx.Model(&sub).Updates(map[string]interface{}{
			"status":     "cancelled",
			"end_time":   now,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
		if err != nil {
			return err
		}
		if target != "" {
			cacheGroup = target
			downgradeGroup = target
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	invalidateUserSubscriptionActiveCache(userId)
	if cacheGroup != "" && userId > 0 {
		_ = UpdateUserGroupCache(userId, cacheGroup)
	}
	if downgradeGroup != "" {
		return fmt.Sprintf("用户分组将回退到 %s", downgradeGroup), nil
	}
	return "", nil
}

// AdminDeleteUserSubscription hard-deletes a user subscription.
func AdminDeleteUserSubscription(userSubscriptionId int) (string, error) {
	if userSubscriptionId <= 0 {
		return "", errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	downgradeGroup := ""
	var userId int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := forUpdate(tx).
			Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		userId = sub.UserId
		target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
		if err != nil {
			return err
		}
		if target != "" {
			cacheGroup = target
			downgradeGroup = target
		}
		if err := tx.Where("id = ?", userSubscriptionId).Delete(&UserSubscription{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	invalidateUserSubscriptionActiveCache(userId)
	if cacheGroup != "" && userId > 0 {
		_ = UpdateUserGroupCache(userId, cacheGroup)
	}
	if downgradeGroup != "" {
		return fmt.Sprintf("用户分组将回退到 %s", downgradeGroup), nil
	}
	return "", nil
}

type SubscriptionPreConsumeResult struct {
	UserSubscriptionId int
	PreConsumed        int64
	AmountTotal        int64
	AmountUsedBefore   int64
	AmountUsedAfter    int64
}

// ExpireDueSubscriptions marks expired subscriptions and handles group downgrade.
func ExpireDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := backgroundDB().Select("id", "user_id", "plan_id", "status", "end_time", "upgrade_group").
		Where("status = ? AND end_time > 0 AND end_time <= ?", "active", now).
		Order("end_time asc, id asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	expiredCount := 0
	userIds := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if sub.UserId > 0 {
			userIds[sub.UserId] = struct{}{}
		}
	}
	for userId := range userIds {
		cacheGroup := ""
		err := DB.Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&UserSubscription{}).
				Where("user_id = ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, "active", now).
				Updates(map[string]interface{}{
					"status":     "expired",
					"updated_at": common.GetTimestamp(),
				})
			if res.Error != nil {
				return res.Error
			}
			expiredCount += int(res.RowsAffected)

			// If there's an active upgraded subscription, keep current group.
			var activeSub UserSubscription
			activeQuery := tx.Where("user_id = ? AND status = ? AND end_time > ? AND upgrade_group <> ''",
				userId, "active", now).
				Order("end_time desc, id desc").
				Limit(1).
				Find(&activeSub)
			if activeQuery.Error == nil && activeQuery.RowsAffected > 0 {
				return nil
			}

			// No active upgraded subscription, downgrade to previous group if needed.
			var lastExpired UserSubscription
			expiredQuery := tx.Where("user_id = ? AND status = ? AND upgrade_group <> ''",
				userId, "expired").
				Order("end_time desc, id desc").
				Limit(1).
				Find(&lastExpired)
			if expiredQuery.Error != nil || expiredQuery.RowsAffected == 0 {
				return nil
			}
			// 复用统一的降级判定：当前分组必须仍是最新一次升级授予的分组，
			// 且沿 PrevUserGroup 展开整条过期升级链后再回退。
			downgraded, err := downgradeUserGroupForSubscriptionTx(tx, &lastExpired, now)
			if err != nil {
				return err
			}
			cacheGroup = downgraded
			return nil
		})
		if err != nil {
			return expiredCount, err
		}
		// 过期把 active 集合变为空（或更小）：DEL 缓存，负方向不写透。
		// 不能放进事务体：读侧会按未提交旧行回填旧 max（stale-true 无害但白做）。
		invalidateUserSubscriptionActiveCache(userId)
		if cacheGroup != "" {
			_ = UpdateUserGroupCache(userId, cacheGroup)
		}
	}
	return expiredCount, nil
}

// SubscriptionPreConsumeRecord stores idempotent pre-consume operations per request.
type SubscriptionPreConsumeRecord struct {
	Id                 int    `json:"id"`
	RequestId          string `json:"request_id" gorm:"type:varchar(64);uniqueIndex"`
	UserId             int    `json:"user_id" gorm:"index"`
	UserSubscriptionId int    `json:"user_subscription_id" gorm:"index"`
	PreConsumed        int64  `json:"pre_consumed" gorm:"type:bigint;not null;default:0"`
	// ResetSeq 是写入该记录时订阅的周期序号。可空：迁移前写入的历史记录
	// 没有序号（NULL），跨周期判定回退到秒级时间戳。
	ResetSeq  *int64 `json:"reset_seq" gorm:"type:bigint"`
	Status    string `json:"status" gorm:"type:varchar(32);index"` // consumed/refunded
	CreatedAt int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt int64  `json:"updated_at" gorm:"bigint;index"`
}

func (r *SubscriptionPreConsumeRecord) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	r.CreatedAt = now
	r.UpdatedAt = now
	return nil
}

func (r *SubscriptionPreConsumeRecord) BeforeUpdate(tx *gorm.DB) error {
	r.UpdatedAt = common.GetTimestamp()
	return nil
}

func maybeResetUserSubscriptionWithPlanTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	if sub.NextResetTime > 0 && sub.NextResetTime > now {
		return nil
	}
	if NormalizeResetPeriod(plan.QuotaResetPeriod) == SubscriptionResetNever {
		// 计划已改为 never（或自定义周期非法）：该订阅不会再重置。必须把
		// next_reset_time 清零，否则到期行永远留在重置任务的批次里，
		// `for { n := ResetDueSubscriptions(batch); if n < batch break }`
		// 会变成无 sleep 的紧循环。
		if sub.NextResetTime != 0 {
			sub.NextResetTime = 0
			return tx.Save(sub).Error
		}
		return nil
	}
	baseUnix := sub.LastResetTime
	if baseUnix <= 0 {
		baseUnix = sub.StartTime
	}
	base := time.Unix(baseUnix, 0)
	next := calcNextResetTime(base, plan, sub.EndTime)
	advanced := false
	for next > 0 && next <= now {
		advanced = true
		base = time.Unix(next, 0)
		next = calcNextResetTime(base, plan, sub.EndTime)
	}
	if !advanced {
		if sub.NextResetTime == 0 && next > 0 {
			sub.NextResetTime = next
			sub.LastResetTime = base.Unix()
			return tx.Save(sub).Error
		}
		if next == 0 && sub.NextResetTime != 0 {
			// 下一次重置已经晚于 end_time（或周期参数无效）：本次之后不会
			// 再有重置。清掉到期标记，避免同一行被反复捞出来。
			sub.NextResetTime = 0
			return tx.Save(sub).Error
		}
		return nil
	}
	sub.AmountUsed = 0
	sub.LastResetTime = base.Unix()
	sub.NextResetTime = next
	sub.ResetSeq++
	return tx.Save(sub).Error
}

// backfillSubscriptionResetSeq 给迁移前创建的订阅补一个周期序号（1），
// 使「预扣记录的 reset_seq 为 NULL」唯一地表示迁移前的写入。幂等：只更新
// 序号仍为 0 的行，不覆盖已有序号；用 UpdateColumn 跳过钩子，不刷新
// updated_at。
func backfillSubscriptionResetSeq(db *gorm.DB) error {
	return db.Model(&UserSubscription{}).
		Where("reset_seq = ?", 0).
		UpdateColumn("reset_seq", 1).Error
}

// lookupSubscriptionPreConsumeRecord reads the idempotency record through the
// root connection. It is used after an ON CONFLICT no-op: the insert itself
// succeeded syntactically, so the transaction is healthy, but a consistent read
// on the transaction handle can still miss the winner row. PostgreSQL's COMMIT
// after any failed statement turns into ROLLBACK, and MySQL's REPEATABLE READ
// snapshot does not see rows committed after the transaction's first read, so
// the duplicate path must not depend on either.
func lookupSubscriptionPreConsumeRecord(requestId string) (*SubscriptionPreConsumeRecord, error) {
	var dup SubscriptionPreConsumeRecord
	err := DB.Where("request_id = ?", requestId).First(&dup).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &dup, nil
}

// PreConsumeUserSubscription pre-consumes from any active subscription total quota.
func PreConsumeUserSubscription(requestId string, userId int, modelName string, quotaType int, amount int64) (*SubscriptionPreConsumeResult, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	if strings.TrimSpace(requestId) == "" {
		return nil, errors.New("requestId is empty")
	}
	if amount <= 0 {
		return nil, errors.New("amount must be > 0")
	}
	now := GetDBTimestamp()

	returnValue := &SubscriptionPreConsumeResult{}

	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing SubscriptionPreConsumeRecord
		query := tx.Where("request_id = ?", requestId).Limit(1).Find(&existing)
		if query.Error != nil {
			return query.Error
		}
		if query.RowsAffected > 0 {
			if existing.Status == "refunded" {
				return errors.New("subscription pre-consume already refunded")
			}
			var sub UserSubscription
			if err := tx.Where("id = ?", existing.UserSubscriptionId).First(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = existing.PreConsumed
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = sub.AmountUsed
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}

		var subs []UserSubscription
		if err := forUpdate(tx).
			Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
			Order("end_time asc, id asc").
			Find(&subs).Error; err != nil {
			return fmt.Errorf("query active subscriptions: %w", err)
		}
		if len(subs) == 0 {
			return ErrNoActiveSubscription
		}
		for _, candidate := range subs {
			sub := candidate
			plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
			if err != nil {
				return err
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &sub, plan, now); err != nil {
				return err
			}
			usedBefore := sub.AmountUsed
			if sub.AmountTotal > 0 {
				remain := sub.AmountTotal - usedBefore
				if remain < amount {
					continue
				}
			}
			record := &SubscriptionPreConsumeRecord{
				RequestId:          requestId,
				UserId:             userId,
				UserSubscriptionId: sub.Id,
				PreConsumed:        amount,
				ResetSeq:           &sub.ResetSeq,
				Status:             "consumed",
			}
			// 并发同 requestId 时唯一键必然冲突，回退路径要读已提交的胜者记录。
			idempotentFallback := func() error {
				dup, lookupErr := lookupSubscriptionPreConsumeRecord(requestId)
				if lookupErr != nil {
					return lookupErr
				}
				if dup == nil {
					return fmt.Errorf("subscription pre-consume conflict but record not found, requestId=%s", requestId)
				}
				if dup.Status == "refunded" {
					return errors.New("subscription pre-consume already refunded")
				}
				returnValue.UserSubscriptionId = dup.UserSubscriptionId
				returnValue.PreConsumed = dup.PreConsumed
				returnValue.AmountTotal = sub.AmountTotal
				returnValue.AmountUsedBefore = sub.AmountUsed
				returnValue.AmountUsedAfter = sub.AmountUsed
				return nil
			}
			if tx.Dialector != nil && tx.Dialector.Name() == "postgres" {
				// PostgreSQL 在语句失败后把整个事务标记为 aborted，之后的 COMMIT
				// 实际变成 ROLLBACK，普通 INSERT + 错误回退在这里必然失败。
				// ON CONFLICT DO NOTHING 让语句本身成功，事务保持健康。
				createResult := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(record)
				if createResult.Error != nil {
					return createResult.Error
				}
				if createResult.RowsAffected == 0 {
					return idempotentFallback()
				}
			} else {
				// MySQL 与 SQLite 的重复键不会中止事务，保留报错回退；
				// 不用 ON DUPLICATE KEY UPDATE id=id，是因为该语句在 DSN 带
				// clientFoundRows=true 时把冲突报成 RowsAffected=1，会被误判为
				// 插入成功并重复累加订阅额度。
				if err := tx.Create(record).Error; err != nil {
					if fallbackResult := idempotentFallback(); fallbackResult == nil {
						return nil
					}
					return err
				}
			}
			sub.AmountUsed += amount
			if err := tx.Save(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = amount
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = usedBefore
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}
		return fmt.Errorf("%w, need=%d", ErrSubscriptionQuotaInsufficient, amount)
	})
	if err != nil {
		return nil, err
	}
	return returnValue, nil
}

// RefundSubscriptionPreConsume is idempotent and refunds pre-consumed subscription quota by requestId.
func RefundSubscriptionPreConsume(requestId string) error {
	if strings.TrimSpace(requestId) == "" {
		return errors.New("requestId is empty")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		if err := forUpdate(tx).
			Where("request_id = ?", requestId).First(&record).Error; err != nil {
			return err
		}
		if record.Status == "refunded" {
			return nil
		}
		if record.PreConsumed <= 0 {
			record.Status = "refunded"
			return tx.Save(&record).Error
		}
		// 订阅在这条预扣之后发生过周期重置：重置已把 AmountUsed 归零，等于
		// 把上一个周期的预扣还给了用户。此时再按负 delta 退款只会冲掉新周期
		// 已经产生的用量（负值还会被夹到 0，接口却返回成功），造成平台少计费。
		// 跨周期的退款只结束记录，不再调整用量。
		var sub UserSubscription
		if err := forUpdate(tx).
			Where("id = ?", record.UserSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		if subscriptionResetAfterPreConsume(record.ResetSeq, record.CreatedAt, sub.ResetSeq, sub.LastResetTime) {
			record.Status = "refunded"
			return tx.Save(&record).Error
		}
		if err := postConsumeUserSubscriptionDeltaTx(tx, record.UserSubscriptionId, -record.PreConsumed); err != nil {
			return err
		}
		record.Status = "refunded"
		return tx.Save(&record).Error
	})
}

// ResetDueSubscriptions resets subscriptions whose next_reset_time has passed.
func ResetDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := backgroundDB().Select("id", "plan_id", "status", "end_time", "next_reset_time").
		Where("next_reset_time > 0 AND next_reset_time <= ? AND status = ?", now, "active").
		Order("next_reset_time asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	resetCount := 0
	for _, sub := range subs {
		subCopy := sub
		plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
		if err != nil || plan == nil {
			continue
		}
		err = DB.Transaction(func(tx *gorm.DB) error {
			var locked UserSubscription
			if err := forUpdate(tx).
				Where("id = ? AND next_reset_time > 0 AND next_reset_time <= ?", subCopy.Id, now).
				First(&locked).Error; err != nil {
				return nil
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &locked, plan, now); err != nil {
				return err
			}
			resetCount++
			return nil
		})
		if err != nil {
			return resetCount, err
		}
	}
	return resetCount, nil
}

// CleanupSubscriptionPreConsumeRecords removes old refunded idempotency records to keep table small.
// Records still in "consumed" state are kept regardless of age: they are required by cross-period
// settlement guards and by refund idempotency checks for long-running requests.
func CleanupSubscriptionPreConsumeRecords(olderThanSeconds int64) (int64, error) {
	if olderThanSeconds <= 0 {
		olderThanSeconds = 7 * 24 * 3600
	}
	cutoff := GetDBTimestamp() - olderThanSeconds
	res := DB.Where("updated_at < ? AND status = ?", cutoff, "refunded").Delete(&SubscriptionPreConsumeRecord{})
	return res.RowsAffected, res.Error
}

type SubscriptionPlanInfo struct {
	PlanId    int
	PlanTitle string
}

func GetSubscriptionPlanInfoByUserSubscriptionId(userSubscriptionId int) (*SubscriptionPlanInfo, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	cacheKey := versionedSubscriptionPlanInfoCacheKey(userSubscriptionId)
	if cached, found, err := getSubscriptionPlanInfoCache().Get(cacheKey); err == nil && found {
		return &cached, nil
	}
	var sub UserSubscription
	if err := DB.Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
		return nil, err
	}
	plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
	if err != nil {
		return nil, err
	}
	info := &SubscriptionPlanInfo{
		PlanId:    sub.PlanId,
		PlanTitle: plan.Title,
	}
	_ = getSubscriptionPlanInfoCache().SetWithTTL(cacheKey, *info, subscriptionPlanInfoCacheTTL())
	return info, nil
}

// Update subscription used amount by delta (positive consume more, negative refund).
// PostConsumeUserSubscriptionDelta applies an incremental subscription charge
// and rejects any delta that would push usage past AmountTotal. Callers use it
// for mid-request reservations, where exceeding the total must abort the
// request instead of silently running over budget.
func PostConsumeUserSubscriptionDelta(userSubscriptionId int, delta int64) error {
	return applyUserSubscriptionDelta(userSubscriptionId, delta, false)
}

// SettleUserSubscriptionDelta applies the final settlement delta after the
// request has already run. Usage past AmountTotal is recorded rather than
// rejected: the upstream work is done, so dropping the charge would hand the
// caller a free request. The overshoot shows up as a negative remaining quota
// and blocks the next PreConsumeUserSubscription, which is the real admission
// gate.
func SettleUserSubscriptionDelta(userSubscriptionId int, delta int64) error {
	return applyUserSubscriptionDelta(userSubscriptionId, delta, true)
}

// SettleUserSubscriptionDeltaForRequest 是 SettleUserSubscriptionDelta 的
// requestId 感知版本，用于请求终态结算与异步任务差额结算。跨周期的负向
// 差额按退款同样处理：重置已经把这个周期的预扣从用量口径里抹掉，再回落
// 只会冲掉新周期的真实用量。跨周期的正向差额仍须落账。
func SettleUserSubscriptionDeltaForRequest(requestId string, userSubscriptionId int, delta int64) error {
	return applyUserSubscriptionDeltaForRequest(requestId, userSubscriptionId, delta, true)
}

// PostConsumeUserSubscriptionDeltaForRequest 是 PostConsumeUserSubscriptionDelta
// 的 requestId 感知版本，用于请求失败退款与异步任务退款。跨周期语义同上：
// 只结束差额，不调整新周期用量。
func PostConsumeUserSubscriptionDeltaForRequest(requestId string, userSubscriptionId int, delta int64) error {
	return applyUserSubscriptionDeltaForRequest(requestId, userSubscriptionId, delta, false)
}

// ApplySubscriptionDeltaOnce 幂等地把一笔订阅用量增量应用到订阅，与去重
// 记录同一事务提交。lost-ack（语句已在服务端提交、客户端只收到错误）后的
// 重试只应用一次，不会把同一笔预扣重复退回或重复扣减。
//
// crossPeriod 命中时本周期的预扣已被重置事务抹掉，负向增量不再回落，但
// 去重记录照常留下：这次调用已经处理完，重试不应再尝试。
func ApplySubscriptionDeltaOnce(scope, refId, component, requestId string, userSubscriptionId int, delta int64, allowOverage bool) (applied bool, err error) {
	if userSubscriptionId <= 0 {
		return false, errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return false, nil
	}
	preConsume, hasRecord, err := preConsumeRecordPeriod(requestId, userSubscriptionId)
	if err != nil {
		return false, err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		won, err := insertRefundRecordOnce(tx, newRefundRecord(scope, refId, component+":sub", int(delta)))
		if err != nil {
			return err
		}
		if !won {
			return nil
		}
		crossPeriod := false
		if delta < 0 && hasRecord {
			// 与 applyUserSubscriptionDeltaForRequest 相同的加锁顺序：周期
			// 归属必须在行锁之后判定。
			lockedReset, lockedSeq, err := lockSubscriptionResetState(tx, userSubscriptionId)
			if err != nil {
				return err
			}
			crossPeriod = subscriptionResetAfterPreConsume(preConsume.ResetSeq, preConsume.CreatedAt, lockedSeq, lockedReset)
		}
		if crossPeriod {
			applied = true
			return nil
		}
		if err := applyUserSubscriptionDeltaTx(tx, userSubscriptionId, delta, allowOverage); err != nil {
			return err
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return applied, nil
}

func applyUserSubscriptionDelta(userSubscriptionId int, delta int64, allowOverage bool) error {
	return applyUserSubscriptionDeltaForRequest("", userSubscriptionId, delta, allowOverage)
}

func applyUserSubscriptionDeltaForRequest(requestId string, userSubscriptionId int, delta int64, allowOverage bool) error {
	if userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	preConsume, hasRecord, err := preConsumeRecordPeriod(requestId, userSubscriptionId)
	if err != nil {
		return err
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		crossPeriod := false
		if delta < 0 && hasRecord {
			// 重置事务同样持有该行锁。周期归属必须在加锁读之后判定：
			// 先读 LastResetTime、再加锁更新，重置可能插在两步之间。
			lockedReset, lockedSeq, err := lockSubscriptionResetState(tx, userSubscriptionId)
			if err != nil {
				return err
			}
			crossPeriod = subscriptionResetAfterPreConsume(preConsume.ResetSeq, preConsume.CreatedAt, lockedSeq, lockedReset)
		}
		if crossPeriod {
			return nil
		}
		return applyUserSubscriptionDeltaTx(tx, userSubscriptionId, delta, allowOverage)
	})
}

// preConsumeRecordPeriod 读取该请求的预扣记录，供跨周期判定使用。没有记录
// 或不属于该订阅时 hasRecord 为 false，调用方保持不带跨周期守卫的原行为。
//
// 已退款（status=refunded）的记录同样参与判断：同一请求的退款可能分几步
// （预扣记录退款 + 补充预扣回滚），前一步会把记录置为 refunded，后一步若因此
// 失去守卫，跨周期时仍会冲掉新周期的用量。周期归属只看记录冻结的序号与
// 创建时间。
func preConsumeRecordPeriod(requestId string, userSubscriptionId int) (SubscriptionPreConsumeRecord, bool, error) {
	if requestId == "" {
		return SubscriptionPreConsumeRecord{}, false, nil
	}
	var record SubscriptionPreConsumeRecord
	err := DB.Where("request_id = ?", requestId).Limit(1).Find(&record).Error
	if err != nil {
		return SubscriptionPreConsumeRecord{}, false, err
	}
	if record.Id == 0 || record.UserSubscriptionId != userSubscriptionId {
		return SubscriptionPreConsumeRecord{}, false, nil
	}
	if record.Status != "consumed" && record.Status != "refunded" {
		return SubscriptionPreConsumeRecord{}, false, nil
	}
	return record, true, nil
}

// subscriptionResetAfterPreConsume 判断预扣记录创建之后订阅是否发生过周期
// 重置。记录冻结了当时的周期序号时按序号严格比较，同一秒内的先后也能区分；
// 迁移前写入的历史记录序号为 NULL，回退到秒级 last_reset_time 比较，保持
// 原有语义。
func subscriptionResetAfterPreConsume(recordResetSeq *int64, recordCreatedAt int64, subResetSeq int64, subLastReset int64) bool {
	if recordResetSeq != nil {
		return subResetSeq > *recordResetSeq
	}
	return subLastReset > recordCreatedAt
}

// lockSubscriptionResetState 在事务内加行锁读取订阅的最近重置时间与周期
// 序号，与周期重置的事务串行化。
func lockSubscriptionResetState(tx *gorm.DB, userSubscriptionId int) (lastReset int64, resetSeq int64, err error) {
	var sub UserSubscription
	if err := forUpdate(tx).
		Select("id", "last_reset_time", "reset_seq").
		Where("id = ?", userSubscriptionId).
		First(&sub).Error; err != nil {
		return 0, 0, err
	}
	return sub.LastResetTime, sub.ResetSeq, nil
}

// postConsumeUserSubscriptionDeltaTx applies the delta on the caller's
// transaction. RefundSubscriptionPreConsume needs this form: running the delta
// in its own transaction commits the quota refund even when the surrounding
// transaction later fails, so a retry would refund a second time.
func postConsumeUserSubscriptionDeltaTx(tx *gorm.DB, userSubscriptionId int, delta int64) error {
	return applyUserSubscriptionDeltaTx(tx, userSubscriptionId, delta, false)
}

func applyUserSubscriptionDeltaTx(tx *gorm.DB, userSubscriptionId int, delta int64, allowOverage bool) error {
	var sub UserSubscription
	if err := forUpdate(tx).
		Where("id = ?", userSubscriptionId).
		First(&sub).Error; err != nil {
		return err
	}
	newUsed := sub.AmountUsed + delta
	if newUsed < 0 {
		newUsed = 0
	}
	// 超额检查只拦正向 delta：它的职责是挡住绕过预扣准入、把用量推过
	// total 的结算。退款（负 delta）只会减少用量；订阅已被终态结算推到
	// 超额时，退款算出的 newUsed 仍然高于 total，若一并拒绝，失败请求的
	// 预扣永远退不回来，用户为没跑成的请求持续付费。
	if delta > 0 && !allowOverage && sub.AmountTotal > 0 && newUsed > sub.AmountTotal {
		return fmt.Errorf("subscription used exceeds total, used=%d total=%d", newUsed, sub.AmountTotal)
	}
	sub.AmountUsed = newUsed
	return tx.Save(&sub).Error
}
