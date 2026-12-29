package library

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// Report 是盘上的文件和媒体库对照的结果。
type Report struct {
	Checked int       `json:"checked"`
	Moved   int       `json:"moved"` // 换了位置或改了名，已经认回来
	Missing []Missing `json:"missing"`
	Extra   []Extra   `json:"extra"`
	Doubt   []Doubt   `json:"doubt"`
	Offline []string  `json:"offline"` // 没挂上的其他视频目录，这次没查
}

// Missing 在库里、盘上找不到。
type Missing struct {
	FileID      int64  `json:"fileId"`
	WorkID      int64  `json:"workId"`
	WorkTitle   string `json:"workTitle"`
	LogicalName string `json:"logicalName"`
	Path        string `json:"path"`
}

// Extra 在盘上、不在库里。
type Extra struct {
	Path      string `json:"path"` // 写法和 store.File 一样
	SizeBytes int64  `json:"sizeBytes"`
	WorkID    int64  `json:"workId"` // 0 = 认不出是哪部番
	WorkTitle string `json:"workTitle"`
	EpisodeID int64  `json:"episodeId"`
	Episode   string `json:"episode"` // 「第 3 集」；认不出时是空串
	Ready     bool   `json:"ready"`   // 番和集都认出来了，可以直接加
}

// Doubt 是文件名和绑定的集对不上的。
type Doubt struct {
	FileID    int64  `json:"fileId"`
	WorkID    int64  `json:"workId"`
	WorkTitle string `json:"workTitle"`
	Path      string `json:"path"`
	EpisodeID int64  `json:"episodeId"`
	Episode   string `json:"episode"`
	SuggestID int64  `json:"suggestId"`
	Suggest   string `json:"suggest"`
}

// NAS 自己放缩略图、回收站的目录。点开头的目录一律不看。
var systemDirs = []string{"@eaDir", "#recycle", "$RECYCLE.BIN", "lost+found"}

// shelf 是对照时要用的作品资料，章节用到才读。
type shelf struct {
	st       *store.Store
	places   places
	works    map[int64]*store.Work
	names    archive.NameIndex
	dirs     map[string]int64 // 目录 → 作品；几部番共用的目录是 0
	episodes map[int64][]store.Episode
}

func newShelf(st *store.Store, root string, files []store.File) (*shelf, error) {
	p, err := placesOf(st, root)
	if err != nil {
		return nil, err
	}
	works, err := st.ListWorks(store.WorkFilter{Removed: true})
	if err != nil {
		return nil, err
	}
	dirs, err := st.WorkDirs()
	if err != nil {
		return nil, err
	}
	s := &shelf{st: st, places: p, works: map[int64]*store.Work{}, names: archive.NameIndex{}, dirs: dirs, episodes: map[int64][]store.Episode{}}
	for i := range works {
		s.works[works[i].ID] = &works[i]
		if !works[i].Removed {
			s.names.Add(works[i].ID, works[i].Names())
		}
	}
	for _, f := range files {
		dir := path.Dir(f.Path)
		if id, ok := dirs[dir]; ok && id != f.WorkID {
			dirs[dir] = 0
		} else {
			dirs[dir] = f.WorkID
		}
	}
	return s, nil
}

func (s *shelf) list(workID int64) ([]store.Episode, error) {
	if eps, ok := s.episodes[workID]; ok {
		return eps, nil
	}
	eps, err := s.st.ListEpisodes(workID)
	s.episodes[workID] = eps
	return eps, err
}

func (s *shelf) title(workID int64) string {
	if w := s.works[workID]; w != nil {
		return w.Name()
	}
	return ""
}

// workOf 认出文件是哪部番：先看放在谁的目录里，再看文件名和上级目录名写的是谁。
func (s *shelf) workOf(file string) int64 {
	for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if id, ok := s.dirs[dir]; ok && id > 0 {
			return id
		}
	}
	file = s.places.inner(file)
	for part := strings.TrimSuffix(file, path.Ext(file)); part != "." && part != "/"; part = path.Dir(part) {
		if id := s.names.Find(path.Base(part)); id > 0 {
			return id
		}
	}
	return 0
}

