// Package people 管声优和制作人员（B1）：谁在哪部动画里配了谁、担任什么职位。
//
// 数据单独放在 people.db：主库只有一个连接，大批量导入会让所有页面排队；
// 这里的内容丢了可以重新导入，所以也不进备份。
package people

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("没有这个人")

type DB struct {
	sql  *sql.DB
	path string
}

const schema = `
CREATE TABLE IF NOT EXISTS subjects (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL DEFAULT '',
  name_cn    TEXT NOT NULL DEFAULT '',
  date       TEXT NOT NULL DEFAULT '',
  score      REAL NOT NULL DEFAULT 0,
  cover      TEXT NOT NULL DEFAULT '',
  credits_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS persons (
  id           INTEGER PRIMARY KEY,
  name         TEXT NOT NULL DEFAULT '',
  name_cn      TEXT NOT NULL DEFAULT '',
  type         INTEGER NOT NULL DEFAULT 1,
  collects     INTEGER NOT NULL DEFAULT 0,
  image        TEXT NOT NULL DEFAULT '',
  search       TEXT NOT NULL DEFAULT '',
  refreshed_at TEXT NOT NULL DEFAULT '',
  detail_at    TEXT NOT NULL DEFAULT '',
  image_at     TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS characters (
  id        INTEGER PRIMARY KEY,
  name      TEXT NOT NULL DEFAULT '',
  name_cn   TEXT NOT NULL DEFAULT '',
  image     TEXT NOT NULL DEFAULT '',
  detail_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS roles (
  subject_id   INTEGER NOT NULL,
  character_id INTEGER NOT NULL,
  role         INTEGER NOT NULL DEFAULT 0,
  ord          INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (subject_id, character_id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS voices (
  subject_id   INTEGER NOT NULL,
  character_id INTEGER NOT NULL,
  person_id    INTEGER NOT NULL,
  kind         INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (subject_id, character_id, person_id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS staff (
  subject_id INTEGER NOT NULL,
  person_id  INTEGER NOT NULL,
  job        INTEGER NOT NULL,
  PRIMARY KEY (subject_id, person_id, job)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
`

const indexes = `
CREATE INDEX IF NOT EXISTS idx_voices_person ON voices(person_id, kind);
CREATE INDEX IF NOT EXISTS idx_staff_person ON staff(person_id, job);
CREATE INDEX IF NOT EXISTS idx_persons_collects ON persons(collects DESC, id);
`

func Open(path string) (*DB, error) {
	return open(path, "_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", schema+indexes)
}

func open(path, pragmas, ddl string) (*DB, error) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_txlock=immediate&_pragma=busy_timeout(10000)&%s", path, pragmas))
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ddl); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{sql: db, path: path}, nil
}

func (d *DB) Close() error { return d.sql.Close() }

func (d *DB) meta(key string) string {
	var v string
	_ = d.sql.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	return v
}

