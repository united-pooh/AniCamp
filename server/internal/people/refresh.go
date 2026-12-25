package people

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/store"
)

const (
	staleAfter  = 7 * 24 * time.Hour
	maxRequests = 4
	// 打开页面时，刚失败过的不马上再试；后台补全时，bgm 上查不到的隔一天再试
	retryOpened  = 10 * time.Minute
	retryLibrary = 24 * time.Hour
)

// ---- 后台更新：同一件事同时只做一次 ----

type task struct {
	done chan struct{}
	err  error
}

type failure struct {
	at      time.Time
	missing bool // bgm 明确说没有，而不是连不上
}

func (s *Service) once(key string, fn func(ctx context.Context) error) *task {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	if t := s.tasks[key]; t != nil {
		return t
	}
	t := &task{done: make(chan struct{})}
	if t.err = s.ctx.Err(); t.err != nil {
		close(t.done)
		return t
	}
	s.tasks[key] = t
	s.jobs.Add(1)
	go func() {
		defer s.jobs.Done()
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
		defer cancel()
		t.err = fn(ctx)
		s.taskMu.Lock()
		delete(s.tasks, key)
		delete(s.failed, key)
		if t.err != nil {
			s.failed[key] = failure{time.Now(), missing(t.err)}
		}
		s.taskMu.Unlock()
		if t.err != nil {
			log().Debug("更新人物数据失败", "key", key, "err", t.err)
		}
		close(t.done)
	}()
	return t
}

