package common

import (
	"context"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func useRedisForHashObjTest(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	server, err := miniredis.Run()
	require.NoError(t, err)

	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	originalEnabled := RedisEnabled
	originalRDB := RDB
	RedisEnabled = true
	RDB = client
	t.Cleanup(func() {
		_ = client.Close()
		server.Close()
		RedisEnabled = originalEnabled
		RDB = originalRDB
	})
	return server
}

type hashObjSample struct {
	Id      int
	Name    string
	Count   int64
	Enabled bool
	Note    *string
	Deleted gorm.DeletedAt
}

// ApplyRedisHashToStruct 与 RedisHGetObj 对同一哈希的字段回填结果必须逐字段
// 一致——前者是后者的内部实现抽取，任何映射语义差异都会改变用户/令牌缓存
// 的读取结果。
func TestApplyRedisHashToStructMatchesRedisHGetObj(t *testing.T) {
	useRedisForHashObjTest(t)

	note := "pinned"
	originals := []hashObjSample{
		{Id: 7, Name: "alpha", Count: 42, Enabled: true, Note: &note},
		{Id: 0, Name: "", Count: 0, Enabled: false, Note: nil},
	}

	for _, original := range originals {
		require.NoError(t, RedisHSetObj("hashobj:sample", &original, 0))

		var viaHGetObj hashObjSample
		require.NoError(t, RedisHGetObj("hashobj:sample", &viaHGetObj))

		fields, err := RDB.HGetAll(context.Background(), "hashobj:sample").Result()
		require.NoError(t, err)

		var viaApply hashObjSample
		require.NoError(t, ApplyRedisHashToStruct(fields, &viaApply))

		require.Equal(t, viaHGetObj, viaApply)
		require.Equal(t, original.Id, viaApply.Id)
		require.Equal(t, original.Name, viaApply.Name)
		require.Equal(t, original.Count, viaApply.Count)
		require.Equal(t, original.Enabled, viaApply.Enabled)
	}
}

func TestApplyRedisHashToStructSkipsDeletedAtLikeWriter(t *testing.T) {
	useRedisForHashObjTest(t)
	original := hashObjSample{Id: 1, Name: "x"}
	original.Deleted = gorm.DeletedAt{Time: time.Now(), Valid: true}
	require.NoError(t, RedisHSetObj("hashobj:deleted", &original, 0))

	var viaHGetObj hashObjSample
	require.NoError(t, RedisHGetObj("hashobj:deleted", &viaHGetObj))
	// 写入端 objectHashData 不落 DeletedAt 字段，回读必须与写端一致保持零值，
	// 两条回填路径行为相同。
	require.False(t, viaHGetObj.Deleted.Valid)

	fields, err := RDB.HGetAll(context.Background(), "hashobj:deleted").Result()
	require.NoError(t, err)
	require.NotContains(t, fields, "Deleted", "写入端不得序列化 DeletedAt")

	var viaApply hashObjSample
	require.NoError(t, ApplyRedisHashToStruct(fields, &viaApply))
	require.Equal(t, viaHGetObj, viaApply)
}

func TestApplyRedisHashToStructRejectsNonPointer(t *testing.T) {
	var target hashObjSample
	err := ApplyRedisHashToStruct(map[string]string{"Id": "1"}, target)
	require.Error(t, err)
	require.Contains(t, err.Error(), "pointer")
}

func TestApplyRedisHashToStructRejectsUnsupportedField(t *testing.T) {
	type unsupported struct {
		Values []string
	}
	var target unsupported
	err := ApplyRedisHashToStruct(map[string]string{"Values": "x"}, &target)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported field type")
}
