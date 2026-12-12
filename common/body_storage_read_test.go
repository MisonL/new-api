package common

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// referenceBodyBytes 是预分配改造前的读取实现（io.ReadAll 从 512B 起倍增），
// 原样保留作差分参照：读取结果、超限判定、错误语义任何一处漂移都会被
// 下面的语料矩阵捕获。
func referenceBodyBytes(reader io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrRequestBodyTooLarge
	}
	return data, nil
}

var benchChineseBody = []byte(`{"model":"m","messages":[` + strings.Repeat(`{"role":"user","content":"这是一段中文语料，包含标点和数字123。`, 4000) + `]}`)

func TestBodyReadPreallocSize(t *testing.T) {
	// 未知长度（分块 / -1 / 0）不预留：谎报 Content-Length 不应换来内存放大。
	require.Zero(t, bodyReadPreallocSize(-1, 1<<20))
	require.Zero(t, bodyReadPreallocSize(0, 1<<20))
	// 超过限幅的声明长度同样按未知处理（客户端谎报时按声明预留是放大攻击面）。
	require.Zero(t, bodyReadPreallocSize(bodyReadPreallocCeil+1, 1<<30))
	require.Zero(t, bodyReadPreallocSize(1<<40, 1<<30))

	// 限幅内：预留量覆盖声明长度，并夹到 maxBytes+1。
	size := bodyReadPreallocSize(1000, 1<<20)
	require.GreaterOrEqual(t, size, 1000)
	require.LessOrEqual(t, size, 1000+bodyReadPreallocSlack)

	size = bodyReadPreallocSize(10000, 5000)
	require.GreaterOrEqual(t, size, 5001)
	require.LessOrEqual(t, size, 5001+bodyReadPreallocSlack)
}

func TestCreateBodyStorageFromReaderMatchesReference(t *testing.T) {
	// 同包其它测试会开启磁盘缓存；这里显式钉住内存路径并在结束后还原。
	previousConfig := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{Path: previousConfig.Path, Enabled: false})
	t.Cleanup(func() { SetDiskCacheConfig(previousConfig) })

	bodies := []string{
		"",
		"x",
		`{"model":"m"}`,
		strings.Repeat("中", 300_000), // ~900KB 三字节 CJK
		strings.Repeat("a", 70_000),
		strings.Repeat("b", 8<<20+4096), // 越过预留限幅
	}
	maxOptions := []int64{1<<20 - 1, 1 << 20, 32 << 20}

	for _, body := range bodies {
		declared := int64(len(body))
		// 声明长度：精确、谎大、谎小、未知（分块）。
		for _, cl := range []int64{declared, declared + 4096, declared - 1, -1} {
			if cl == 0 && declared != 0 {
				cl = 1 // 0 与未知同义，避免与声明 0 混淆
			}
			for _, maxBytes := range maxOptions {
				want, wantErr := referenceBodyBytes(strings.NewReader(body), maxBytes)

				storage, err := CreateBodyStorageFromReader(io.NopCloser(strings.NewReader(body)), cl, maxBytes)
				require.Equal(t, wantErr, err, "body=%d cl=%d max=%d", len(body), cl, maxBytes)
				if wantErr != nil {
					continue
				}
				got, err := io.ReadAll(storage)
				require.NoError(t, err)
				require.Equal(t, len(want), len(got), "body=%d cl=%d max=%d", len(body), cl, maxBytes)
				require.True(t, bytes.Equal(want, got), "payload mismatch body=%d cl=%d max=%d", len(body), cl, maxBytes)
				require.Equal(t, int64(len(want)), storage.Size())
				storage.Close()
			}
		}
	}
}

// 基准：预分配读取 vs io.ReadAll 倍增读取（同一 0.84MB 语料）。
// 只测读取内核，不含存储构造，避免计数器干扰。
func BenchmarkBodyReadPrealloc(b *testing.B) {
	body := benchChineseBody
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	for i := 0; i < b.N; i++ {
		buf := bytes.NewBuffer(make([]byte, 0, bodyReadPreallocSize(int64(len(body)), 1<<20)))
		if _, err := io.Copy(buf, io.LimitReader(bytes.NewReader(body), (1<<20)+1)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBodyReadReadAllReference(b *testing.B) {
	body := benchChineseBody
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	for i := 0; i < b.N; i++ {
		if _, err := io.ReadAll(io.LimitReader(bytes.NewReader(body), (1<<20)+1)); err != nil {
			b.Fatal(err)
		}
	}
}
