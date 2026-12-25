package people

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

// bgm 官方每周三出一份完整数据包（bangumi/Archive），这个文件指向最新的一份。
const dumpIndexURL = "https://raw.githubusercontent.com/bangumi/Archive/master/aux/latest.json"

type dumpInfo struct {
	URL       string `json:"browser_download_url"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"created_at"`
}

func latestDump(ctx context.Context, hub *netx.Hub, index string) (*dumpInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, index, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := hub.Do(req)
	if err != nil {
		return nil, fmt.Errorf("查询最新数据包：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("查询最新数据包：HTTP %d", resp.StatusCode)
	}
	var d dumpInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		return nil, fmt.Errorf("查询最新数据包：%w", err)
	}
	if d.URL == "" || d.Size <= 0 {
		return nil, errors.New("查询最新数据包：没有下载地址")
	}
	return &d, nil
}

// dumpFiles 是用到的文件，按处理顺序排：先认出动画，再收关系，最后只留有关系的人和角色。
var dumpFiles = []string{
	"subject.jsonlines",
	"subject-persons.jsonlines",
	"subject-characters.jsonlines",
	"person-characters.jsonlines",
	"person.jsonlines",
	"character.jsonlines",
}

var dumpStages = map[string]string{
	"subject.jsonlines":            "动画条目",
	"subject-persons.jsonlines":    "制作人员",
	"subject-characters.jsonlines": "角色",
	"person-characters.jsonlines":  "配音",
	"person.jsonlines":             "人物资料",
	"character.jsonlines":          "角色资料",
}

func dumpEntries(zr *zip.Reader) (files map[string]*zip.File, total int64, err error) {
	files = map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	for _, name := range dumpFiles {
		f := files[name]
		if f == nil {
			return nil, 0, fmt.Errorf("数据包里没有 %s，格式可能变了", name)
		}
		total += int64(f.CompressedSize64)
	}
	return files, total, nil
}

func eachLine[T any](ctx context.Context, f *zip.File, fn func(T) error) error {
	r, err := f.Open()
	if err != nil {
		return fmt.Errorf("读取 %s：%w", f.Name, err)
	}
	defer r.Close()
	dec := json.NewDecoder(r)
	for n := 0; ; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		var v T
		switch err := dec.Decode(&v); {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return fmt.Errorf("读取 %s：%w", f.Name, err)
		}
		if err := fn(v); err != nil {
			return fmt.Errorf("写入 %s：%w", f.Name, err)
		}
	}
}

const subjectAnime = 2

