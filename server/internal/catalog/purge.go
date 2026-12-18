package catalog

import "github.com/united-pooh/anicamp/server/internal/store"

// PurgeLegacy 清掉切片一的 AniList 英文演示数据（v0.3 决策：清空重建）。
// removeTask 负责删下载器任务、索引和磁盘上的演示文件。返回删除的作品数。
func PurgeLegacy(st *store.Store, removeTask func(taskID int64) error) (int, error) {
	ids, err := st.LegacyWorkIDs()
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	legacy := map[int64]bool{}
	for _, id := range ids {
		legacy[id] = true
	}
	tasks, err := st.ListTasks("")
	if err != nil {
		return 0, err
	}
	for _, t := range tasks {
		if legacy[t.WorkID] {
			if err := removeTask(t.ID); err != nil {
				return 0, err
			}
		}
	}
	for _, id := range ids {
		if err := st.DeleteWork(id); err != nil {
			return 0, err
		}
	}
	return len(ids), st.DeleteEmptySeries()
}
