package store

import (
	"fmt"
	"strconv"
	"time"
)

// 章节类型沿用 bgm 语义（EpType）：0 本篇 / 1 特别篇 / 2 OP / 3 ED / 4 PV。
const (
	EpMain  = 0
	EpSP    = 1
	EpOP    = 2
	EpED    = 3
	EpPV    = 4
	EpExtra = 5 // 其它附加内容（CM / Menu / 预告等）
)

// 资源角色（C4）：main 正片 / sp 特别篇 / extra 附加内容。
// ignored（CDs / Scans / 其它）不入库、不展示，文件留在原地。
const (
	RoleMain  = "main"
	RoleSP    = "sp"
	RoleExtra = "extra"
	RoleSub   = "sub" // 外挂字幕
	RoleIgnor = "ignored"
)

// 任务状态（D2）。
const (
	TaskWaiting     = "waiting"
	TaskDownloading = "downloading"
	TaskPaused      = "paused"
	TaskCompleted   = "completed"
	TaskFailed      = "failed"
)

type User struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	IsAdmin   bool      `json:"isAdmin"`
	CreatedAt time.Time `json:"createdAt"`
}

type Series struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Locked bool   `json:"locked"` // 手动编辑过（B3），自动聚类不再改动
	Works  []Work `json:"works,omitempty"`
}

// SourceByName：蜜柑还没有这部番的番剧页，但按名字搜得到发布，更新从那里来。
const SourceByName = "search"

type Work struct {
	ID            int64    `json:"id"`
	SeriesID      int64    `json:"seriesId"`
	SeriesName    string   `json:"seriesName"`
	SortOrder     int      `json:"sortOrder"`
	BgmSubjectID  int64    `json:"bgmSubjectId"`
	AnilistID     int64    `json:"anilistId"`
	TitleCN       string   `json:"titleCn"`
	TitleOrig     string   `json:"titleOrig"`
	TitleRomaji   string   `json:"titleRomaji"`
	CoverURL      string   `json:"coverUrl"`
	BannerURL     string   `json:"bannerUrl"`
	CoverCustom   int64    `json:"coverCustom"`  // 用户上传的海报版本号，0 = 没有
	BannerCustom  int64    `json:"bannerCustom"` // 用户上传的背景图版本号，0 = 没有
	AccentColor   string   `json:"accentColor"`
	Year          int      `json:"year"`
	Season        string   `json:"season"`
	AirDate       string   `json:"airDate"` // 首播日 YYYY-MM-DD
	Weekday       int      `json:"weekday"` // 1=周一 … 7=周日，0=未知
	AirTime       string   `json:"airTime"`
	EpisodesCount int      `json:"episodesCount"`
	Summary       string   `json:"summary"`
	Tags          []string `json:"tags"`
	Rating        float64  `json:"rating"`
	Popularity    int      `json:"popularity"`
	Studio        string   `json:"studio"`
	Format        string   `json:"format"`
	Status        string   `json:"status"`
	SubgroupPref  string   `json:"subgroupPref"`

	TitleAuto        string            `json:"titleAuto"`     // 同步得到的中文主名（D24），改名后仍保留
	TitleOverride    string            `json:"titleOverride"` // B2 手动改名
	MikanID          int64             `json:"mikanId"`
	TmdbID           string            `json:"tmdbId"` // bangumi-data 格式：tv/123、tv/123/season/2、movie/123
	MalID            int64             `json:"malId"`
	AirEnd           string            `json:"airEnd"`
	AutoDownload     bool              `json:"autoDownload"`
	AutoEpFrom       float64           `json:"autoEpFrom"` // 自动下载只管这个集数区间（D5），0 = 不限
	AutoEpTo         float64           `json:"autoEpTo"`
	Excludes         []string          `json:"excludes"`
	SourceState      string            `json:"sourceState"` // '' 未对应 / ok / pending 待确认 / SourceByName
	SourceCandidates []SourceCandidate `json:"sourceCandidates"`
	SourceError      string            `json:"sourceError"`
	ReleasesAt       string            `json:"releasesAt"`
	SyncedAt         string            `json:"syncedAt"`
	EpisodesAt       string            `json:"episodesAt"`

	// 按用户装饰（D26）
	Collection string `json:"collection"` // wish / doing / collect / on_hold / dropped / ''
	Favorite   bool   `json:"favorite"`

	Removed bool `json:"removed"` // 已经移出媒体库
}

