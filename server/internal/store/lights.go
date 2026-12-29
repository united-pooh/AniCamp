package store

import (
	"encoding/json"
	"time"
)

// 一集现在的状态，一个字母一集。
const (
	LightSeen     = 's' // 看过
	LightPartial  = 'p' // 看到一半
	LightReady    = 'r' // 下好了，还没看
	LightLoading  = 'd' // 下载中
	LightReleased = 'a' // 有字幕组发布，可以下
	LightOther    = 'o' // 选好的字幕组还没发布，别的组有
	LightWaiting  = 'w' // 放送了，还没有字幕组发布
	LightAired    = 'n' // 放送了，还没查过有没有发布
	LightFuture   = 'f' // 还没放送
)

const (
	LightsMax    = 28 // 不超过这么多集就全给
	lightsWide   = 24 // 长番只给一段
	lightsBefore = 6  // 这一段从要看的那集往前几集开始
)

// Lights 是一部番正片各集的状态，按集数排。Cells 的第一个字母是第 From+1 集。
// PlayFile 是现在点播放该放的文件：先接着看到一半的，再从看过的最后一集往后接，后面没有才回到前面跳过的；没有能看的就是 0。
type Lights struct {
	Total    int     `json:"total"`
	From     int     `json:"from"`
	Cells    string  `json:"cells"`
	PlayFile int64   `json:"playFile"`
	PlayEp   float64 `json:"playEp"`
}

func lightsWindow(total, at int) (from, to int) {
	if total <= LightsMax {
		return 0, total
	}
	from = max(0, min(at-lightsBefore, total-lightsWide))
	return from, from + lightsWide
}

type packRange struct {
	group    string
	from, to float64
}

// 合集可能按本季集数写，也可能按跨季的绝对集数（bgm 的排序号）写；没写范围就是全部正片。
func (p packRange) covers(epNo, sort float64) bool {
	in := func(n float64) bool { return n >= p.from && n <= p.to }
	return p.to <= p.from || in(epNo) || in(sort)
}

// Lights 一次算好多部番各集的状态。
func (s *Store) Lights(userID int64, works []Work, at time.Time) (map[int64]Lights, error) {
	out := make(map[int64]Lights, len(works))
	byID := make(map[int64]*Work, len(works))
	ids := make([]int64, 0, len(works))
	for i := range works {
		byID[works[i].ID] = &works[i]
		ids = append(ids, works[i].ID)
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	const in = ` IN (SELECT value FROM json_each(?)) `

	packs := map[int64][]packRange{}
	rows, err := s.db.Query(`SELECT e.work_id, r.subgroup, r.ep_from, r.ep_to FROM episodes e JOIN releases r ON r.episode_id = e.id
		WHERE r.pack = 1 AND e.work_id`+in, string(raw))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var p packRange
		if err := rows.Scan(&id, &p.group, &p.from, &p.to); err != nil {
			rows.Close()
			return nil, err
		}
		packs[id] = append(packs[id], p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	loading := map[int64]bool{}
	busy, err := s.busyWorks(string(raw))
	if err != nil {
		return nil, err
	}
	for _, id := range busy {
		active, err := s.ActiveTasksByEpisode(id)
		if err != nil {
			return nil, err
		}
		for ep := range active {
			loading[ep] = true
		}
	}

	aired := AiredArgs(at)
	rows, err = s.db.Query(`SELECT e.id, e.work_id, e.ep_no, e.sort, e.air_at = '' AND e.air_date = '', `+AiredSQL+`,
		  COALESCE((SELECT f.id FROM files f WHERE f.episode_id = e.id AND f.role = 'main' ORDER BY f.logical_name, f.id LIMIT 1), 0),
		  EXISTS (SELECT 1 FROM releases r WHERE r.episode_id = e.id AND r.pack = 0),
		  EXISTS (SELECT 1 FROM releases r WHERE r.episode_id = e.id AND r.pack = 0 AND r.subgroup = w.subgroup_pref),
		  COALESCE(p.finished, 0), COALESCE(p.position_sec, 0) > 0, COALESCE(p.file_id, 0), COALESCE(p.updated_at, '')
		FROM episodes e JOIN works w ON w.id = e.work_id
		LEFT JOIN progress p ON p.user_id = ? AND p.work_id = e.work_id AND p.episode_id = e.id
		WHERE e.type = 0 AND e.work_id`+in+`ORDER BY e.work_id, e.sort, e.id`,
		append(aired, userID, string(raw))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cells := map[int64][]byte{}
	next := map[int64]int{}        // 看过的最后一集之后
	playAt := map[int64]int{}      // 点播放会放的那一集
	passed := map[int64]bool{}     // 选中的那一集后面还有看过的：有更后面的就换成它
	playedAt := map[int64]string{} // 看到一半的那集最后一次看是什么时候
	for rows.Next() {
		var ep, id, file, lastFile int64
		var epNo, sort float64
		var undated, isAired, released, preferred, finished, played bool
		var updated string
		if err := rows.Scan(&ep, &id, &epNo, &sort, &undated, &isAired, &file, &released, &preferred, &finished, &played, &lastFile, &updated); err != nil {
			return nil, err
		}
		w := byID[id]
		if undated {
			isAired = w.Status != "RELEASING" && w.Status != "NOT_YET_RELEASED"
		}
		wanted := released && (preferred || w.SubgroupPref == "")
		for _, p := range packs[id] {
			if p.covers(epNo, sort) {
				released = true
				wanted = wanted || w.SubgroupPref == "" || p.group == w.SubgroupPref
			}
		}
		var c byte
		switch {
		case finished:
			c = LightSeen
		case file > 0 && played:
			c = LightPartial
		case file > 0:
			c = LightReady
		case loading[ep]:
			c = LightLoading
		case wanted:
			c = LightReleased
		case released:
			c = LightOther
		case !isAired:
			c = LightFuture
		case w.ReleasesAt == "":
			c = LightAired
		default:
			c = LightWaiting
		}
		l := out[id]
		switch {
		case c == LightPartial && updated > playedAt[id]:
			playedAt[id] = updated
			if lastFile > 0 {
				file = lastFile
			}
			l.PlayFile, l.PlayEp = file, epNo
			playAt[id] = len(cells[id])
		case c == LightReady && playedAt[id] == "" && (l.PlayFile == 0 || passed[id]):
			l.PlayFile, l.PlayEp = file, epNo
			playAt[id] = len(cells[id])
			passed[id] = false
		case finished:
			passed[id] = true
		}
		out[id] = l
		cells[id] = append(cells[id], c)
		if finished || c == LightPartial {
			next[id] = len(cells[id])
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, all := range cells {
		l := out[id]
		at := next[id]
		if l.PlayFile > 0 {
			at = playAt[id]
		}
		from, to := lightsWindow(len(all), at)
		l.Total, l.From, l.Cells = len(all), from, string(all[from:to])
		out[id] = l
	}
	return out, nil
}

// busyWorks 返回有未完成下载的作品。ids 是 JSON 数组。
func (s *Store) busyWorks(ids string) ([]int64, error) {
	rows, err := s.db.Query(`SELECT DISTINCT work_id FROM tasks WHERE status IN ('waiting','downloading','paused')
		AND work_id IN (SELECT value FROM json_each(?))`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
