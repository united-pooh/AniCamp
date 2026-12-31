import { hideBroken, img } from '../lib/art'
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AnimatePresence, useReducedMotion } from 'framer-motion'
import { api } from '../api/client'
import type { Episode, FileItem } from '../api/types'
import { CollectionMenu, useCollection } from '../components/CollectionMenu'
import { Collapse } from '../components/Collapse'
import { Credits } from '../components/Credits'
import { SourcePanel } from '../components/SourcePanel'
import { MetadataDialogs } from '../components/MetadataDialogs'
import type { MetadataAction } from '../components/MetadataDialogs'
import { VersionsSheet } from '../components/VersionsSheet'
import { WorkHistory } from '../components/WorkHistory'
import { WorkPrefsForm } from '../components/WorkPrefsForm'
import { EpisodeCard } from '../components/EpisodeCard'
import { EpisodeMap } from '../components/EpisodeMap'
import { EpisodePicker } from '../components/EpisodePicker'
import { Icon } from '../components/Icon'
import { Lights } from '../components/Lights'
import { PackList } from '../components/PackList'
import { Pills } from '../components/Pills'
import { Poster } from '../components/Poster'
import { Select } from '../components/Select'
import { Sheet } from '../components/Sheet'
import { SubgroupSheet } from '../components/SubgroupSheet'
import { useToast } from '../components/Toast'
import { pageSettled } from '../components/PageStage'
import { ambientStyle, useAmbient } from '../lib/ambient'
import { cellOf, inPack, isLoading as isDownloading } from '../lib/lights'
import type { Cell } from '../lib/lights'
import { usePageRestored, usePageState } from '../lib/pageMemory'
import { workQuery } from '../lib/pageQueries'
import {
  COLLECTION_LABEL,
  epNumber,
  formatDateFull,
  formatWhen,
  packRange,
  ratingLabel,
  seasonLabel,
  WEEKDAYS,
} from '../lib/format'

type Category = 'main' | 'sp' | 'extra'

/** 长番分段显示，一段多少集 */
const PAGE = 50

