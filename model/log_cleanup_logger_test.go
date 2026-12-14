package model

import (
	"bytes"
	"context"
	"log"
	"testing"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// recordingSlowLogger 把所有超过 1ns 的语句都当作慢 SQL 记录，用于捕捉 Trace 输出。
func recordingSlowLogger(buf *bytes.Buffer) gormlogger.Interface {
	return gormlogger.New(
		log.New(buf, "", 0),
		gormlogger.Config{SlowThreshold: time.Nanosecond, LogLevel: gormlogger.Info},
	)
}

// 清理任务的批量删除会展开上千个占位符；GORM 慢 SQL 日志曾把整条语句打印出来，
// 单行可达几十 KB。清理会话必须关闭 Trace，由调用方汇总匹配数/删除数/耗时。
func TestDeleteOldLogDoesNotTraceSlowSQL(t *testing.T) {
	db := openTestDB(t, &Log{})
	previous := LOG_DB
	t.Cleanup(func() { LOG_DB = previous })

	for i := 0; i < 5; i++ {
		if err := db.Create(&Log{CreatedAt: int64(i), Type: 2, Content: "seed"}).Error; err != nil {
			t.Fatalf("seed log %d: %v", i, err)
		}
	}

	var buf bytes.Buffer
	LOG_DB = db.Session(&gorm.Session{Logger: recordingSlowLogger(&buf)})

	// CreatedAt=0 会被 GORM autoCreateTime 覆盖为当前时间，过期集合是 1、2 两行。
	deleted, err := DeleteOldLog(context.Background(), 3, 2)
	if err != nil {
		t.Fatalf("DeleteOldLog: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted=%d, want 2", deleted)
	}
	if buf.Len() != 0 {
		t.Fatalf("cleanup emitted slow SQL trace (%d bytes): %.200s", buf.Len(), buf.String())
	}
}

func TestDeleteLogsByFilterBatchesDoesNotTraceSlowSQL(t *testing.T) {
	db := openTestDB(t, &Log{})
	previous := LOG_DB
	t.Cleanup(func() { LOG_DB = previous })

	for i := 0; i < 5; i++ {
		if err := db.Create(&Log{CreatedAt: int64(i), Type: 2, Content: "seed"}).Error; err != nil {
			t.Fatalf("seed log %d: %v", i, err)
		}
	}

	var buf bytes.Buffer
	LOG_DB = db.Session(&gorm.Session{Logger: recordingSlowLogger(&buf)})

	filter := LogFilter{LogType: 2, EndTimestamp: 3}
	deleted, err := DeleteLogsByFilterBatches(context.Background(), filter, 2, -1)
	if err != nil {
		t.Fatalf("DeleteLogsByFilterBatches: %v", err)
	}
	if deleted != 3 {
		t.Fatalf("deleted=%d, want 3", deleted)
	}
	if buf.Len() != 0 {
		t.Fatalf("cleanup emitted slow SQL trace (%d bytes): %.200s", buf.Len(), buf.String())
	}
}
