package store

import "time"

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
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Works []Work `json:"works,omitempty"`
}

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
	Followed      bool     `json:"followed"`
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
	Magnet      string  `json:"magnet"`
	TorrentURL  string  `json:"torrentUrl"`
	PublishedAt string  `json:"publishedAt"`
	IsDefault   bool    `json:"isDefault"`
	Downloaded  bool    `json:"downloaded"` // 该版本是否已有本地文件
	TaskID      int64   `json:"taskId"`
	TaskStatus  string  `json:"taskStatus"`
	TaskPct     float64 `json:"taskPct"`
}

type File struct {
	ID          int64     `json:"id"`
	WorkID      int64     `json:"workId"`
	EpisodeID   int64     `json:"episodeId"`
	ReleaseID   int64     `json:"releaseId"`
	Role        string    `json:"role"`
	RelPath     string    `json:"relPath"`
	LogicalName string    `json:"logicalName"`
	SizeBytes   int64     `json:"sizeBytes"`
	Hash        string    `json:"hash"`
	TaskID      int64     `json:"taskId"`
	AddedAt     time.Time `json:"addedAt"`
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

	// 展示用冗余字段
	WorkTitle    string `json:"workTitle"`
	EpisodeTitle string `json:"episodeTitle"`
	EpisodeNo    float64 `json:"episodeNo"`
	EpisodeType  int     `json:"episodeType"`
	Subgroup     string `json:"subgroup"`
	Resolution   string `json:"resolution"`
	LogicalName  string `json:"logicalName"`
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