export function WorkPage() {
  const { id } = useParams()
  const workId = Number(id)
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const reduce = useReducedMotion()
  const statusRef = useRef<HTMLDivElement>(null)

  const { data, isLoading } = useQuery({
    ...workQuery(workId),
    enabled: Number.isFinite(workId) && workId > 0,
    // 有任务在跑、或后台正在从蜜柑拉字幕组时轮询，卡片会自己更新
    refetchInterval: (query) => {
      const d = query.state.data
      const active = d?.episodes?.some((e) =>
        e.releases.some((r) => r.taskStatus === 'downloading' || r.taskStatus === 'waiting'),
      )
      return active ? 2000 : d?.refreshing ? 3000 : false
    },
  })

  const [params] = useSearchParams()
  const highlight = useMemo(
    () => new Set((params.get('eps') ?? '').split(',').filter(Boolean).map(Number)),
    [params],
  )

  const [category, setCategory] = usePageState<Category>('category', 'main')
  const [pagePicked, setPage] = usePageState<number | null>('page', null)
  const [flash, setFlash] = useState(0)
  const [pickEp, setPickEp] = useState<Episode | null>(null)
  const [batchOpen, setBatchOpen] = useState(false)
  const [batchSel, setBatchSel] = useState<Set<number>>(new Set())
  const [batchSubgroup, setBatchSubgroup] = useState('')
  const [batchTab, setBatchTab] = useState<'eps' | 'packs'>('eps')
  const [batchPack, setBatchPack] = useState<number | null>(null)
  const batchSent = useRef(false)
  const [openInfo, setOpenInfo] = usePageState<Record<string, boolean>>('openInfo', {})
  const [statusMenu, setStatusMenu] = useState(false)
  const [metaDialog, setMetaDialog] = useState<MetadataAction | null>(null)
  const [versionsEp, setVersionsEp] = useState<Episode | null>(null)

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: ['work', workId] })
    qc.invalidateQueries({ queryKey: ['tasks'] })
    qc.invalidateQueries({ queryKey: ['home'] })
  }

  const createTask = useMutation({
    mutationFn: api.createTask,
    onSuccess: (t) => {
      toast.push(`已加入下载：${t.logicalName}`, 'success')
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const collection = useCollection({ id: workId, titleCn: data?.work.titleCn ?? '' })

  const mark = useMutation({
    mutationFn: (b: { episodeId: number; finished: boolean }) =>
      api.markProgress({ workId, episodeId: b.episodeId, finished: b.finished }),
    onSuccess: (r) => {
      if (r.autoCollection === 'collect') toast.push('正片全部看完，已自动改为「看过」', 'success')
      invalidate()
    },
  })

  const reset = useMutation({
    mutationFn: (episodeId: number) => api.resetProgress({ workId, episodeId }),
    onSuccess: () => {
      toast.push('已重置进度')
      invalidate()
    },
  })

  const rejoin = useMutation({
    mutationFn: () => api.restoreWork(workId),
    onSuccess: () => qc.invalidateQueries(),
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const work = data?.work
  const color = useAmbient(work?.coverUrl)
  const episodes = useMemo(() => data?.episodes ?? [], [data])
  const packs = useMemo(() => data?.packs ?? [], [data])

  const byCategory = useMemo(() => {
    const main = episodes.filter((e) => e.type === 0)
    const sp = episodes.filter((e) => e.type === 1)
    const extra = episodes.filter((e) => e.type >= 2)
    return { main, sp, extra }
  }, [episodes])

  const current = byCategory[category]
  const cellsOf = useMemo(() => {
    const at = new Map<number, Cell>()
    if (work) for (const e of episodes) at.set(e.id, cellOf(e, packs, work))
    return at
  }, [episodes, packs, work])

  // 接着看哪一集由服务端定，和首页、媒体库是同一集；都看过了就从头
  const resume = useMemo(() => {
    const withFiles = byCategory.main.filter((e) => e.files.length > 0)
    return withFiles.find((e) => e.files.some((f) => f.id === work?.lights.playFile)) ?? withFiles[0] ?? null
  }, [byCategory.main, work?.lights.playFile])
  const resumeFile = resume?.files.find((f) => f.id === work?.lights.playFile) ?? resume?.files[0]

  const pages = Math.ceil(current.length / PAGE)
  // 没选过哪一段，就从接着要看的那集所在的一段开始
  const startAt = useMemo(() => {
    const at = resume && cellsOf.get(resume.id) !== 's' ? byCategory.main.indexOf(resume) : -1
    if (at >= 0) return at
    const seen = byCategory.main.findLastIndex((e) => e.progress?.finished)
    return Math.min(seen + 1, byCategory.main.length - 1)
  }, [resume, byCategory.main, cellsOf])
  const page = Math.min(pagePicked ?? (category === 'main' ? Math.floor(Math.max(0, startAt) / PAGE) : 0), Math.max(0, pages - 1))

  const jumpTo = useCallback(
    (index: number) => {
      const target = byCategory.main[index]
      if (!target) return
      setCategory('main')
      setPage(Math.floor(index / PAGE))
      setFlash(target.id)
      // 换段之后那张卡下一帧才在页面上
      requestAnimationFrame(() =>
        document.getElementById(`ep-${target.id}`)?.scrollIntoView({ behavior: reduce ? 'instant' : 'smooth', block: 'center' }),
      )
    },
    [byCategory.main, reduce, setCategory, setPage],
  )

  const undownloaded = useMemo(
    () => byCategory.main.filter((e) => e.aired && e.files.length === 0 && e.releases.length > 0),
    [byCategory.main],
  )

  const downloadingEps = useMemo(() => {
    const active = packs.filter(isDownloading)
    return new Set(
      undownloaded.filter((e) => e.releases.some(isDownloading) || active.some((p) => inPack(p, e))).map((e) => e.id),
    )
  }, [undownloaded, packs])

  const knownSubgroups = useMemo(() => {
    const set = new Set<string>()
    for (const e of episodes) for (const r of e.releases) set.add(r.subgroup)
    return [...set].sort()
  }, [episodes])

  const batchSubgroups = useMemo(() => {
    const set = new Set<string>()
    for (const e of undownloaded) for (const r of e.releases) set.add(r.subgroup)
    return [...set]
  }, [undownloaded])

  const openBatch = (only?: Set<number>) => {
    // 默认从看到的下一集开始选；一集都没看过就是全部
    const watchedTo = Math.max(...byCategory.main.filter((e) => e.progress?.finished).map((e) => e.epNo))
    const wanted = (e: Episode) => (only ? only.has(e.id) : e.epNo > watchedTo)
    setBatchSel(new Set(undownloaded.filter((e) => wanted(e) && !downloadingEps.has(e.id)).map((e) => e.id)))
    setBatchSubgroup(work?.subgroupPref || batchSubgroups[0] || '')
    // 没有可逐集下载的集、却有合集时（完结番常见），直接打开合集页
    setBatchTab(undownloaded.length === 0 && packs.length > 0 ? 'packs' : 'eps')
    const pref = packs.find((p) => p.subgroup === work?.subgroupPref) ?? packs[0]
    setBatchPack(pref ? pref.id : null)
    batchSent.current = false
    setBatchOpen(true)
  }

  // ?eps= 是要高亮的集，等海报落稳再滚过去；?get= 直接打开下载弹层。返回到这一页时位置已经还原，都不做
  const arrived = useRef(usePageRestored())
  useEffect(() => {
    if (!data || arrived.current) return
    arrived.current = true
    const at = byCategory.main.findIndex((e) => highlight.has(e.id))
    if (at >= 0) setPage(Math.floor(at / PAGE))
    const want = params.get('get')
    if (want === 'all') openBatch(highlight.size > 0 ? highlight : undefined)
    else if (want) setPickEp(episodes.find((e) => e.id === Number(want)) ?? null)
    else if (at >= 0 && byCategory.main.length > 1) void pageSettled().then(() => jumpTo(at))
    // openBatch 每次渲染都是新的，这里只在数据第一次到时跑一遍
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data])

  if (isLoading || !work) {
    return (
      <div className="work">
        <section className="work__hero">
          <div className="work__cover skeleton" data-zoom-hero="" />
        </section>
      </div>
    )
  }

  const series = data?.series?.[0]
  const playing = resume && cellsOf.get(resume.id) === 'p'
  const lit = resume && cellsOf.get(resume.id) !== 's'
  const canGet = undownloaded.length + packs.length > 0
  // 季度和形式上面、旁边都写着，标签里不再重复
  const tags = work.tags.filter((t) => t !== work.format && !/^\d{4}(年(\d+月)?)?$/.test(t))
  const facts = [
    { name: '首播', value: formatDateFull(work.airDate) },
    { name: '下一集', value: work.stat.nextAirAt ? formatWhen(work.stat.nextAirAt) : '' },
    { name: '制作', value: work.studio },
    { name: '形式', value: work.format },
    { name: '字幕组', value: work.subgroupPref },
  ].filter((f) => f.value)
  const airing = [work.weekday > 0 && WEEKDAYS[work.weekday], work.airTime].filter(Boolean).join(' ')

  const onPlay = (file: FileItem) => navigate(`/play/${file.id}`)
  const openEpisode = (e: Episode) => (e.files.length > 0 ? onPlay(e.files[0]) : setPickEp(e))

  // 点了就关窗：服务端先建好任务，再自己慢慢交给下载器
  const startBatch = async (items: { episodeId: number; releaseId: number }[], done: string) => {
    if (batchSent.current) return
    batchSent.current = true
    setBatchOpen(false)
    try {
      const r = await api.createTasks(workId, items)
      if (r.created > 0) toast.push(done, 'success', { label: '查看', onClick: () => navigate('/tasks') })
      if (r.failed > 0) toast.push(`${r.failed} 集没能加入下载：${r.error}`, 'error')
    } catch (e) {
      toast.push(`没能加入下载：${(e as Error).message}`, 'error')
    }
    invalidate()
  }

  const runBatch = () => {
    const items = undownloaded
      .filter((e) => batchSel.has(e.id))
      .map((e) => ({ episodeId: e.id, releaseId: (e.releases.find((r) => r.subgroup === batchSubgroup) ?? e.releases[0]).id }))
    void startBatch(items, `已加入下载：${items.length} 集`)
  }

  const runPack = () => {
    const pack = packs.find((p) => p.id === batchPack)
    if (!pack) return
    void startBatch([{ episodeId: pack.episodeId, releaseId: pack.id }], `已加入下载：${packRange(pack)}合集 · ${pack.subgroup}`)
  }

  const info = (key: string, title: React.ReactNode, body: React.ReactNode) => (
    <div className="accordion__item">
      <button
        type="button"
        className="accordion__trigger"
        aria-expanded={!!openInfo[key]}
        onClick={() => setOpenInfo((s) => ({ ...s, [key]: !s[key] }))}
      >
        <span>{title}</span>
        <span className="accordion__chev" aria-hidden>
          <Icon name="chevron-down" size={16} />
        </span>
      </button>
      <Collapse open={!!openInfo[key]}>
        <div className="accordion__panel">{body}</div>
      </Collapse>
    </div>
  )

  return (
    <div className="work" style={ambientStyle(color)}>
      <section className={`work__hero ${work.bannerUrl ? 'work__hero--banner' : ''}`}>
        {work.bannerUrl && (
          <div className="work__art" aria-hidden>
            <img key={img(work.bannerUrl)} src={img(work.bannerUrl)} alt="" onError={hideBroken} />
          </div>
        )}
        <div className="work__cover" data-zoom-hero={`work-${workId}`}>
          <Poster src={work.coverUrl} title={work.titleCn} accent={work.accentColor} ratio="poster" eager />
        </div>

        <div className="work__body">
          <h1 className="work__title display">{work.titleCn}</h1>
          {work.titleOrig && work.titleOrig !== work.titleCn && <p className="work__orig">{work.titleOrig}</p>}
          <p className="work__meta">
            {[
              seasonLabel(work.season, work.year),
              work.status === 'RELEASING' ? airing : work.status === 'NOT_YET_RELEASED' ? '未开播' : '已完结',
              ratingLabel(work.rating),
              work.stat.totalMain > 0 && `${work.stat.totalMain} 话`,
            ]
              .filter(Boolean)
              .map((t) => (
                <span key={String(t)}>{t}</span>
              ))}
          </p>

          <div className="work__actions">
            {work.removed && (
              <button type="button" className="btn btn--primary btn--lg" disabled={rejoin.isPending} onClick={() => rejoin.mutate()}>
                <Icon name="plus" />
                重新加入媒体库
              </button>
            )}
            {resume ? (
              <button
                type="button"
                className={`btn btn--lg ${lit ? 'btn--play' : 'btn--ghost'}`}
                style={
                  playing
                    ? ({ '--at': resume.progress!.positionSec / resume.progress!.durationSec } as React.CSSProperties)
                    : undefined
                }
                onClick={() => onPlay(resumeFile!)}
              >
                <Icon name="play" />
                {playing ? '继续' : lit ? '播放' : '重看'}第 {epNumber(resume.epNo)} 话
              </button>
            ) : (
              canGet &&
              !work.removed && (
                <button type="button" className="btn btn--primary btn--lg" onClick={() => openBatch()}>
                  <Icon name="tasks" size={20} />
                  下载
                </button>
              )
            )}
            <div className={`statusbtn ${work.collection ? 'statusbtn--active' : ''}`} ref={statusRef}>
              <button
                type="button"
                className="btn btn--lg statusbtn__main"
                onClick={() => (work.collection ? setStatusMenu((v) => !v) : collection.status.mutate('doing'))}
                aria-haspopup={work.collection ? 'menu' : undefined}
                aria-expanded={work.collection ? statusMenu : undefined}
              >
                <Icon name={work.collection ? 'check' : 'plus'} />
                {work.collection ? COLLECTION_LABEL[work.collection] : '在看'}
              </button>
              <button
                type="button"
                className="btn btn--lg statusbtn__caret"
                aria-label="选择收藏状态"
                aria-haspopup="menu"
                aria-expanded={statusMenu}
                onClick={() => setStatusMenu((v) => !v)}
              >
                <Icon name="chevron-down" />
              </button>
              <AnimatePresence>
                {statusMenu && (
                  <CollectionMenu work={work} onClose={() => setStatusMenu(false)} anchor={statusRef} onMetadata={setMetaDialog} />
                )}
              </AnimatePresence>
            </div>
            <button
              type="button"
              className="btn btn--ghost btn--lg btn--round"
              aria-pressed={work.favorite}
              aria-label={work.favorite ? '移出最爱' : '加入最爱'}
              data-tip={work.favorite ? '移出最爱' : '加入最爱'}
              onClick={() => collection.favorite.mutate(!work.favorite)}
            >
              <Icon name="heart" size={20} filled={work.favorite} />
            </button>
            {resume && canGet && (
              <button
                type="button"
                className="btn btn--ghost btn--lg btn--round"
                aria-label="批量下载"
                data-tip="批量下载"
                onClick={() => openBatch()}
              >
                <Icon name="tasks" size={20} />
              </button>
            )}
          </div>
        </div>
      </section>

      <section className="work__section" id="episodes" aria-label="剧集">
        {byCategory.main.length > 1 && (
          <EpisodeMap
            episodes={byCategory.main}
            cells={byCategory.main.map((e) => cellsOf.get(e.id) ?? 'f')}
            onOpen={openEpisode}
            onJump={jumpTo}
          />
        )}

        {(byCategory.sp.length > 0 || byCategory.extra.length > 0 || pages > 1 || data?.refreshing) && (
          <div className="work__filters">
            {(byCategory.sp.length > 0 || byCategory.extra.length > 0) && (
              <Pills
                tabs
                label="分类"
                items={[
                  { key: 'main' as Category, label: '正片', count: byCategory.main.length },
                  { key: 'sp' as Category, label: '特别篇', count: byCategory.sp.length },
                  { key: 'extra' as Category, label: 'OP / ED / PV', count: byCategory.extra.length },
                ].filter((c) => c.count > 0)}
                value={category}
                onChange={(key) => {
                  setCategory(key)
                  setPage(null)
                }}
              />
            )}
            {pages > 1 && (
              <Select
                value={String(page)}
                onChange={(v) => setPage(Number(v))}
                aria-label="第几集到第几集"
                size="sm"
                options={Array.from({ length: pages }, (_, i) => ({
                  value: String(i),
                  label: `${epNumber(current[i * PAGE].epNo)}–${epNumber(current[Math.min(current.length, (i + 1) * PAGE) - 1].epNo)} 话`,
                }))}
              />
            )}
            {data?.refreshing && <span className="work__busy">正在从蜜柑拉取字幕组…</span>}
          </div>
        )}

        {current.length === 0 ? (
          <div className="empty">
            <p className="empty__title">还没有剧集</p>
          </div>
        ) : (
          <div className="eplist">
            {current.slice(page * PAGE, (page + 1) * PAGE).map((ep) => (
              <EpisodeCard
                key={ep.id}
                work={work}
                episode={ep}
                cell={cellsOf.get(ep.id) ?? 'f'}
                onPlay={onPlay}
                onPick={setPickEp}
                onMark={(e, finished) => mark.mutate({ episodeId: e.id, finished })}
                onReset={(e) => reset.mutate(e.id)}
                onVersions={setVersionsEp}
                highlight={flash === ep.id || highlight.has(ep.id)}
              />
            ))}
          </div>
        )}
      </section>

      <div className="work__more">
        <div className="work__lead">
          {series && series.works.length > 1 && (
            <section className="work__section" aria-labelledby="series-title">
              <div className="section__head">
                <h2 className="section__title" id="series-title">
                  同系列
                </h2>
                <Link className="btn btn--subtle btn--sm" to={`/series/${series.id}`}>
                  系列页
                  <Icon name="chevron-right" size={16} />
                </Link>
              </div>
              <div className="siblings">
                {series.works.map((w) => (
                  <Link
                    key={w.id}
                    to={`/works/${w.id}`}
                    aria-current={w.id === work.id ? 'page' : undefined}
                    className="sibling"
                  >
                    <span className="sibling__cover" data-zoom={`work-${w.id}`}>
                      <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} ratio="poster" />
                    </span>
                    <span className="sibling__text">
                      <span className="sibling__title clamp-2">{w.titleCn}</span>
                      <span className="sibling__sub">{seasonLabel(w.season, w.year)}</span>
                      <Lights lights={w.lights} />
                    </span>
                  </Link>
                ))}
              </div>
            </section>
          )}

          <section className="work__section about" aria-label="介绍">
            <div>
              <p className="work__summary">{work.summary || '暂无简介。'}</p>
              {tags.length > 0 && (
                <div className="tagrow">
                  {tags.map((t) => (
                    <span key={t} className="tag">
                      {t}
                    </span>
                  ))}
                </div>
              )}
            </div>
            <dl className="kv">
              {facts.map((f) => (
                <Fragment key={f.name}>
                  <dt>{f.name}</dt>
                  <dd>{f.value}</dd>
                </Fragment>
              ))}
              {work.bgmSubjectId > 0 && (
                <>
                  <dt>bgm</dt>
                  <dd>
                    <a className="link" href={`https://bgm.tv/subject/${work.bgmSubjectId}`} target="_blank" rel="noreferrer">
                      查看条目
                    </a>
                  </dd>
                </>
              )}
            </dl>
          </section>
        </div>

        <section className="work__section accordion" aria-label="更多">
          {info('credits', '制作人员与声优', <Credits workId={work.id} />)}
          {info(
            'sources',
            <>
              下载源
              {work.sourceState === 'pending' && <span className="chip chip--pref">待确认</span>}
            </>,
            <SourcePanel work={work} />,
          )}
          {info(
            'prefs',
            '这部番的设置',
            <WorkPrefsForm
              key={work.id}
              workId={work.id}
              titleAuto={work.titleAuto}
              titleOverride={work.titleOverride}
              subgroupPref={work.subgroupPref}
              autoDownload={work.autoDownload}
              autoEpFrom={work.autoEpFrom}
              autoEpTo={work.autoEpTo}
              excludes={work.excludes}
              subgroups={knownSubgroups}
              merged={data?.merged ?? []}
              onSaved={invalidate}
            />,
          )}
          {info('history', '改动记录', <WorkHistory workId={work.id} episodes={episodes} />)}
        </section>
      </div>

      <MetadataDialogs target={{ scope: 'work', work }} dialog={metaDialog} onClose={() => setMetaDialog(null)} />

      <VersionsSheet
        episode={versionsEp}
        episodes={episodes}
        onClose={() => setVersionsEp(null)}
        onChanged={() => {
          setVersionsEp(null)
          invalidate()
        }}
      />

      <SubgroupSheet
        open={!!pickEp}
        refreshing={data?.refreshing}
        work={work}
        episode={pickEp}
        busy={createTask.isPending}
        onClose={() => setPickEp(null)}
        onConfirm={async (release) => {
          if (!pickEp) return
          await createTask.mutateAsync({
            workId: work.id,
            episodeId: pickEp.id,
            releaseId: release.id,
          })
          setPickEp(null)
        }}
      />

      <Sheet
        open={batchOpen}
        onClose={() => setBatchOpen(false)}
        title="批量下载"
        subtitle={undownloaded.length > 0 ? `${work.titleCn} · ${undownloaded.length} 集未下载` : work.titleCn}
        footer={
          <>
            <button type="button" className="btn btn--subtle" onClick={() => setBatchOpen(false)}>
              取消
            </button>
            {batchTab === 'eps' ? (
              <button
                type="button"
                className="btn btn--primary"
                disabled={batchSel.size === 0}
                onClick={runBatch}
              >
                下载 {batchSel.size} 集
              </button>
            ) : (
              <button
                type="button"
                className="btn btn--primary"
                disabled={batchPack === null}
                onClick={runPack}
              >
                下载这个合集
              </button>
            )}
          </>
        }
      >
        {undownloaded.length > 0 && packs.length > 0 && (
          <Pills
            tabs
            label="下载方式"
            className="batch__tabs"
            items={[
              { key: 'eps', label: '逐集', count: undownloaded.length },
              { key: 'packs', label: '合集', count: packs.length },
            ]}
            value={batchTab}
            onChange={(key: 'eps' | 'packs') => setBatchTab(key)}
          />
        )}

        {batchTab === 'packs' ? (
          <PackList packs={packs} pref={work.subgroupPref} selected={batchPack} onSelect={setBatchPack} />
        ) : (
          <>
            <div className="field batch__group">
              <label className="field__label" htmlFor="batch-subgroup">
                字幕组
              </label>
              <Select
                id="batch-subgroup"
                value={batchSubgroup}
                onChange={setBatchSubgroup}
                options={batchSubgroups.map((sg) => ({ value: sg, label: sg === work.subgroupPref ? `${sg}（上次使用）` : sg }))}
              />
              <span className="field__hint">缺的集会改用其他字幕组</span>
            </div>

            <EpisodePicker episodes={undownloaded} busy={downloadingEps} selected={batchSel} onChange={setBatchSel} />
          </>
        )}
      </Sheet>
    </div>
  )
}
