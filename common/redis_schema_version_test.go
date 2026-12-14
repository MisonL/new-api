package common

import (
	"context"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

type schemaVersionProbe struct {
	Id            int    `json:"id"`
	Name          string `json:"name"`
	SchemaVersion int64  `json:"-"`
}

func useSchemaVersionProbeRedis(t *testing.T) *redis.Client {
	t.Helper()
	server, err := miniredis.Run()
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousRDB := RDB
	RDB = client
	t.Cleanup(func() {
		_ = client.Close()
		server.Close()
		RDB = previousRDB
	})
	return client
}

// 带版本保护的写入必须把版本号一起推进。若把「只在哈希存在时写入」当成
// 默认分支，版本号就会停在旧值：之后读库回填读到提交前的旧行时，「版本
// 不比缓存旧」会被当作有效快照整体重建，把刚写进去的字段回滚到旧值。
func TestRedisHSetObjV2AdvancesSchemaVersionOnRewrite(t *testing.T) {
	client := useSchemaVersionProbeRedis(t)
	ctx := context.Background()

	require.NoError(t, RedisHSetObjV2("probe", &schemaVersionProbe{Id: 1, Name: "first", SchemaVersion: 1}, time.Minute, nil, true, true, ""))
	stored, err := client.HGet(ctx, "probe", "SchemaVersion").Result()
	require.NoError(t, err)
	require.Equal(t, "1", stored)

	require.NoError(t, RedisHSetObjV2("probe", &schemaVersionProbe{Id: 1, Name: "second", SchemaVersion: 2}, time.Minute, nil, true, true, ""))
	stored, err = client.HGet(ctx, "probe", "SchemaVersion").Result()
	require.NoError(t, err)
	require.Equal(t, "2", stored, "the rewrite must carry its own schema version")

	// 同版本的再次写入同样必须保留该版本（回填读库与建缓存之间没有权威写入）。
	require.NoError(t, RedisHSetObjV2("probe", &schemaVersionProbe{Id: 1, Name: "third", SchemaVersion: 2}, time.Minute, nil, true, true, ""))
	stored, err = client.HGet(ctx, "probe", "SchemaVersion").Result()
	require.NoError(t, err)
	require.Equal(t, "2", stored)
}

// 更旧的快照只补缺失字段，并且不得回退版本号与已有字段。
func TestRedisHSetObjV2OlderSnapshotDoesNotOverwrite(t *testing.T) {
	client := useSchemaVersionProbeRedis(t)
	ctx := context.Background()

	require.NoError(t, RedisHSetObjV2("probe", &schemaVersionProbe{Id: 1, Name: "new", SchemaVersion: 3}, time.Minute, nil, true, true, ""))
	require.NoError(t, RedisHSetObjV2("probe", &schemaVersionProbe{Id: 1, Name: "old", SchemaVersion: 1}, time.Minute, nil, true, true, ""))

	name, err := client.HGet(ctx, "probe", "Name").Result()
	require.NoError(t, err)
	require.Equal(t, "new", name)
	stored, err := client.HGet(ctx, "probe", "SchemaVersion").Result()
	require.NoError(t, err)
	require.Equal(t, "3", stored)
}