// Name 是日志和记录里用的作品名。
func (w *Work) Name() string {
	for _, n := range []string{w.TitleCN, w.TitleOrig} {
		if n != "" {
			return n
		}
	}
	return fmt.Sprintf("#%d", w.ID)
}

// Names 是这部番的各种名字，认集数时用来排除番名里自带的数字。改过显示名的，原来的名字也在里面。
func (w *Work) Names() []string { return []string{w.TitleCN, w.TitleAuto, w.TitleOrig, w.TitleRomaji} }

// SourceCandidate 是「待确认」时给用户挑的蜜柑番剧候选（D25）。
type SourceCandidate struct {
	MikanID int64  `json:"mikanId"`
	Title   string `json:"title"`
}

// 收藏状态（D26），取值与 bgm CollectionType 一一对应：1 想看 / 2 看过 / 3 在看 / 4 搁置 / 5 抛弃。
const (
	ColWish    = "wish"
	ColCollect = "collect"
	ColDoing   = "doing"
	ColOnHold  = "on_hold"
	ColDropped = "dropped"
)

func ValidCollection(s string) bool {
	switch s {
	case "", ColWish, ColCollect, ColDoing, ColOnHold, ColDropped:
		return true
	}
	return false
}

// CollectionName 是界面和日志里用的叫法。
func CollectionName(status string) string {
	switch status {
	case ColWish:
		return "想看"
	case ColCollect:
		return "看过"
	case ColDoing:
		return "在看"
	case ColOnHold:
		return "搁置"
	case ColDropped:
		return "抛弃"
	}
	return "未收藏"
}

type Episode struct {
	ID          int64   `json:"id"`
	WorkID      int64   `json:"workId"`
	Type        int     `json:"type"`
	Sort        float64 `json:"sort"`
	EpNo        float64 `json:"epNo"`
	Title       string  `json:"title"`
	Summary     string  `json:"summary"`
	DurationSec int     `json:"durationSec"`
	AirDate     string  `json:"airDate"` // YYYY-MM-DD，空串=未知
	BgmEpID     int64   `json:"bgmEpId"`
	TitleOrig   string  `json:"titleOrig"`   // 日文原标题（D24：中文缺失时做副标题）
	AirAt       string  `json:"airAt"`       // 精确放送时刻 RFC3339（AniList），空串 = 只有日期
	StillURL    string  `json:"stillUrl"`    // TMDB 剧照原图地址（D22）
	StillCustom int64   `json:"stillCustom"` // 用户上传的剧照版本号，0 = 没有
}

// EpisodeName 是界面和日志里对一集的叫法。
func EpisodeName(typ int, no float64) string {
	n := strconv.FormatFloat(no, 'f', -1, 64)
	switch typ {
	case EpMain:
		return "第 " + n + " 集"
	case EpSP:
		return "SP " + n
	case EpOP:
		return "OP " + n
	case EpED:
		return "ED " + n
	case EpPV:
		return "PV " + n
	}
	return "其他 " + n
}