func (t *task) wait(ctx context.Context) error {
	select {
	case <-t.done:
		return t.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// settle 等正在进行的这件事做完，没有就直接返回。
func (s *Service) settle(ctx context.Context, key string) {
	s.taskMu.Lock()
	t := s.tasks[key]
	s.taskMu.Unlock()
	if t != nil {
		_ = t.wait(ctx)
	}
}

func (s *Service) running(key string) bool {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	return s.tasks[key] != nil
}

func (s *Service) lastFailure(key string) (failure, bool) {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	f, ok := s.failed[key]
	return f, ok
}

func (s *Service) justFailed(key string) bool {
	f, ok := s.lastFailure(key)
	return ok && time.Since(f.at) < retryOpened
}

func missing(err error) bool {
	var he *bgm.HTTPError
	return errors.As(err, &he) && he.Status >= 400 && he.Status < 500 && he.Status != http.StatusTooManyRequests
}

// slot 限制同时访问 bgm 的请求数。
func (s *Service) slot(ctx context.Context, fn func() error) func() error {
	return func() error {
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
			return fn()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// use 在换库文件时等一等，其余时候读写互不阻塞。
func use[T any](s *Service, fn func(db *DB) (T, error)) (T, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fn(s.db)
}

func (s *Service) save(fn func(db *DB) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fn(s.db)
}

// avatar 取 400 宽的那档：方形小图只有 75 像素，高分屏上是糊的。
func avatar(im meta.Images) string {
	for _, u := range []string{im.Medium, im.Large, im.Small, im.Grid} {
		if u != "" {
			return u
		}
	}
	return ""
}

// ---- 作品的演职员 ----

func creditsKey(id int64) string { return fmt.Sprintf("credits-%d", id) }
func namesKey(id int64) string   { return fmt.Sprintf("names-%d", id) }

// Credits 给作品页用：本地有就直接给，过期或缺头像时后台更新（refreshing）；本地没有才当场取。
func (s *Service) Credits(ctx context.Context, w LibraryWork) (c *Credits, refreshing bool, err error) {
	sub := w.Subject
	read := func(db *DB) (*Credits, error) { return db.Credits(sub.ID) }
	if c, err = use(s, read); err != nil {
		return nil, false, err
	}
	key := creditsKey(sub.ID)
	fetched := !c.fetchedAt.IsZero()
	// 没导入过数据包时，没取过的作品最多只有从别人的页面带进来的零星几条
	local := fetched || s.imported() && len(c.Staff)+len(c.Cast) > 0
	fresh := fetched && !(w.Airing && time.Since(c.fetchedAt) > staleAfter)
	if local && (fresh || s.justFailed(key)) {
		return c, s.running(namesKey(sub.ID)), nil
	}
	t := s.once(key, func(ctx context.Context) error { return s.fetchCredits(ctx, sub) })
	if local {
		return c, true, nil
	}
	if err := t.wait(ctx); err != nil {
		return nil, false, err
	}
	c, err = use(s, read)
	return c, s.running(namesKey(sub.ID)), err
}

func (s *Service) fetchCredits(ctx context.Context, sub Subject) error {
	var persons []bgm.Person
	var chars []bgm.Character
	g, gctx := errgroup.WithContext(ctx)
	g.Go(s.slot(gctx, func() (err error) { persons, err = s.bgm.Persons(gctx, sub.ID); return }))
	g.Go(s.slot(gctx, func() (err error) { chars, err = s.bgm.Characters(gctx, sub.ID); return }))
	if err := g.Wait(); err != nil {
		return err
	}
	in := SubjectCredits{Subject: sub}
	for _, p := range persons {
		if job := JobCode(p.Relation); job > 0 {
			in.Staff = append(in.Staff, StaffIn{PersonIn{ID: p.ID, Name: p.Name, Type: p.Type, Image: avatar(p.Images)}, job})
		}
	}
	for i, c := range chars {
		cast := CastIn{Character: Character{ID: c.ID, Name: c.Name, Image: avatar(c.Images)}, Role: RoleCode(c.Relation), Order: i}
		for _, a := range c.Actors {
			cast.Voices = append(cast.Voices, VoiceIn{Person: PersonIn{ID: a.ID, Name: a.Name, Type: a.Type, Image: avatar(a.Images)}})
		}
		in.Cast = append(in.Cast, cast)
	}
	if err := s.save(func(db *DB) error { return db.SaveSubjectCredits(in, time.Now()) }); err != nil {
		return err
	}
	// 数据包里的人都有中文名，只剩新出现的要补；没导入过时每个人都缺，不挨个去查
	if s.imported() {
		s.once(namesKey(sub.ID), func(ctx context.Context) error { return s.fillNames(ctx, sub.ID) })
	}
	return nil
}

func (s *Service) fillNames(ctx context.Context, subjectID int64) error {
	var persons, chars []int64
	if err := s.save(func(db *DB) (err error) { persons, chars, err = db.unnamed(subjectID); return }); err != nil {
		return err
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(2)
	for _, id := range persons {
		g.Go(s.slot(gctx, func() error { return s.fetchProfile(gctx, id) }))
	}
	for _, id := range chars {
		g.Go(s.slot(gctx, func() error {
			p, err := s.bgm.Character(gctx, id)
			if err != nil && !missing(err) {
				return err
			}
			c := Character{ID: id}
			if p != nil {
				c.Name, c.Image = p.Name, avatar(p.Images)
				c.NameCN, _ = meta.InfoboxNames(p.Infobox)
			}
			return s.save(func(db *DB) error { return db.SaveCharacterDetail(c, time.Now()) })
		}))
	}
	return g.Wait()
}

func personFrom(p *bgm.Profile) PersonIn {
	cn, alias := meta.InfoboxNames(p.Infobox)
	return PersonIn{ID: p.ID, Name: p.Name, NameCN: cn, Type: p.Type, Collects: p.Stat.Collects, Image: avatar(p.Images), Aliases: alias}
}

// fetchProfile 查一个人的资料；bgm 上已经没有的也记下来，免得反复去查。
func (s *Service) fetchProfile(ctx context.Context, id int64) error {
	in := PersonIn{ID: id}
	p, err := s.bgm.Person(ctx, id)
	if err != nil && !missing(err) {
		return err
	}
	if p != nil {
		in = personFrom(p)
	}
	return s.save(func(db *DB) error { return db.SavePersonDetail(in, time.Now()) })
}

// ---- 人物 ----

func (s *Service) Search(query string, limit int) (rows []PersonRow, err error) {
	err = s.save(func(db *DB) (err error) { rows, err = db.Search(query, limit); return })
	return rows, err
}

// Person 给人物页用，规则同 Credits。
func (s *Service) Person(ctx context.Context, id int64) (p *Person, refreshing bool, err error) {
	read := func(db *DB) (*Person, error) { return db.Person(id) }
	p, err = use(s, read)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	key := fmt.Sprintf("person-%d", id)
	fetched := p != nil && !p.refreshedAt.IsZero()
	local := fetched || p != nil && s.imported()
	if local && (fetched && time.Since(p.refreshedAt) < staleAfter || s.justFailed(key)) {
		return p, false, nil
	}
	t := s.once(key, func(ctx context.Context) error { return s.fetchPerson(ctx, id) })
	if local {
		return p, true, nil
	}
	if err := t.wait(ctx); err != nil {
		switch {
		case p != nil: // 至少有作品页带进来的那几条
			return p, false, nil
		case missing(err):
			return nil, false, ErrNotFound
		}
		return nil, false, err
	}
	p, err = use(s, read)
	return p, false, err
}

func (s *Service) fetchPerson(ctx context.Context, id int64) error {
	var profile *bgm.Profile
	var roles []bgm.PersonRole
	var works []bgm.PersonWork
	g, gctx := errgroup.WithContext(ctx)
	g.Go(s.slot(gctx, func() (err error) { profile, err = s.bgm.Person(gctx, id); return }))
	g.Go(s.slot(gctx, func() (err error) { roles, err = s.bgm.PersonCharacters(gctx, id); return }))
	g.Go(s.slot(gctx, func() (err error) { works, err = s.bgm.PersonSubjects(gctx, id); return }))
	if err := g.Wait(); err != nil {
		return err
	}
	in := PersonCredits{Person: personFrom(profile)}
	in.Person.ID = id
	for _, r := range roles {
		if r.SubjectType != subjectAnime {
			continue
		}
		in.Voices = append(in.Voices, PersonVoice{
			Subject:   Subject{ID: r.SubjectID, Name: r.SubjectName, NameCN: r.SubjectNameCN},
			Character: Character{ID: r.ID, Name: r.Name, Image: avatar(r.Images)},
			Role:      RoleCode(r.Staff),
		})
	}
	for _, w := range works {
		if job := JobCode(w.Staff); w.Type == subjectAnime && job > 0 {
			in.Staff = append(in.Staff, PersonStaff{Subject{ID: w.ID, Name: w.Name, NameCN: w.NameCN, Cover: w.Image}, job})
		}
	}
	return s.save(func(db *DB) error { return db.SavePerson(in, time.Now()) })
}

// PersonImage 是头像的原始地址，没有头像时为空。数据包里没有图片，列表上第一次显示时才去查。
func (s *Service) PersonImage(ctx context.Context, id int64) (string, error) {
	var url string
	var looked bool
	read := func(db *DB) (err error) { url, looked, err = db.image(id); return }
	if err := s.save(read); err != nil || url != "" || looked {
		return url, err
	}
	key := fmt.Sprintf("profile-%d", id)
	if s.justFailed(key) {
		return "", nil
	}
	t := s.once(key, func(ctx context.Context) error {
		return s.slot(ctx, func() error { return s.fetchProfile(ctx, id) })()
	})
	if err := t.wait(ctx); err != nil {
		return "", err
	}
	err := s.save(read)
	return url, err
}

// ---- 库里的作品自动补 ----

type LibraryWork struct {
	Subject Subject
	Airing  bool // 在播或未开播：演职员还会变
}

func FromWork(w store.Work) LibraryWork {
	return LibraryWork{
		Subject: Subject{ID: w.BgmSubjectID, Name: w.TitleOrig, NameCN: w.TitleAuto, Date: w.AirDate, Score: w.Rating, Cover: w.CoverURL},
		Airing:  w.Status == "RELEASING" || w.Status == "NOT_YET_RELEASED",
	}
}

// FillLibrary 补库里作品的演职员：没取过的都取，还会变的 7 天一次。只在导入过之后才做。
func (s *Service) FillLibrary(ctx context.Context, works []LibraryWork) {
	if !s.imported() {
		return
	}
	at, err := use(s, (*DB).creditsAt)
	if err != nil {
		log().Warn("读取人物数据失败", "err", err)
		return
	}
	filled := 0
	defer func() {
		if filled > 0 {
			log().Info("已补全库里作品的演职员", "works", filled)
		}
	}()
	for _, w := range works {
		id := w.Subject.ID
		if last, ok := at[id]; id == 0 || ok && !(w.Airing && time.Since(last) > staleAfter) {
			continue
		}
		if f, ok := s.lastFailure(creditsKey(id)); ok && f.missing && time.Since(f.at) < retryLibrary {
			continue
		}
		err := s.once(creditsKey(id), func(ctx context.Context) error { return s.fetchCredits(ctx, w.Subject) }).wait(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
			filled++
			s.settle(ctx, namesKey(id)) // 一部一部来，不把请求名额占满
		case !missing(err):
			log().Warn("连不上 bgm，稍后再补演职员", "err", err)
			return
		}
	}
}
