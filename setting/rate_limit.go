package setting

import (
	"fmt"
	"math"
	"sync"

	"github.com/QuantumNous/new-api/common"
)

var ModelRequestRateLimitEnabled = false
var ModelRequestRateLimitDurationMinutes = 1
var ModelRequestRateLimitCount = 0
var ModelRequestRateLimitSuccessCount = 1000
var ModelRequestRateLimitGroup = map[string][2]int{}
var ModelRequestRateLimitMutex sync.RWMutex

func ModelRequestRateLimitGroup2JSONString() string {
	ModelRequestRateLimitMutex.RLock()
	defer ModelRequestRateLimitMutex.RUnlock()

	jsonBytes, err := common.Marshal(ModelRequestRateLimitGroup)
	if err != nil {
		common.SysLog("error marshalling model ratio: " + err.Error())
	}
	return string(jsonBytes)
}

func UpdateModelRequestRateLimitGroupByJSONString(jsonStr string) error {
	// 整体替换 map 是写操作，必须持写锁：持读锁替换时，配置保存可与请求
	// 路径上的读并发，触发 concurrent map read/write 的 fatal error。
	// 先完整解析再替换：解析失败时保留现值，不让一次坏配置清空生效中的限流。
	ModelRequestRateLimitMutex.Lock()
	defer ModelRequestRateLimitMutex.Unlock()

	next := make(map[string][2]int)
	if err := common.Unmarshal([]byte(jsonStr), &next); err != nil {
		return err
	}
	ModelRequestRateLimitGroup = next
	return nil
}

// SetModelRequestRateLimitEnabled 在写锁内更新启用开关：该值在请求路径上
// 被高频读取，与选项保存并发时必须走同一把锁。
func SetModelRequestRateLimitEnabled(enabled bool) {
	ModelRequestRateLimitMutex.Lock()
	ModelRequestRateLimitEnabled = enabled
	ModelRequestRateLimitMutex.Unlock()
}

// SetModelRequestRateLimitScalars 在写锁内更新限流标量；传 nil 表示不改。
func SetModelRequestRateLimitScalars(durationMinutes, totalCount, successCount *int) {
	ModelRequestRateLimitMutex.Lock()
	defer ModelRequestRateLimitMutex.Unlock()
	if durationMinutes != nil {
		ModelRequestRateLimitDurationMinutes = *durationMinutes
	}
	if totalCount != nil {
		ModelRequestRateLimitCount = *totalCount
	}
	if successCount != nil {
		ModelRequestRateLimitSuccessCount = *successCount
	}
}

// SnapshotModelRequestRateLimit 在锁内一次性读取四个限流标量，供请求路径使用。
func SnapshotModelRequestRateLimit() (enabled bool, durationMinutes, totalCount, successCount int) {
	ModelRequestRateLimitMutex.RLock()
	defer ModelRequestRateLimitMutex.RUnlock()
	return ModelRequestRateLimitEnabled, ModelRequestRateLimitDurationMinutes, ModelRequestRateLimitCount, ModelRequestRateLimitSuccessCount
}

func GetGroupRateLimit(group string) (totalCount, successCount int, found bool) {
	ModelRequestRateLimitMutex.RLock()
	defer ModelRequestRateLimitMutex.RUnlock()

	if ModelRequestRateLimitGroup == nil {
		return 0, 0, false
	}

	limits, found := ModelRequestRateLimitGroup[group]
	if !found {
		return 0, 0, false
	}
	return limits[0], limits[1], true
}

func CheckModelRequestRateLimitGroup(jsonStr string) error {
	checkModelRequestRateLimitGroup := make(map[string][2]int)
	err := common.Unmarshal([]byte(jsonStr), &checkModelRequestRateLimitGroup)
	if err != nil {
		return err
	}
	for group, limits := range checkModelRequestRateLimitGroup {
		if limits[0] < 0 || limits[1] < 1 {
			return fmt.Errorf("group %s has negative rate limit values: [%d, %d]", group, limits[0], limits[1])
		}
		if limits[0] > math.MaxInt32 || limits[1] > math.MaxInt32 {
			return fmt.Errorf("group %s [%d, %d] has max rate limits value 2147483647", group, limits[0], limits[1])
		}
	}

	return nil
}
