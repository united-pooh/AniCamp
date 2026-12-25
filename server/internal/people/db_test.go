package people

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "people.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestParseInfobox(t *testing.T) {
	raw := "{{Infobox Crt\r\n|简体中文名= 水树奈奈\r\n|别名={\r\n[第二中文名|]\r\n[日文名|近藤奈々 (こんどう なな)]\r\n[罗马字|Mizuki Nana]\r\n[奈々ちゃん]\r\n}\r\n|性别= 女\r\n}}"
	cn, alias := parseInfobox(raw)
	if cn != "水树奈奈" {
		t.Errorf("中文名 = %q", cn)
	}
	if want := []string{"近藤奈々 (こんどう なな)", "Mizuki Nana", "奈々ちゃん"}; !reflect.DeepEqual(alias, want) {
		t.Errorf("别名 = %q", alias)
	}
	if cn, alias := parseInfobox(""); cn != "" || len(alias) != 0 {
		t.Errorf("空信息框应什么都没有：%q %q", cn, alias)
	}
}

func voice(id int64, name string) VoiceIn {
	return VoiceIn{Person: PersonIn{ID: id, Name: name, Type: 1}}
}

var frieren = Subject{ID: 400602, Name: "葬送のフリーレン", NameCN: "葬送的芙莉莲", Date: "2023-09-29"}