func (d *DB) batch(fn func(tx *sql.Tx) error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ---- 写入 ----

type Subject struct {
	ID     int64
	Name   string
	NameCN string
	Date   string
	Score  float64
	Cover  string
}

type Character struct {
	ID     int64
	Name   string
	NameCN string
	Image  string
}

// PersonIn 里的空值表示「这次没拿到」，不会盖掉已有的。
type PersonIn struct {
	ID       int64
	Name     string
	NameCN   string
	Type     int // 1 个人 / 2 公司 / 3 组合
	Collects int
	Image    string
	Aliases  []string
}

type VoiceIn struct {
	Person    PersonIn
	Kind      int
	KindKnown bool // bgm 接口不返回配音类型，这时为 false
}

type CastIn struct {
	Character Character
	Role      int
	Order     int
	Voices    []VoiceIn
}

type StaffIn struct {
	Person PersonIn
	Job    int
}

type SubjectCredits struct {
	Subject Subject
	Cast    []CastIn
	Staff   []StaffIn
}

type PersonVoice struct {
	Subject   Subject
	Character Character
	Role      int
}

type PersonStaff struct {
	Subject Subject
	Job     int
}

type PersonCredits struct {
	Person PersonIn
	Voices []PersonVoice
	Staff  []PersonStaff
}

const keep = `CASE WHEN excluded.%[1]s <> '' THEN excluded.%[1]s ELSE %[1]s END`

func keepText(cols ...string) string {
	var out []string
	for _, c := range cols {
		out = append(out, c+" = "+fmt.Sprintf(keep, c))
	}
	return strings.Join(out, ", ")
}

func putSubject(tx *sql.Tx, s Subject) error {
	_, err := tx.Exec(`INSERT INTO subjects (id, name, name_cn, date, score, cover) VALUES (?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET `+keepText("name", "name_cn", "date", "cover")+`,
		  score = CASE WHEN excluded.score > 0 THEN excluded.score ELSE score END`,
		s.ID, s.Name, s.NameCN, s.Date, s.Score, s.Cover)
	return err
}

func putCharacter(tx *sql.Tx, c Character) error {
	_, err := tx.Exec(`INSERT INTO characters (id, name, name_cn, image) VALUES (?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET `+keepText("name", "name_cn", "image"), c.ID, c.Name, c.NameCN, c.Image)
	return err
}

// putPerson 写入演职员表里带出来的人：只有名字和头像，不动收藏数和搜索文本。
func putPerson(tx *sql.Tx, p PersonIn) error {
	_, err := tx.Exec(`INSERT INTO persons (id, name, name_cn, type, image, search) VALUES (?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET `+keepText("name", "name_cn", "image")+`,
		  type = CASE WHEN excluded.type > 0 THEN excluded.type ELSE type END`,
		p.ID, p.Name, p.NameCN, p.Type, p.Image, searchText(p.Name, p.NameCN))
	return err
}

func putPersonDetail(tx *sql.Tx, p PersonIn, at string) error {
	if err := putPerson(tx, p); err != nil {
		return err
	}
	var name, cn string
	if err := tx.QueryRow(`SELECT name, name_cn FROM persons WHERE id = ?`, p.ID).Scan(&name, &cn); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE persons SET detail_at = ?,
		  collects = CASE WHEN ? > 0 THEN ? ELSE collects END,
		  search = CASE WHEN ? THEN ? ELSE search END WHERE id = ?`,
		at, p.Collects, p.Collects, len(p.Aliases) > 0, searchText(append([]string{name, cn}, p.Aliases...)...), p.ID)
	return err
}

type voiceKey struct{ subject, character, person int64 }

func voiceKinds(tx *sql.Tx, where string, id int64) (map[voiceKey]int, error) {
	rows, err := tx.Query(`SELECT subject_id, character_id, person_id, kind FROM voices WHERE `+where, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[voiceKey]int{}
	for rows.Next() {
		var k voiceKey
		var kind int
		if err := rows.Scan(&k.subject, &k.character, &k.person, &kind); err != nil {
			return nil, err
		}
		out[k] = kind
	}
	return out, rows.Err()
}

// guessKind 给接口里新出现的配音定类型：以往只做译制的人算同一种译制，其余算原版。
func guessKind(tx *sql.Tx, person int64) (int, error) {
	rows, err := tx.Query(`SELECT kind FROM voices WHERE person_id = ? GROUP BY kind ORDER BY COUNT(*) DESC, kind`, person)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	best, seen := 0, false
	for rows.Next() {
		var kind int
		if err := rows.Scan(&kind); err != nil {
			return 0, err
		}
		if original(kind) {
			return 0, nil
		}
		if !seen {
			best, seen = kind, true
		}
	}
	return best, rows.Err()
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// SaveSubjectCredits 用刚取到的演职员表整组替换一部作品的。
func (d *DB) SaveSubjectCredits(c SubjectCredits, at time.Time) error {
	return d.batch(func(tx *sql.Tx) error {
		id := c.Subject.ID
		if err := putSubject(tx, c.Subject); err != nil {
			return err
		}
		known, err := voiceKinds(tx, `subject_id = ?`, id)
		if err != nil {
			return err
		}
		// 先定好类型再删旧的：判断要用到以往的记录
		kinds := map[voiceKey]int{}
		for _, r := range c.Cast {
			for _, v := range r.Voices {
				k := voiceKey{id, r.Character.ID, v.Person.ID}
				kind, ok := known[k]
				if v.KindKnown {
					kind = v.Kind
				} else if !ok {
					if kind, err = guessKind(tx, v.Person.ID); err != nil {
						return err
					}
				}
				kinds[k] = kind
			}
		}
		for _, table := range []string{"roles", "voices", "staff"} {
			if _, err := tx.Exec(`DELETE FROM `+table+` WHERE subject_id = ?`, id); err != nil {
				return err
			}
		}
		for _, r := range c.Cast {
			if err := putCharacter(tx, r.Character); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR REPLACE INTO roles VALUES (?,?,?,?)`, id, r.Character.ID, r.Role, r.Order); err != nil {
				return err
			}
			for _, v := range r.Voices {
				if err := putPerson(tx, v.Person); err != nil {
					return err
				}
				k := voiceKey{id, r.Character.ID, v.Person.ID}
				if _, err := tx.Exec(`INSERT OR REPLACE INTO voices VALUES (?,?,?,?)`, id, k.character, k.person, kinds[k]); err != nil {
					return err
				}
			}
		}
		for _, s := range c.Staff {
			if err := putPerson(tx, s.Person); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO staff VALUES (?,?,?)`, id, s.Person.ID, s.Job); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`UPDATE subjects SET credits_at = ? WHERE id = ?`, stamp(at), id)
		return err
	})
}

// SavePerson 用刚取到的参与作品整组替换一个人的。
func (d *DB) SavePerson(c PersonCredits, at time.Time) error {
	return d.batch(func(tx *sql.Tx) error {
		id := c.Person.ID
		if err := putPersonDetail(tx, c.Person, stamp(at)); err != nil {
			return err
		}
		known, err := voiceKinds(tx, `person_id = ?`, id)
		if err != nil {
			return err
		}
		guess, err := guessKind(tx, id)
		if err != nil {
			return err
		}
		for _, table := range []string{"voices", "staff"} {
			if _, err := tx.Exec(`DELETE FROM `+table+` WHERE person_id = ?`, id); err != nil {
				return err
			}
		}
		for _, v := range c.Voices {
			if err := putSubject(tx, v.Subject); err != nil {
				return err
			}
			if err := putCharacter(tx, v.Character); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO roles VALUES (?,?,?,1000)
				ON CONFLICT DO UPDATE SET role = CASE WHEN excluded.role > 0 THEN excluded.role ELSE role END`,
				v.Subject.ID, v.Character.ID, v.Role); err != nil {
				return err
			}
			kind, ok := known[voiceKey{v.Subject.ID, v.Character.ID, id}]
			if !ok {
				kind = guess
			}
			if _, err := tx.Exec(`INSERT OR REPLACE INTO voices VALUES (?,?,?,?)`, v.Subject.ID, v.Character.ID, id, kind); err != nil {
				return err
			}
		}
		for _, s := range c.Staff {
			if err := putSubject(tx, s.Subject); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO staff VALUES (?,?,?)`, s.Subject.ID, id, s.Job); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`UPDATE persons SET refreshed_at = ? WHERE id = ?`, stamp(at), id)
		return err
	})
}

// SavePersonDetail 记下单独查到的资料：中文名、别名、收藏数、头像。
func (d *DB) SavePersonDetail(p PersonIn, at time.Time) error {
	return d.batch(func(tx *sql.Tx) error {
		if err := putPersonDetail(tx, p, stamp(at)); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE persons SET image_at = ? WHERE id = ?`, stamp(at), p.ID)
		return err
	})
}