// describe 认出文件是哪部番的第几集。workID 不为 0 时番已经定了，只认集。
func (s *shelf) describe(file string, size, workID int64) (Extra, error) {
	x := Extra{Path: file, SizeBytes: size, WorkID: workID}
	if x.WorkID == 0 {
		x.WorkID = s.workOf(file)
	}
	w := s.works[x.WorkID]
	if w == nil || w.Removed {
		x.WorkID = 0
		return x, nil
	}
	x.WorkTitle = w.Name()
	eps, err := s.list(w.ID)
	if err != nil {
		return x, err
	}
	c := archive.Classify(s.places.inner(file), w.Names()...)
	ep := store.MatchEpisode(eps, episodeType(c), episodeNo(c))
	if ep == nil && c.EpisodeNo == 0 {
		ep = onlyMain(eps, episodeType(c)) // 剧场版不写集数
	}
	switch {
	case ep != nil:
		x.EpisodeID, x.Episode, x.Ready = ep.ID, store.EpisodeName(ep.Type, ep.EpNo), true
	case episodeType(c) != store.EpMain: // SP、OP / ED 在章节表里常常没有，加的时候再登记
		x.Episode, x.Ready = store.EpisodeName(episodeType(c), episodeNo(c)), true
	}
	return x, nil
}

func onlyMain(eps []store.Episode, typ int) *store.Episode {
	var only *store.Episode
	for i := range eps {
		if eps[i].Type != store.EpMain {
			continue
		}
		if only != nil {
			return nil
		}
		only = &eps[i]
	}
	if typ != store.EpMain {
		return nil
	}
	return only
}

// Scan 拿盘上的文件和媒体库逐个对照。只改一样东西：换了位置的文件，把新位置记下来。
func Scan(st *store.Store) (*Report, error) {
	root, err := Check(st) // 盘没挂上时不能把整个库都算成丢了
	if err != nil {
		return nil, err
	}
	if _, err := Backfill(st); err != nil {
		return nil, err
	}
	files, err := st.ListFiles()
	if err != nil {
		return nil, err
	}
	s, err := newShelf(st, root, files)
	if err != nil {
		return nil, err
	}
	r := &Report{Missing: []Missing{}, Extra: []Extra{}, Doubt: []Doubt{}, Offline: []string{}}
	known, same, there := map[string]bool{}, map[string]int{}, map[int64]bool{}
	for _, f := range files {
		known[f.Path] = true
		same[f.Hash]++
		_, err := os.Stat(archive.Abs(root, f.Path))
		there[f.ID] = err == nil
	}
	r.Offline = append(r.Offline, s.places.offline(files, there)...)
	var lost []store.File
	for _, f := range files {
		dir := s.places.of(archive.Abs(root, f.Path))
		if slices.Contains(r.Offline, dir) {
			continue // 和归档目录一样，没挂上时不能算丢了
		}
		r.Checked++
		if dir == "" || !there[f.ID] { // 目录从设置里去掉了，里面的也放不了
			lost = append(lost, f)
			continue
		}
		if d, err := s.doubt(f); err != nil {
			return nil, err
		} else if d != nil {
			r.Doubt = append(r.Doubt, *d)
		}
	}
	extra, err := s.unlisted(root, known)
	if err != nil {
		return nil, err
	}
	for _, dir := range s.places.more {
		if slices.Contains(r.Offline, dir) {
			continue
		}
		more, err := s.unlisted(dir, known)
		if err != nil {
			return nil, err
		}
		extra = append(extra, more...)
	}
	inTrash, err := strays(st, root) // 数据库恢复过备份的话，那之后删掉的还在回收站里
	if err != nil {
		return nil, err
	}
	for _, f := range lost {
		twins := same[f.Hash] > 1
		at := findMoved(root, f, extra, twins)
		if back := findMoved(root, f, inTrash, twins); at < 0 && back >= 0 && !f.ReadOnly {
			if err := putBack(archive.Abs(root, inTrash[back].Path), archive.Abs(root, f.Path)); err != nil {
				return nil, err
			}
			inTrash = slices.Delete(inTrash, back, back+1)
			r.Moved++
			continue
		}
		if at < 0 {
			r.Missing = append(r.Missing, Missing{f.ID, f.WorkID, s.title(f.WorkID), f.LogicalName, archive.Abs(root, f.Path)})
			continue
		}
		if err := st.RelocateFile(f.ID, extra[at].Path); err != nil {
			return nil, err
		}
		extra = slices.Delete(extra, at, at+1)
		r.Moved++
	}
	for _, x := range extra {
		if x, err = s.describe(x.Path, x.SizeBytes, 0); err != nil {
			return nil, err
		}
		r.Extra = append(r.Extra, x)
	}
	return r, nil
}

