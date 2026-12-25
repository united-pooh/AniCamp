package tasks

import (
	"context"
	"errors"
	"fmt"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/store"
)

type BulkResult struct {
	Done    int    `json:"done"`
	Skipped int    `json:"skipped"` // 状态对不上，或任务已经不在了
	Failed  int    `json:"failed"`
	Error   string `json:"error"` // 第一条失败的原因
}

type bulkOp struct {
	run  func(ctx context.Context, id int64) error
	when []downloader.Status // 空 = 什么状态都行
}

func (s *Service) bulkOp(name string) (bulkOp, error) {
	switch name {
	case "pause":
		return bulkOp{s.Pause, []downloader.Status{downloader.StatusWaiting, downloader.StatusDownloading}}, nil
	case "resume":
		return bulkOp{s.Resume, []downloader.Status{downloader.StatusPaused}}, nil
	case "retry":
		return bulkOp{s.Retry, []downloader.Status{downloader.StatusFailed}}, nil
	case "dismiss":
		return bulkOp{run: s.Dismiss}, nil
	case "delete":
		return bulkOp{run: func(ctx context.Context, id int64) error { return s.Remove(ctx, id, true) }}, nil
	}
	return bulkOp{}, fmt.Errorf("不支持的操作：%s", name)
}

func (o bulkOp) fits(t *store.Task) bool {
	for _, st := range o.when {
		if t.Status == string(st) {
			return true
		}
	}
	return len(o.when) == 0
}

// Bulk 对一批任务做同一个操作；单条失败不影响其他的。
func (s *Service) Bulk(ctx context.Context, name string, ids []int64) (BulkResult, error) {
	var res BulkResult
	op, err := s.bulkOp(name)
	if err != nil {
		return res, err
	}
	for _, id := range ids {
		t, err := s.st.GetTask(id)
		if err == nil && !op.fits(t) {
			res.Skipped++
			continue
		}
		if err == nil {
			err = op.run(ctx, id)
		}
		switch {
		case err == nil:
			res.Done++
		case errors.Is(err, store.ErrNotFound):
			res.Skipped++
		default:
			res.Failed++
			if res.Error == "" {
				res.Error = err.Error()
			}
		}
	}
	return res, nil
}