// importDump 把数据包写进一个全新的库文件；中途出错时由调用方删掉它。
func importDump(ctx context.Context, files map[string]*zip.File, dst string, info *dumpInfo, stage func(string)) (err error) {
	// 还没换上去的库坏了就重来，不需要日志和落盘保证
	db, err := open(dst, "_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)", schema)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.sql.SetMaxOpenConns(1)

	now := stamp(time.Now())
	anime, persons, characters := map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
	err = db.batch(func(tx *sql.Tx) error {
		put := func(name, query string, read func(f *zip.File, st *sql.Stmt) error) error {
			stage(dumpStages[name])
			st, err := tx.Prepare(query)
			if err != nil {
				return err
			}
			defer st.Close()
			return read(files[name], st)
		}
		steps := []func() error{
			func() error {
				return put("subject.jsonlines", `INSERT OR REPLACE INTO subjects (id, name, name_cn, date, score) VALUES (?,?,?,?,?)`,
					func(f *zip.File, st *sql.Stmt) error {
						return eachLine(ctx, f, func(s struct {
							ID     int64   `json:"id"`
							Type   int     `json:"type"`
							Name   string  `json:"name"`
							NameCN string  `json:"name_cn"`
							Date   string  `json:"date"`
							Score  float64 `json:"score"`
							NSFW   bool    `json:"nsfw"`
						}) error {
							if s.Type != subjectAnime || s.NSFW {
								return nil
							}
							anime[s.ID] = true
							_, err := st.Exec(s.ID, s.Name, s.NameCN, s.Date, s.Score)
							return err
						})
					})
			},
			func() error {
				return put("subject-persons.jsonlines", `INSERT OR IGNORE INTO staff VALUES (?,?,?)`,
					func(f *zip.File, st *sql.Stmt) error {
						return eachLine(ctx, f, func(s struct {
							Person  int64 `json:"person_id"`
							Subject int64 `json:"subject_id"`
							Job     int   `json:"position"`
						}) error {
							if !anime[s.Subject] || jobRank(s.Job) < 0 {
								return nil
							}
							persons[s.Person] = true
							_, err := st.Exec(s.Subject, s.Person, s.Job)
							return err
						})
					})
			},
			func() error {
				return put("subject-characters.jsonlines", `INSERT OR REPLACE INTO roles VALUES (?,?,?,?)`,
					func(f *zip.File, st *sql.Stmt) error {
						return eachLine(ctx, f, func(s struct {
							Character int64 `json:"character_id"`
							Subject   int64 `json:"subject_id"`
							Role      int   `json:"type"`
							Order     int   `json:"order"`
						}) error {
							if !anime[s.Subject] {
								return nil
							}
							characters[s.Character] = true
							_, err := st.Exec(s.Subject, s.Character, s.Role, s.Order)
							return err
						})
					})
			},
			func() error {
				return put("person-characters.jsonlines", `INSERT OR REPLACE INTO voices VALUES (?,?,?,?)`,
					func(f *zip.File, st *sql.Stmt) error {
						return eachLine(ctx, f, func(s struct {
							Person    int64 `json:"person_id"`
							Subject   int64 `json:"subject_id"`
							Character int64 `json:"character_id"`
							Kind      int   `json:"type"`
						}) error {
							if !anime[s.Subject] {
								return nil
							}
							persons[s.Person], characters[s.Character] = true, true
							_, err := st.Exec(s.Subject, s.Character, s.Person, s.Kind)
							return err
						})
					})
			},
			func() error {
				return put("person.jsonlines", `INSERT OR REPLACE INTO persons (id, name, name_cn, type, collects, search, detail_at) VALUES (?,?,?,?,?,?,?)`,
					func(f *zip.File, st *sql.Stmt) error {
						return eachLine(ctx, f, func(p struct {
							ID       int64  `json:"id"`
							Name     string `json:"name"`
							Type     int    `json:"type"`
							Infobox  string `json:"infobox"`
							Collects int    `json:"collects"`
						}) error {
							if !persons[p.ID] {
								return nil
							}
							cn, alias := parseInfobox(p.Infobox)
							_, err := st.Exec(p.ID, p.Name, cn, p.Type, p.Collects, searchText(append([]string{p.Name, cn}, alias...)...), now)
							return err
						})
					})
			},
			func() error {
				return put("character.jsonlines", `INSERT OR REPLACE INTO characters (id, name, name_cn, detail_at) VALUES (?,?,?,?)`,
					func(f *zip.File, st *sql.Stmt) error {
						return eachLine(ctx, f, func(c struct {
							ID      int64  `json:"id"`
							Name    string `json:"name"`
							Infobox string `json:"infobox"`
						}) error {
							if !characters[c.ID] {
								return nil
							}
							cn, _ := parseInfobox(c.Infobox)
							_, err := st.Exec(c.ID, c.Name, cn, now)
							return err
						})
					})
			},
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}
		if len(anime) == 0 || len(persons) == 0 {
			return errors.New("数据包里没有动画或人物，格式可能变了")
		}
		_, err := tx.Exec(`INSERT INTO meta VALUES ('imported_at', ?), ('dump', ?)`, now, info.Name)
		return err
	})
	if err != nil {
		return err
	}
	stage("整理")
	if _, err := db.sql.Exec(indexes); err != nil {
		return err
	}
	return ctx.Err()
}

// keepImages 把之前从 bgm 取到的图片地址带进新库：数据包里没有图片。
func keepImages(next, old string) error {
	db, err := open(next, "_pragma=journal_mode(OFF)", "")
	if err != nil {
		return err
	}
	defer db.Close()
	db.sql.SetMaxOpenConns(1) // ATTACH 只对当前连接有效
	if _, err := db.sql.Exec(`ATTACH DATABASE ? AS old`, old); err != nil {
		return err
	}
	for _, c := range [][2]string{{"persons", "image"}, {"persons", "image_at"}, {"characters", "image"}, {"subjects", "cover"}} {
		q := fmt.Sprintf(`UPDATE %[1]s SET %[2]s = o.%[2]s FROM old.%[1]s o WHERE o.id = %[1]s.id AND o.%[2]s <> ''`, c[0], c[1])
		if _, err := db.sql.Exec(q); err != nil {
			return fmt.Errorf("保留图片：%w", err)
		}
	}
	return nil
}