func (d *DB) SaveCharacterDetail(c Character, at time.Time) error {
	return d.batch(func(tx *sql.Tx) error {
		if err := putCharacter(tx, c); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE characters SET detail_at = ? WHERE id = ?`, stamp(at), c.ID)
		return err
	})
}

// unnamed 是一部作品里还没查过中文名的人，以及主角和配角。
func (d *DB) unnamed(subjectID int64) (persons, characters []int64, err error) {
	persons, err = d.ids(`SELECT id FROM persons WHERE detail_at = '' AND id IN
		(SELECT person_id FROM staff WHERE subject_id = ?1 UNION SELECT person_id FROM voices WHERE subject_id = ?1)`, subjectID)
	if err != nil {
		return nil, nil, err
	}
	characters, err = d.ids(`SELECT c.id FROM characters c JOIN roles r ON r.character_id = c.id
		WHERE c.detail_at = '' AND r.subject_id = ?1 AND r.role IN (1, 2)`, subjectID)
	return persons, characters, err
}

func (d *DB) ids(query string, args ...any) ([]int64, error) {
	rows, err := d.sql.Query(query, args...)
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

// creditsAt 是各作品上次从 bgm 取演职员的时间，没取过的不在里面。
func (d *DB) creditsAt() (map[int64]time.Time, error) {
	rows, err := d.sql.Query(`SELECT id, credits_at FROM subjects WHERE credits_at <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var id int64
		var at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id], _ = time.Parse(time.RFC3339, at)
	}
	return out, rows.Err()
}