// 接口不说是不是译制配音：已知的要保留，新出现的看这个人以往的记录。
func TestVoiceKindIsKeptAndInferred(t *testing.T) {
	db := openTest(t)
	lead := Character{ID: 1, Name: "フリーレン"}
	save := func(sub Subject, c Character, vs ...VoiceIn) {
		t.Helper()
		if err := db.SaveSubjectCredits(SubjectCredits{Subject: sub, Cast: []CastIn{{Character: c, Role: 1, Voices: vs}}}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	dub := voice(20, "李蝉妃")
	dub.Kind = 3
	dub.KindKnown = true
	save(frieren, lead, voice(10, "種﨑敦美"), dub)
	save(frieren, lead, voice(10, "種﨑敦美"), voice(20, "李蝉妃"))
	save(Subject{ID: 2, Name: "新番"}, Character{ID: 2, Name: "新角色"}, voice(11, "新人"), voice(20, "李蝉妃"))

	for _, id := range []int64{400602, 2} {
		c, err := db.Credits(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Cast) != 1 || len(c.Cast[0].Voices) != 1 || c.Cast[0].Voices[0].ID == 20 {
			t.Errorf("作品 %d 只该剩原版声优：%+v", id, c.Cast)
		}
	}
	p, err := db.Person(20)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Characters) != 2 || p.Characters[0].Works[0].Kind != "中配" || p.Characters[1].Works[0].Kind != "中配" {
		t.Errorf("译制配音在人物页仍要能查到并标明：%+v", p.Characters)
	}
}

func TestCreditsOrderAndMerge(t *testing.T) {
	db := openTest(t)
	writer := PersonIn{ID: 5, Name: "吉田", Type: 1}
	if err := db.SaveSubjectCredits(SubjectCredits{
		Subject: frieren,
		Cast: []CastIn{
			{Character: Character{ID: 2, Name: "配角"}, Role: 2, Order: 0},
			{Character: Character{ID: 1, Name: "主角"}, Role: 1, Order: 1, Voices: []VoiceIn{voice(5, "吉田")}},
		},
		Staff: []StaffIn{
			{Person: PersonIn{ID: 9, Name: "工作室", Type: 2}, Job: JobCode("动画制作")},
			{Person: writer, Job: JobCode("脚本")},
			{Person: writer, Job: JobCode("系列构成")},
			{Person: PersonIn{ID: 4, Name: "斎藤", Type: 1}, Job: JobCode("导演")},
		},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c, err := db.Credits(frieren.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Staff) != 3 || c.Staff[0].Name != "斎藤" || !reflect.DeepEqual(c.Staff[1].Jobs, []string{"系列构成", "脚本"}) || !c.Staff[2].Company {
		t.Errorf("职位顺序、合并或公司标记不对：%+v", c.Staff)
	}
	if c.Cast[0].Name != "主角" || c.Cast[0].Role != "主角" || c.Cast[1].Role != "配角" {
		t.Errorf("主角应在前：%+v", c.Cast)
	}
	// 同一个人既配音又写脚本，两边都要列出来
	p, err := db.Person(5)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Characters) != 1 || len(p.Works) != 1 || !reflect.DeepEqual(p.Works[0].Jobs, []string{"系列构成", "脚本"}) {
		t.Errorf("%+v", p)
	}
}

func TestPersonGroupsSeasonsByCharacter(t *testing.T) {
	db := openTest(t)
	s1, s2 := Subject{ID: 1, NameCN: "第一季", Date: "2022-01-01"}, Subject{ID: 2, NameCN: "第二季", Date: "2024-01-01"}
	lead, side := Character{ID: 1, Name: "主", NameCN: "主角色"}, Character{ID: 2, Name: "副"}
	if err := db.SavePerson(PersonCredits{
		Person: PersonIn{ID: 7, Name: "声優", NameCN: "声优", Type: 1, Collects: 9, Aliases: []string{"Seiyuu San"}},
		Voices: []PersonVoice{{s1, lead, 1}, {s2, lead, 1}, {s2, side, 2}},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	p, err := db.Person(7)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "声优" || p.NameOrig != "声優" || len(p.Characters) != 2 {
		t.Fatalf("%+v", p)
	}
	if got := p.Characters[0]; got.Name != "主角色" || len(got.Works) != 2 || got.Works[0].Title != "第二季" {
		t.Errorf("同一个角色的各季应并成一张，从新到旧：%+v", got)
	}
	// 库里的作品优先，哪怕是配角、是老番
	p.Prefer(func(id int64) bool { return id == 1 })
	if p.Characters[0].Works[0].BgmID != 1 {
		t.Errorf("库里的作品应排前面：%+v", p.Characters[0])
	}
	// 整组替换：接口里已经没有的，本地也要去掉
	if err := db.SavePerson(PersonCredits{Person: PersonIn{ID: 7, Name: "声優"}, Voices: []PersonVoice{{s1, lead, 1}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	p, _ = db.Person(7)
	if len(p.Characters) != 1 || len(p.Characters[0].Works) != 1 || p.Name != "声优" {
		t.Errorf("应只剩一条，且中文名不能被空值盖掉：%+v", p)
	}
}

func TestSearch(t *testing.T) {
	db := openTest(t)
	add := func(p PersonIn, voices int, jobs ...string) {
		t.Helper()
		pc := PersonCredits{Person: p}
		for i := range voices {
			pc.Voices = append(pc.Voices, PersonVoice{frieren, Character{ID: p.ID*100 + int64(i), Name: "c"}, 1})
		}
		for _, j := range jobs {
			pc.Staff = append(pc.Staff, PersonStaff{frieren, JobCode(j)})
		}
		if err := db.SavePerson(pc, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	add(PersonIn{ID: 1, Name: "種﨑敦美", NameCN: "种崎敦美", Type: 1, Collects: 50, Aliases: []string{"Tanezaki Atsumi"}}, 1)
	add(PersonIn{ID: 2, Name: "庵野秀明", Type: 1, Collects: 90}, 1, "导演", "脚本")
	add(PersonIn{ID: 3, Name: "BONES", Type: 2, Collects: 99}, 0, "动画制作")
	for name, c := range map[string]struct {
		query string
		want  []int64
	}{
		"中文名":         {"种崎", []int64{1}},
		"日文名":         {"種﨑", []int64{1}},
		"罗马字，不管大小写空格": {"tanezaki atsumi", []int64{1}},
		"公司也算":        {"bones", []int64{3}},
		"几个都对上时按收藏数":  {"n", []int64{3, 1}},
		"百分号按字面找":     {"%", nil},
	} {
		rows, err := db.Search(c.query, 10)
		var got []int64
		for _, r := range rows {
			got = append(got, r.ID)
		}
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s：得到 %v，想要 %v（%v）", name, got, c.want, err)
		}
	}
	if rows, _ := db.Search("n", 1); len(rows) != 1 {
		t.Errorf("没按上限截断：%+v", rows)
	}
	if rows, _ := db.Search("庵野", 1); len(rows) != 1 || !reflect.DeepEqual(rows[0].Tags, []string{"声优", "导演", "脚本"}) {
		t.Errorf("标签不对：%+v", rows)
	}
}

// bgm 上有些声优被误标成公司：配过音的一律当人。
func TestVoiceActorsAreNeverCompanies(t *testing.T) {
	db := openTest(t)
	if err := db.SaveSubjectCredits(SubjectCredits{
		Subject: frieren,
		Cast:    []CastIn{{Character: Character{ID: 1, Name: "c"}, Role: 1, Voices: []VoiceIn{{Person: PersonIn{ID: 41073, Name: "梅田修一朗", Type: 2}}}}},
		Staff:   []StaffIn{{PersonIn{ID: 603, Name: "MADHOUSE", Type: 2}, JobCode("动画制作")}, {PersonIn{ID: 41073, Name: "梅田修一朗", Type: 2}, JobCode("音乐")}},
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for query, company := range map[string]bool{"madhouse": true, "梅田": false} {
		if rows, err := db.Search(query, 10); err != nil || len(rows) != 1 || rows[0].Company != company {
			t.Errorf("搜 %q：%+v %v", query, rows, err)
		}
	}
	if p, _ := db.Person(41073); p.Company {
		t.Error("人物页不该当公司显示")
	}
	if c, _ := db.Credits(frieren.ID); c.Staff[0].Company || !c.Staff[1].Company {
		t.Errorf("作品页：%+v", c.Staff)
	}
}
