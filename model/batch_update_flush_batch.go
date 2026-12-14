package model

// BatchUpdateFlushBatch 是批量刷盘的幂等标记行：一个刷盘周期一个批号，
// 标记行与增量写入在同一事务里提交。重试同一批时先回读批号行，只有读到
// 本批自己的 AttemptToken 才应用增量——「UPDATE 报错但事务已提交」的
// lost-ack 重试因此不会二次入账（多退/多扣）。与 QuotaDataFlushBatch
// 同一模式。
type BatchUpdateFlushBatch struct {
	Id           string `gorm:"primaryKey;size:64"`
	AttemptToken string `gorm:"size:64"`
	CreatedAt    int64  `gorm:"index"`
}

func (BatchUpdateFlushBatch) TableName() string {
	return "batch_update_flush_batches"
}