func (d *DB) image(person int64) (url string, looked bool, err error) {
	var refreshed, at string
	err = d.sql.QueryRow(`SELECT image, refreshed_at, image_at FROM persons WHERE id = ?`, person).Scan(&url, &refreshed, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrNotFound
	}
	return url, refreshed != "" || at != "", err
}

// ---- 作品页：制作人员与声优 ----

type StaffItem struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Jobs    []string `json:"jobs"`
	Image   string   `json:"image"`
	Company bool     `json:"company"`
}

type VoiceItem struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type CastItem struct {
	ID     int64       `json:"id"`
	Name   string      `json:"name"`
	Role   string      `json:"role"`
	Image  string      `json:"image"`
	Voices []VoiceItem `json:"voices"`
}

type Credits struct {
	Staff []StaffItem `json:"staff"`
	Cast  []CastItem  `json:"cast"`

	fetchedAt time.Time // 上次从 bgm 取的时间，只有数据包的为零
}

// 群众角色可能有上百个，作品页只列前面这些。
const maxCast = 40

func display(cn, orig string) string {
	if cn != "" {
		return cn
	}
	return orig
}

// Credits 是一部作品的制作人员和角色；声优只给原版的。
func (d *DB) Credits(subjectID int64) (*Credits, error) {
	out := &Credits{Staff: []StaffItem{}, Cast: []CastItem{}}
	var fetched string
	if err := d.sql.QueryRow(`SELECT credits_at FROM subjects WHERE id = ?`, subjectID).Scan(&fetched); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	out.fetchedAt, _ = time.Parse(time.RFC3339, fetched)

	rows, err := d.sql.Query(`SELECT p.id, p.name, p.name_cn, p.image, `+isCompany+`, s.job
		FROM staff s JOIN persons p ON p.id = s.person_id WHERE s.subject_id = ? ORDER BY p.collects DESC, p.id`, subjectID)
	if err != nil {
		return nil, err
	}
	type staffRow struct {
		StaffItem
		job int
	}
	var staff []staffRow
	for rows.Next() {
		var r staffRow
		var orig, cn string
		if err := rows.Scan(&r.ID, &orig, &cn, &r.Image, &r.Company, &r.job); err != nil {
			rows.Close()
			return nil, err
		}
		r.Name = display(cn, orig)
		staff = append(staff, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(staff, func(a, b staffRow) int { return cmp.Compare(jobRank(a.job), jobRank(b.job)) })
	at := map[int64]int{}
	for _, r := range staff {
		i, ok := at[r.ID]
		if !ok {
			i = len(out.Staff)
			at[r.ID] = i
			out.Staff = append(out.Staff, r.StaffItem)
		}
		out.Staff[i].Jobs = append(out.Staff[i].Jobs, Jobs[jobRank(r.job)].Name)
	}

	rows, err = d.sql.Query(`SELECT c.id, c.name, c.name_cn, c.image, r.role
		FROM roles r JOIN characters c ON c.id = r.character_id WHERE r.subject_id = ?
		ORDER BY CASE r.role WHEN 0 THEN 99 ELSE r.role END, r.ord, c.id LIMIT ?`, subjectID, maxCast)
	if err != nil {
		return nil, err
	}
	castAt := map[int64]int{}
	for rows.Next() {
		it := CastItem{Voices: []VoiceItem{}}
		var orig, cn string
		var role int
		if err := rows.Scan(&it.ID, &orig, &cn, &it.Image, &role); err != nil {
			rows.Close()
			return nil, err
		}
		it.Name, it.Role = display(cn, orig), roleName(role)
		castAt[it.ID] = len(out.Cast)
		out.Cast = append(out.Cast, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = d.sql.Query(`SELECT v.character_id, v.kind, p.id, p.name, p.name_cn
		FROM voices v JOIN persons p ON p.id = v.person_id WHERE v.subject_id = ? ORDER BY p.collects DESC, p.id`, subjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var char int64
		var kind int
		var v VoiceItem
		var orig, cn string
		if err := rows.Scan(&char, &kind, &v.ID, &orig, &cn); err != nil {
			return nil, err
		}
		i, ok := castAt[char]
		if !ok || !original(kind) {
			continue
		}
		v.Name = display(cn, orig)
		out.Cast[i].Voices = append(out.Cast[i].Voices, v)
	}
	return out, rows.Err()
}

// ---- 人物页 ----

type WorkItem struct {
	BgmID  int64    `json:"bgmId"`
	WorkID int64    `json:"workId"` // 库里的作品编号，0 = 不在库里（由 API 层填）
	Title  string   `json:"title"`
	Date   string   `json:"date"`
	Score  float64  `json:"score"`
	Cover  string   `json:"cover"`
	Role   string   `json:"role,omitempty"`
	Kind   string   `json:"kind,omitempty"` // 译制配音的种类，原版为空
	Jobs   []string `json:"jobs,omitempty"`

	role int
}

type CharacterItem struct {
	ID    int64      `json:"id"`
	Name  string     `json:"name"`
	Image string     `json:"image"`
	Works []WorkItem `json:"works"`
}

type Person struct {
	ID         int64           `json:"id"`
	Name       string          `json:"name"`
	NameOrig   string          `json:"nameOrig"`
	Company    bool            `json:"company"`
	Image      string          `json:"image"`
	Characters []CharacterItem `json:"characters"`
	Works      []WorkItem      `json:"works"`

	refreshedAt time.Time
}

func (d *DB) Person(id int64) (*Person, error) {
	p := &Person{ID: id, Characters: []CharacterItem{}, Works: []WorkItem{}}
	var orig, cn, at string
	err := d.sql.QueryRow(`SELECT p.name, p.name_cn, `+isCompany+`, p.image, p.refreshed_at FROM persons p WHERE p.id = ?`, id).
		Scan(&orig, &cn, &p.Company, &p.Image, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Name = display(cn, orig)
	if orig != p.Name {
		p.NameOrig = orig
	}
	p.refreshedAt, _ = time.Parse(time.RFC3339, at)

	rows, err := d.sql.Query(`SELECT c.id, c.name, c.name_cn, c.image, v.kind, COALESCE(r.role, 0),
		  s.id, s.name, s.name_cn, s.date, s.score, s.cover
		FROM voices v JOIN characters c ON c.id = v.character_id JOIN subjects s ON s.id = v.subject_id
		LEFT JOIN roles r ON r.subject_id = v.subject_id AND r.character_id = v.character_id
		WHERE v.person_id = ?`, id)
	if err != nil {
		return nil, err
	}
	at2 := map[int64]int{}
	for rows.Next() {
		var c CharacterItem
		var w WorkItem
		var cOrig, cCN, wOrig, wCN string
		var kind int
		if err := rows.Scan(&c.ID, &cOrig, &cCN, &c.Image, &kind, &w.role, &w.BgmID, &wOrig, &wCN, &w.Date, &w.Score, &w.Cover); err != nil {
			rows.Close()
			return nil, err
		}
		w.Title, w.Role, w.Kind = display(wCN, wOrig), roleName(w.role), kindNames[kind]
		i, ok := at2[c.ID]
		if !ok {
			i = len(p.Characters)
			at2[c.ID] = i
			c.Name = display(cCN, cOrig)
			p.Characters = append(p.Characters, c)
		}
		p.Characters[i].Works = append(p.Characters[i].Works, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = d.sql.Query(`SELECT st.job, s.id, s.name, s.name_cn, s.date, s.score, s.cover
		FROM staff st JOIN subjects s ON s.id = st.subject_id WHERE st.person_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type jobs struct {
		WorkItem
		codes []int
	}
	byWork := map[int64]*jobs{}
	var order []*jobs
	for rows.Next() {
		var job int
		var w WorkItem
		var wOrig, wCN string
		if err := rows.Scan(&job, &w.BgmID, &wOrig, &wCN, &w.Date, &w.Score, &w.Cover); err != nil {
			return nil, err
		}
		j := byWork[w.BgmID]
		if j == nil {
			w.Title = display(wCN, wOrig)
			j = &jobs{WorkItem: w}
			byWork[w.BgmID] = j
			order = append(order, j)
		}
		j.codes = append(j.codes, job)
	}
	for _, j := range order {
		slices.SortFunc(j.codes, func(a, b int) int { return cmp.Compare(jobRank(a), jobRank(b)) })
		for _, c := range j.codes {
			j.Jobs = append(j.Jobs, Jobs[jobRank(c)].Name)
		}
		p.Works = append(p.Works, j.WorkItem)
	}
	p.Prefer(func(int64) bool { return false })
	return p, rows.Err()
}

func roleOrder(role int) int {
	if role == 0 {
		return 99
	}
	return role
}

func boolFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// Prefer 排序：has 认得的（库里的）在前，其次主角在前，再按年份从新到旧。
func (p *Person) Prefer(has func(bgmID int64) bool) {
	// 没有日期的多半是刚立项的新番，当最新的排
	date := func(w WorkItem) string { return cmp.Or(w.Date, "9999") }
	byWork := func(a, b WorkItem) int {
		return cmp.Or(boolFirst(has(a.BgmID), has(b.BgmID)), cmp.Compare(date(b), date(a)), cmp.Compare(b.BgmID, a.BgmID))
	}
	best := map[int64]int{}
	for i := range p.Characters {
		c := &p.Characters[i]
		slices.SortFunc(c.Works, byWork)
		best[c.ID] = 99
		for _, w := range c.Works {
			best[c.ID] = min(best[c.ID], roleOrder(w.role))
		}
	}
	slices.SortFunc(p.Characters, func(a, b CharacterItem) int {
		return cmp.Or(
			boolFirst(has(a.Works[0].BgmID), has(b.Works[0].BgmID)),
			cmp.Compare(best[a.ID], best[b.ID]),
			byWork(a.Works[0], b.Works[0]),
			cmp.Compare(a.ID, b.ID),
		)
	})
	slices.SortFunc(p.Works, byWork)
}

// ---- 搜人 ----

type PersonRow struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	NameOrig string   `json:"nameOrig"`
	Company  bool     `json:"company"`
	Tags     []string `json:"tags"` // 声优 / 导演 / 脚本 …，最多三个
}

const hasVoice = `EXISTS (SELECT 1 FROM voices v WHERE v.person_id = p.id)`

// bgm 上有些声优被误标成公司，配过音的一律当人
const isCompany = `(p.type = 2 AND NOT ` + hasVoice + `)`

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Search 按名字找人和公司，bgm 收藏数多的在前。
func (d *DB) Search(query string, limit int) ([]PersonRow, error) {
	out := []PersonRow{}
	rows, err := d.sql.Query(`SELECT p.id, p.name, p.name_cn, `+isCompany+` FROM persons p WHERE p.search LIKE ? ESCAPE '\'
		ORDER BY p.collects DESC, p.id LIMIT ?`, "%"+likeEscape.Replace(fold(query))+"%", limit)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r PersonRow
		var orig, cn string
		if err := rows.Scan(&r.ID, &orig, &cn, &r.Company); err != nil {
			rows.Close()
			return nil, err
		}
		r.Name = display(cn, orig)
		if orig != r.Name {
			r.NameOrig = orig
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Tags, err = d.tags(out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (d *DB) tags(id int64) ([]string, error) {
	tags := []string{}
	var voices int
	if err := d.sql.QueryRow(`SELECT EXISTS (SELECT 1 FROM voices WHERE person_id = ?)`, id).Scan(&voices); err != nil {
		return nil, err
	}
	if voices > 0 {
		tags = append(tags, "声优")
	}
	rows, err := d.sql.Query(`SELECT job, COUNT(*) FROM staff WHERE person_id = ? GROUP BY job`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type count struct{ job, n int }
	var jobs []count
	for rows.Next() {
		var c count
		if err := rows.Scan(&c.job, &c.n); err != nil {
			return nil, err
		}
		jobs = append(jobs, c)
	}
	slices.SortFunc(jobs, func(a, b count) int {
		return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(jobRank(a.job), jobRank(b.job)))
	})
	for _, c := range jobs {
		if len(tags) == 3 {
			break
		}
		tags = append(tags, Jobs[jobRank(c.job)].Name)
	}
	return tags, rows.Err()
}
