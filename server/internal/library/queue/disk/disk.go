// Package disk
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package disk

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

const (
	filePerm  = 0600     // 数据写入权限
	indexFile = ".index" // 消息索引文件
)

type Config struct {
	GroupName     string        // 组群名称
	Path          string        // 数据存放路径
	BatchSize     int64         // 每N条消息同步一次，batchSize和batchTime满足其一就会同步一次
	BatchTime     time.Duration // 每N秒消息同步一次
	SegmentSize   int64         // 每个topic分片数据文件最大字节
	SegmentLimit  int64         // 每个topic最大分片数据文件数量
	Retry         int           // 处理失败后最多再试次数，默认 5
	RetryInterval int           // 首次退避秒数，默认 1，之后按次数指数增加
}

type Queue struct {
	sync.RWMutex
	close  bool
	ticker *time.Ticker
	wg     *sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
	writer *writer
	reader *reader
}

const (
	defaultBatchTime    = time.Second
	defaultBatchSize    = int64(100)
	defaultSegmentSize  = int64(10 * 1024 * 1024)
	defaultSegmentLimit = int64(3000)
)

func New(config *Config) (queue *Queue, err error) {
	if config == nil || config.Path == "" {
		return nil, errors.New("disk queue config path is empty")
	}
	if _, err = os.Stat(config.Path); err != nil {
		return
	}
	// 配置缺省时补齐默认值，避免 time.NewTicker(0) 直接 panic。
	if config.BatchTime <= 0 {
		config.BatchTime = defaultBatchTime
	}
	if config.BatchSize <= 0 {
		config.BatchSize = defaultBatchSize
	}
	if config.SegmentSize <= 0 {
		config.SegmentSize = defaultSegmentSize
	}
	if config.SegmentLimit <= 0 {
		config.SegmentLimit = defaultSegmentLimit
	}
	queue = &Queue{close: false, wg: &sync.WaitGroup{}, writer: &writer{config: config}, reader: &reader{config: config}}
	queue.ticker = time.NewTicker(config.BatchTime)
	queue.ctx, queue.cancel = context.WithCancel(context.TODO())
	err = queue.reader.restore()
	if err != nil {
		queue.ticker.Stop()
		queue.cancel()
		return nil, err
	}
	go queue.sync()
	return
}

// Write data
func (q *Queue) Write(data []byte) error {
	q.Lock()
	defer q.Unlock()
	if q.close {
		return errors.New("closed")
	}
	return q.writer.write(data)
}

// Read data
func (q *Queue) Read() (int64, int64, []byte, error) {
	q.Lock()
	defer q.Unlock()
	if q.close {
		return 0, 0, nil, errors.New("closed")
	}

	index, offset, data, err := q.reader.read()
	if err == io.EOF && (q.writer.file == nil || q.reader.file.Name() != q.writer.file.Name()) {
		_ = q.reader.safeRotate()
	}
	return index, offset, data, err
}

// Commit index and offset
func (q *Queue) Commit(index int64, offset int64) {
	q.Lock()
	defer q.Unlock()
	if q.close {
		return
	}

	ck := &q.reader.checkpoint
	ck.Index, ck.Offset = index, offset
	q.reader.sync()
}

// Close Queue
func (q *Queue) Close() {
	q.Lock()
	if q.close {
		q.Unlock()
		return
	}
	q.close = true
	q.Unlock()

	q.cancel()
	q.wg.Wait()

	q.Lock()
	defer q.Unlock()
	q.ticker.Stop()
	q.writer.close()
	q.reader.close()
}

// sync data
func (q *Queue) sync() {
	q.wg.Add(1)
	defer q.wg.Done()
	for {
		select {
		case <-q.ticker.C:
			q.Lock()
			q.writer.sync()
			q.Unlock()
		case <-q.ctx.Done():
			return
		}
	}
}