type Release struct {
	ID          int64   `json:"id"`
	EpisodeID   int64   `json:"episodeId"`
	Subgroup    string  `json:"subgroup"`
	Lang        string  `json:"lang"`
	Resolution  string  `json:"resolution"`
	Codec       string  `json:"codec"`
	Source      string  `json:"source"`
	SizeBytes   int64   `json:"sizeBytes"`
	Magnet      string  `json:"-"`
	TorrentURL  string  `json:"-"`
	PublishedAt string  `json:"publishedAt"`
	IsDefault   bool    `json:"isDefault"`
	Title       string  `json:"title"` // 种子原始标题，只在字幕组弹层里显示（D25）
	Infohash    string  `json:"infohash"`
	Origin      string  `json:"origin"` // mikan / rss:<id> / demo
	FirstSeenAt string  `json:"firstSeenAt"`
	Pack        bool    `json:"pack"`   // 整季合集：挂在起始集上，不进单集的字幕组列表
	EpFrom      float64 `json:"epFrom"` // 合集的集数范围；标题里没写范围时为 0
	EpTo        float64 `json:"epTo"`
	Downloaded  bool    `json:"downloaded"` // 该版本是否已有本地文件
	TaskID      int64   `json:"taskId"`
	TaskStatus  string  `json:"taskStatus"`
	TaskPct     float64 `json:"taskPct"`
}

type File struct {
	ID          int64  `json:"id"`
	WorkID      int64  `json:"workId"`
	EpisodeID   int64  `json:"episodeId"`
	ReleaseID   int64  `json:"releaseId"`
	Role        string `json:"role"`
	Path        string `json:"path"` // 相对归档根目录，用 / 分隔；在根目录外的是绝对路径
	LogicalName string `json:"logicalName"`
	SizeBytes   int64  `json:"sizeBytes"`
	Hash        string `json:"hash"`
	TaskID      int64  `json:"taskId"` // 哪次下载来的；任务可能已经删了，只用来认出同一次下载的字幕

	// 入库时从发布上抄来的，发布删了也还在
	Subgroup   string `json:"subgroup"`
	Lang       string `json:"lang"`
	Resolution string `json:"resolution"`
	Codec      string `json:"codec"`
	Source     string `json:"source"`
	Infohash   string `json:"-"`

	EpConfirmed bool `json:"-"` // 用户确认过是这一集

	ReadOnly bool `json:"readOnly"` // 在归档目录以外的视频目录里：能放，不能删

	AddedAt time.Time `json:"addedAt"`
}

type Task struct {
	ID              int64     `json:"id"`
	WorkID          int64     `json:"workId"`
	EpisodeID       int64     `json:"episodeId"`
	ReleaseID       int64     `json:"releaseId"`
	Downloader      string    `json:"downloader"`
	ExternalID      string    `json:"externalId"`
	SavePath        string    `json:"savePath"`
	Status          string    `json:"status"`
	Progress        float64   `json:"progress"`
	SpeedBps        int64     `json:"speedBps"`
	DownloadedBytes int64     `json:"downloadedBytes"`
	TotalBytes      int64     `json:"totalBytes"`
	Error           string    `json:"error"`
	Files           []string  `json:"files"`
	IsCollection    bool      `json:"isCollection"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	Dismissed       bool      `json:"-"` // 已从任务列表移除，文件还在

	// 展示用冗余字段
	WorkTitle    string  `json:"workTitle"`
	CoverURL     string  `json:"coverUrl"`
	CoverCustom  int64   `json:"-"`
	EpisodeTitle string  `json:"episodeTitle"`
	EpisodeNo    float64 `json:"episodeNo"`
	EpisodeType  int     `json:"episodeType"`
	Subgroup     string  `json:"subgroup"`
	Resolution   string  `json:"resolution"`
	LogicalName  string  `json:"logicalName"`
}

type Progress struct {
	UserID      int64     `json:"userId"`
	WorkID      int64     `json:"workId"`
	EpisodeID   int64     `json:"episodeId"`
	FileID      int64     `json:"fileId"`
	PositionSec float64   `json:"positionSec"`
	DurationSec float64   `json:"durationSec"`
	Finished    bool      `json:"finished"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Partway 是看到一半：下次会从这里接着放（播放页从 1 秒以后才续播）。
func (p *Progress) Partway() bool { return p != nil && !p.Finished && p.PositionSec > 1 }