// unlisted 列出一处目录里没登记的视频和字幕。
func (s *shelf) unlisted(top string, known map[string]bool) ([]Extra, error) {
	root := s.places.root
	busy, err := s.downloading(root)
	if err != nil {
		return nil, err
	}
	var out []Extra
	err = filepath.WalkDir(top, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			if full == top {
				return err
			}
			return nil // 个别没有权限的目录跳过
		}
		rel := archive.Rel(root, full)
		if d.IsDir() {
			if full != top && (full == root || strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(d.Name(), ".trickplay") ||
				slices.Contains(systemDirs, d.Name()) || busy[rel]) { // 归档目录可以放在其他视频目录里面，它单独查
				return filepath.SkipDir
			}
			return nil
		}
		if known[rel] || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") || archive.Classify(s.places.inner(rel)).Role == "ignored" {
			return nil
		}
		if _, err := os.Stat(full + ".aria2"); err == nil {
			return nil // aria2 还没下完
		}
		info, err := d.Info()
		if err != nil {
			return nil // 刚被删掉
		}
		out = append(out, Extra{Path: rel, SizeBytes: info.Size()})
		return nil
	})
	return out, err
}

// downloading 是正在下载的目录：里面多半是没下完的文件。
func (s *shelf) downloading(root string) (map[string]bool, error) {
	tasks, err := s.st.ListTasks("")
	if err != nil {
		return nil, err
	}
	busy := map[string]bool{}
	for _, t := range tasks {
		switch t.Status {
		case store.TaskWaiting, store.TaskDownloading, store.TaskPaused:
			busy[archive.Rel(root, t.SavePath)] = true
		}
	}
	return busy, nil
}

// findMoved 在没登记的文件里找 f，返回下标；大小先对上才去读内容。
// 几个登记过的视频内容一样时（twins），光看内容分不清是哪一集，名字也没变的才认。
func findMoved(root string, f store.File, extra []Extra, twins bool) int {
	if !hasFingerprint(f.Hash) || f.SizeBytes == 0 {
		return -1
	}
	first := -1
	for i, x := range extra {
		if x.SizeBytes != f.SizeBytes {
			continue
		}
		if _, sum, err := Fingerprint(archive.Abs(root, x.Path)); err != nil || sum != f.Hash {
			continue
		}
		if path.Base(x.Path) == path.Base(f.Path) {
			return i
		}
		if first < 0 && !twins {
			first = i
		}
	}
	return first
}

// doubt 判断文件是不是绑错了集：文件名写的是这部番的另一集。
// 对不上任何一集的（跨季的绝对集数）不算，用户确认过的不再问。
func (s *shelf) doubt(f store.File) (*Doubt, error) {
	w := s.works[f.WorkID]
	if w == nil || w.Removed || f.EpConfirmed || (f.Role != store.RoleMain && f.Role != store.RoleSub) {
		return nil, nil
	}
	eps, err := s.list(f.WorkID)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(eps, func(e store.Episode) bool { return e.ID == f.EpisodeID })
	c := archive.Classify(s.places.inner(f.Path), w.Names()...)
	should := store.MatchEpisode(eps, store.EpMain, c.EpisodeNo)
	if should == nil || at < 0 || should.ID == f.EpisodeID || eps[at].EpNo == c.EpisodeNo || eps[at].Sort == c.EpisodeNo {
		return nil, nil
	}
	return &Doubt{f.ID, f.WorkID, w.Name(), f.Path, f.EpisodeID, store.EpisodeName(eps[at].Type, eps[at].EpNo),
		should.ID, store.EpisodeName(should.Type, should.EpNo)}, nil
}

// Guess 按指定的番，重新认一遍某个目录里没登记的文件各是第几集。
func Guess(st *store.Store, dir string, workID int64) ([]Extra, error) {
	root, err := Check(st)
	if err != nil {
		return nil, err
	}
	files, err := st.ListFiles()
	if err != nil {
		return nil, err
	}
	s, err := newShelf(st, root, files)
	if err != nil {
		return nil, err
	}
	top := s.places.of(archive.Abs(root, dir))
	if top == "" {
		return nil, errors.New("目录不在归档目录里，也不在其他视频目录里")
	}
	if s.works[workID] == nil {
		return nil, errors.New("没有这部作品")
	}
	known := map[string]bool{}
	for _, f := range files {
		known[f.Path] = true
	}
	all, err := s.unlisted(top, known)
	if err != nil {
		return nil, err
	}
	out := []Extra{}
	for _, x := range all {
		if path.Dir(x.Path) != dir {
			continue
		}
		if x, err = s.describe(x.Path, x.SizeBytes, workID); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// Pick 是用户要加进媒体库的一个文件。EpisodeID 为 0 时按文件名认。
type Pick struct {
	Path      string `json:"path"`
	WorkID    int64  `json:"workId"`
	EpisodeID int64  `json:"episodeId"`
}

// Adopt 把盘上已有的文件登记进媒体库，文件不动。
func Adopt(st *store.Store, p Pick) (*store.File, error) {
	root, err := Check(st)
	if err != nil {
		return nil, err
	}
	full := archive.Abs(root, path.Clean(p.Path))
	rel := archive.Rel(root, full)
	at, err := placesOf(st, root)
	if err != nil {
		return nil, err
	}
	if at.of(full) == "" || archive.Within(MetaDir(root), full) {
		return nil, errors.New("文件不在归档目录里，也不在其他视频目录里")
	}
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("找不到文件 %s", p.Path)
	}
	w, err := st.GetWork(p.WorkID)
	if err != nil {
		return nil, errors.New("没有这部作品")
	}
	files, err := st.ListFiles()
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(files, func(f store.File) bool { return f.Path == rel }) {
		return nil, fmt.Errorf("%s 已经在媒体库里了", path.Base(rel))
	}
	eps, err := st.ListEpisodes(w.ID)
	if err != nil {
		return nil, err
	}
	c := archive.Classify(at.inner(rel), w.Names()...)
	if c.Role == "ignored" {
		return nil, fmt.Errorf("%s 不是视频，也不是能用的字幕", path.Base(rel))
	}
	var ep *store.Episode
	if p.EpisodeID > 0 {
		at := slices.IndexFunc(eps, func(e store.Episode) bool { return e.ID == p.EpisodeID })
		if at < 0 {
			return nil, errors.New("剧集不属于这部作品")
		}
		ep = &eps[at]
	} else if episodeType(c) == store.EpMain {
		if ep = store.MatchEpisode(eps, store.EpMain, c.EpisodeNo); ep == nil && c.EpisodeNo == 0 {
			ep = onlyMain(eps, store.EpMain)
		}
		if ep == nil {
			return nil, fmt.Errorf("认不出 %s 是第几集", path.Base(rel))
		}
	} else if ep, err = EpisodeFor(st, w.ID, eps, c); err != nil {
		return nil, err
	}
	size, sum, err := Fingerprint(full)
	if err != nil {
		return nil, err
	}
	role := Role(ep, c.Role)
	f := &store.File{WorkID: w.ID, EpisodeID: ep.ID, Role: role, Path: rel, LogicalName: LogicalName(w, ep, role), SizeBytes: size, Hash: sum}
	describeVersion(f, w)
	if f.ID, err = st.InsertFile(f); err != nil {
		return nil, err
	}
	if p.EpisodeID > 0 { // 用户自己选的，以后不再怀疑
		err = st.UpdateFileBinding(f.ID, ep.ID, role, f.LogicalName)
	}
	return f, err
}

// describeVersion 从文件名认字幕组、画质；文件名里没写的，看上一级目录名。
func describeVersion(f *store.File, w *store.Work) {
	stem := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
	for _, title := range []string{stem, path.Base(path.Dir(f.Path))} {
		p := source.ParseTitle(title, w.Names()...)
		for _, v := range []struct {
			to   *string
			from string
		}{{&f.Subgroup, p.Subgroup}, {&f.Lang, p.Lang}, {&f.Resolution, p.Resolution}, {&f.Codec, p.Codec}, {&f.Source, p.Source}} {
			if *v.to == "" {
				*v.to = v.from
			}
		}
	}
}

// Backfill 给以前登记的文件补上校验值，返回补了几个；盘上找不到的跳过。
func Backfill(st *store.Store) (n int, err error) {
	root, err := Check(st)
	if err != nil {
		return 0, err
	}
	files, err := st.ListFiles()
	if err != nil {
		return 0, err
	}
	for _, f := range files {
		if hasFingerprint(f.Hash) {
			continue
		}
		size, sum, err := Fingerprint(archive.Abs(root, f.Path))
		if err != nil {
			continue
		}
		if err := st.SetFileHash(f.ID, size, sum); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
