import { img } from '../lib/art'
import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { motion, useReducedMotion, useScroll, useTransform } from 'framer-motion'
import { api } from '../api/client'
import type { Episode, FileItem, Release } from '../api/types'
import { CollectionMenu, useCollection } from '../components/CollectionMenu'
import { Credits } from '../components/Credits'
import { SourcePanel } from '../components/SourcePanel'
import { ImageEditor, MetadataDialog } from '../components/MetadataDialogs'
import { VersionsSheet } from '../components/VersionsSheet'
import { WorkPrefsForm } from '../components/WorkPrefsForm'
import { EpisodeCard } from '../components/EpisodeCard'
import { Icon } from '../components/Icon'
import { PackList } from '../components/PackList'
import { Poster } from '../components/Poster'
import { Rail } from '../components/Rail'
import { Sheet } from '../components/Sheet'
import { SubgroupSheet } from '../components/SubgroupSheet'
import { useToast } from '../components/Toast'
import {
  COLLECTION_LABEL,
  epLabel,
  episodeTitle,
  formatAir,
  formatDateFull,
  formatDuration,
  formatRemain,
  packRange,
  pct,
  seasonLabel,
  WEEKDAYS,
} from '../lib/format'

type Category = 'main' | 'sp' | 'extra'

const GRID_STEP = 48

export function WorkPage() {
  const { id } = useParams()
  const workId = Number(id)
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const reduce = useReducedMotion()
  const heroRef = useRef<HTMLElement>(null)
  const statusRef = useRef<HTMLDivElement>(null)

  const { data, isLoading } = useQuery({
    queryKey: ['work', workId],
    queryFn: () => api.work(workId),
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

  const [category, setCategory] = useState<Category>('main')
  const [showAll, setShowAll] = useState(false)
  const [gridLimit, setGridLimit] = useState(GRID_STEP)
  const [pickEp, setPickEp] = useState<Episode | null>(null)
  const [batchOpen, setBatchOpen] = useState(false)
  const [batchSel, setBatchSel] = useState<Set<number>>(new Set())
  const [batchSubgroup, setBatchSubgroup] = useState('')
  const [batchTab, setBatchTab] = useState<'eps' | 'packs'>('eps')
  const [batchPack, setBatchPack] = useState<number | null>(null)
  const [batchBusy, setBatchBusy] = useState(false)
  const [openInfo, setOpenInfo] = useState<Record<string, boolean>>({ summary: true })
  const [statusMenu, setStatusMenu] = useState(false)
  const [metaDialog, setMetaDialog] = useState<'refresh' | 'images' | null>(null)
  const [versionsEp, setVersionsEp] = useState<Episode | null>(null)

  const { scrollYProgress } = useScroll({ target: heroRef, offset: ['start start', 'end start'] })
  const bgOpacity = useTransform(scrollYProgress, [0, 1], [1, 0.18])
  const bgY = useTransform(scrollYProgress, [0, 1], ['0%', reduce ? '0%' : '16%'])

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: ['work', workId] })
    qc.invalidateQueries({ queryKey: ['tasks'] })
    qc.invalidateQueries({ queryKey: ['home'] })
  }

  const createTask = useMutation({
    mutationFn: api.createTask,
    onSuccess: (t) => {
      toast.push(`已下发：${t.logicalName}`, 'success')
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

  const work = data?.work
  const episodes = useMemo(() => data?.episodes ?? [], [data])
  const packs = useMemo(() => data?.packs ?? [], [data])

  const byCategory = useMemo(() => {
    const main = episodes.filter((e) => e.type === 0)
    const sp = episodes.filter((e) => e.type === 1)
    const extra = episodes.filter((e) => e.type >= 2)
    return { main, sp, extra }
  }, [episodes])

  const current = byCategory[category]

  // 从首页带着 ?eps= 进来：展开到能看见高亮的集，并滚过去
  const scrolled = useRef(false)
  useEffect(() => {
    if (!data || scrolled.current || highlight.size === 0) return
    const idx = byCategory.main.findIndex((e) => highlight.has(e.id))
    if (idx < 0) return
    scrolled.current = true
    setCategory('main')
    if (idx >= 14) {
      setShowAll(true)
      setGridLimit(Math.max(GRID_STEP, idx + 8))
    }
    window.setTimeout(() => {
      document.getElementById(`ep-${byCategory.main[idx].id}`)?.scrollIntoView({ behavior: 'smooth', block: 'center' })
    }, 120)
  }, [data, highlight, byCategory.main])

  const resume = useMemo(() => {
    const withFiles = byCategory.main.filter((e) => e.files.length > 0)
    const inProgress = withFiles.find((e) => e.progress && !e.progress.finished)
    return inProgress ?? withFiles[0] ?? null
  }, [byCategory.main])

  const lastSeen = useMemo(() => {
    return episodes
      .filter((e) => e.progress && e.progress.positionSec > 0)
      .sort((a, b) => (a.progress!.updatedAt < b.progress!.updatedAt ? 1 : -1))[0]
  }, [episodes])

  const undownloaded = useMemo(
    () => byCategory.main.filter((e) => e.aired && e.files.length === 0 && e.releases.length > 0),
    [byCategory.main],
  )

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

  if (isLoading || !work) {
    return (
      <div>
        <div className="work__hero">
          <div className="skeleton" style={{ position: 'absolute', inset: 0, borderRadius: 0 }} />
        </div>
      </div>
    )
  }

  const bg = work.bannerUrl || work.coverUrl
  const hasBanner = Boolean(work.bannerUrl)
  const series = data?.series?.[0]

  const primaryLabel = resume
    ? resume.progress && !resume.progress.finished
      ? `继续 ${epLabel(resume.type, resume.epNo)} · ${formatRemain(
          resume.progress.positionSec,
          resume.progress.durationSec,
        )}`
      : `播放 ${epLabel(resume.type, resume.epNo)}`
    : '选集下载'

  const onPlay = (file: FileItem) => navigate(`/play/${file.id}`)

  const openBatch = () => {
    setBatchSel(new Set(undownloaded.map((e) => e.id)))
    setBatchSubgroup(work.subgroupPref || batchSubgroups[0] || '')
    // 没有可逐集下载的集、却有合集时（完结番常见），直接打开合集页
    setBatchTab(undownloaded.length === 0 && packs.length > 0 ? 'packs' : 'eps')
    const pref = packs.find((p) => p.subgroup === work.subgroupPref) ?? packs[0]
    setBatchPack(pref ? pref.id : null)
    setBatchOpen(true)
  }

  const runBatch = async () => {
    const targets = undownloaded.filter((e) => batchSel.has(e.id))
    let ok = 0
    for (const e of targets) {
      const rel: Release | undefined =
        e.releases.find((r) => r.subgroup === batchSubgroup) ?? e.releases[0]
      if (!rel) continue
      try {
        await api.createTask({ workId, episodeId: e.id, releaseId: rel.id })
        ok++
      } catch {
        /* 单条失败不阻断整批 */
      }
    }
    setBatchOpen(false)
    toast.push(`已下发 ${ok} 集`, 'success')
    invalidate()
  }

  const runPack = async () => {
    const pack = packs.find((p) => p.id === batchPack)
    if (!pack) return
    setBatchBusy(true)
    try {
      await api.createTask({ workId, episodeId: pack.episodeId, releaseId: pack.id })
      setBatchOpen(false)
      toast.push(`已下发：${packRange(pack)}合集 · ${pack.subgroup}`, 'success')
      invalidate()
    } catch (e) {
      toast.push((e as Error).message, 'error')
    } finally {
      setBatchBusy(false)
    }
  }

  const visible = showAll ? current.slice(0, gridLimit) : current.slice(0, 14)

  return (
    <div className="work">
      <section className="work__hero" ref={heroRef}>
        <motion.div
          className={`work__hero-bg ${hasBanner ? '' : 'work__hero-bg--blur'}`}
          style={{ opacity: bgOpacity, y: bgY }}
          initial={{ opacity: 0, scale: reduce ? 1 : 1.06 }}
          animate={{ opacity: 1, scale: 1 }}
          transition={{ duration: 0.6, ease: [0.2, 0.8, 0.2, 1] }}
        >
          {bg ? (
            <img src={img(bg)} alt="" />
          ) : (
            <div
              style={{
                width: '100%',
                height: '100%',
                background: `radial-gradient(120% 90% at 20% 0%, ${work.accentColor || '#ff7a45'}55, transparent 62%), linear-gradient(160deg,#1b1e27,#0f1116)`,
              }}
            />
          )}
        </motion.div>
        <div className="work__hero-scrim" aria-hidden />

        {!hasBanner && work.coverUrl && (
          <motion.div
            className="hero__poster"
            initial={{ opacity: 0, y: reduce ? 0 : 22 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.5, delay: 0.1, ease: [0.2, 0.8, 0.2, 1] }}
          >
            <Poster src={work.coverUrl} title={work.titleCn} accent={work.accentColor} ratio="poster" />
          </motion.div>
        )}

        <div className="work__hero-body">
          <span className="eyebrow">
            {seasonLabel(work.season, work.year)}
            {work.weekday > 0 ? ` · ${WEEKDAYS[work.weekday]}` : ''}
          </span>
          <h1 className="work__title">{work.titleCn}</h1>
          {work.titleOrig && work.titleOrig !== work.titleCn && (
            <p className="work__orig">{work.titleOrig}</p>
          )}

          <div className="hero__meta">
            {work.studio && <span>{work.studio}</span>}
            {work.rating > 0 && (
              <>
                <span className="hero__sep">·</span>
                <span>★ {work.rating.toFixed(1)}</span>
              </>
            )}
            <span className="hero__sep">·</span>
            <span>{work.stat.totalMain} 话</span>
            {work.stat.downloadedMain > 0 && (
              <>
                <span className="hero__sep">·</span>
                <span>已下载 {work.stat.downloadedMain} 话</span>
              </>
            )}
          </div>

          <div className="work__actions">
            <button
              type="button"
              className="btn btn--primary btn--lg"
              onClick={() => {
                if (resume) onPlay(resume.files[0])
                else document.getElementById('episodes')?.scrollIntoView({ behavior: 'smooth' })
              }}
            >
              <Icon name="play" size={16} />
              {primaryLabel}
            </button>
            <div
              className={`statusbtn ${work.collection ? 'statusbtn--active' : ''}`}
              ref={statusRef}
            >
              <button
                type="button"
                className="btn btn--lg statusbtn__main"
                onClick={() => (work.collection ? setStatusMenu((v) => !v) : collection.status.mutate('doing'))}
                aria-haspopup={work.collection ? 'menu' : undefined}
                aria-expanded={work.collection ? statusMenu : undefined}
              >
                <Icon name={work.collection ? 'check' : 'plus'} size={16} />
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
                <Icon name="chevron-down" size={16} />
              </button>
              {statusMenu && (
                <CollectionMenu work={work} onClose={() => setStatusMenu(false)} anchor={statusRef} onMetadata={setMetaDialog} />
              )}
            </div>
            <button
              type="button"
              className={`btn btn--ghost btn--lg ${work.favorite ? 'btn--active' : ''}`}
              aria-pressed={work.favorite}
              aria-label={work.favorite ? '移出最爱' : '加入最爱'}
              onClick={() => collection.favorite.mutate(!work.favorite)}
            >
              {work.favorite ? '♥' : '♡'}
            </button>
            <button type="button" className="btn btn--ghost btn--lg" onClick={openBatch}>
              <Icon name="tasks" size={16} />
              批量下载
            </button>
          </div>

          <div className="work__progress">
            <div className="work__progress-line">
              <span>
                {lastSeen
                  ? `上次看到 ${epLabel(lastSeen.type, lastSeen.epNo)} · ${Math.round(
                      pct(lastSeen.progress!.positionSec, lastSeen.progress!.durationSec),
                    )}%`
                  : '从第 1 集开始'}
              </span>
              {lastSeen && (
                <span className="mono">
                  {formatDuration(lastSeen.progress!.positionSec)} /{' '}
                  {formatDuration(lastSeen.progress!.durationSec)}
                </span>
              )}
            </div>
            <div className="meter">
              <span
                className="meter__fill"
                style={{
                  width: `${
                    lastSeen
                      ? pct(lastSeen.progress!.positionSec, lastSeen.progress!.durationSec)
                      : 0
                  }%`,
                }}
              />
            </div>
          </div>
        </div>
      </section>

      {/* 季 / 分类选择器 + 剧集 rail */}
      <section className="work__section" id="episodes">
        <div className="work__section-head">
          <h2 className="work__section-title">剧集</h2>
          <span className="work__section-note">
            {data?.refreshing ? '正在从蜜柑拉取字幕组… · ' : ''}已放送 {byCategory.main.filter((e) => e.aired).length} /{' '}
            {byCategory.main.length} 话
          </span>
        </div>

        <div className="pills" role="tablist" aria-label="分类">
          {(
            [
              ['main', `正片`, byCategory.main.length],
              ['sp', `特别篇`, byCategory.sp.length],
              ['extra', `特典 · OP/ED/PV`, byCategory.extra.length],
            ] as [Category, string, number][]
          ).map(([key, label, n]) => (
            <button
              key={key}
              type="button"
              role="tab"
              aria-selected={category === key}
              className={`pill ${category === key ? 'pill--active' : ''}`}
              onClick={() => {
                setCategory(key)
                setShowAll(false)
                setGridLimit(GRID_STEP)
              }}
            >
              {label}
              <span className="dim" style={{ marginLeft: 6 }}>
                {n}
              </span>
            </button>
          ))}
        </div>

        {current.length === 0 ? (
          <div className="empty">
            <p className="empty__title">这个分类下还没有内容</p>
            <p>合集种子里的 SP / NCOP / NCED 下载完成后会出现在这里。</p>
          </div>
        ) : (
          <Rail
            title={category === 'main' ? '正片' : category === 'sp' ? '特别篇' : '特典'}
            subtitle={showAll ? '全部' : '横滑查看更多'}
            className="rail--inpage"
            itemWidth="272px"
            action={
              <button
                type="button"
                className="btn btn--subtle btn--sm"
                onClick={() => setShowAll((v) => !v)}
              >
                {showAll ? '收起' : `查看全部 ${current.length} 集`}
              </button>
            }
          >
            {visible.map((ep) => (
              <EpisodeCard
                key={ep.id}
                work={work}
                episode={ep}
                onPlay={onPlay}
                onPick={setPickEp}
                onMark={(e, finished) => mark.mutate({ episodeId: e.id, finished })}
                onReset={(e) => reset.mutate(e.id)}
                onVersions={setVersionsEp}
                highlight={highlight.has(ep.id)}
              />
            ))}
          </Rail>
        )}

        {showAll && current.length > gridLimit && (
          <div style={{ display: 'grid', placeItems: 'center', marginTop: 18 }}>
            <button
              type="button"
              className="btn btn--ghost"
              onClick={() => setGridLimit((n) => n + GRID_STEP)}
            >
              再显示 {Math.min(GRID_STEP, current.length - gridLimit)} 集
            </button>
          </div>
        )}
      </section>

      {/* 系列区块 */}
      {series && (
        <section className="work__section">
          <div className="work__section-head">
            <h2 className="work__section-title">系列</h2>
            <Link className="btn btn--subtle btn--sm" to={`/series/${series.id}`}>
              进入系列页 →
            </Link>
          </div>
          <div className="seriesblock">
            <div className="seriesblock__head">
              <span className="seriesblock__name">{series.name}</span>
              <span className="dim">
                {series.works.length} 部 · 已看 {series.progress.watchedEpisodes}/
                {series.progress.totalEpisodes} 话
              </span>
            </div>
            <div className="seriesblock__list">
              {series.works.map((w) => (
                <Link
                  key={w.id}
                  to={`/works/${w.id}`}
                  className={`seriesblock__item ${w.id === work.id ? 'seriesblock__item--current' : ''}`}
                >
                  <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} ratio="poster" />
                  <span className="clamp-2">{w.titleCn}</span>
                  <span className="mono" style={{ fontSize: 11.5 }}>
                    {w.stat.watchedMain}/{w.stat.totalMain}
                  </span>
                </Link>
              ))}
            </div>
          </div>
        </section>
      )}

      {/* 详情区 */}
      <section className="work__section" style={{ marginBottom: 60 }}>
        <div className="work__section-head">
          <h2 className="work__section-title">详情</h2>
        </div>
        <div className="accordion">
          <div className="accordion__item">
            <button
              type="button"
              className="accordion__trigger"
              aria-expanded={!!openInfo.summary}
              onClick={() => setOpenInfo((s) => ({ ...s, summary: !s.summary }))}
            >
              <span>简介</span>
              <span className="accordion__chev" aria-hidden>
                <Icon name="chevron-down" size={16} />
              </span>
            </button>
            {openInfo.summary && (
              <div className="accordion__panel">
                <p className="work__summary">{work.summary || '暂无简介。'}</p>
                {work.tags.length > 0 && (
                  <div className="tagrow" style={{ marginTop: 14 }}>
                    {work.tags.map((t) => (
                      <span key={t} className="tag">
                        {t}
                      </span>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>

          <div className="accordion__item">
            <button
              type="button"
              className="accordion__trigger"
              aria-expanded={!!openInfo.air}
              onClick={() => setOpenInfo((s) => ({ ...s, air: !s.air }))}
            >
              <span>放送信息</span>
              <span className="accordion__chev" aria-hidden>
                <Icon name="chevron-down" size={16} />
              </span>
            </button>
            {openInfo.air && (
              <div className="accordion__panel">
                <dl className="kv">
                  <dt>首播</dt>
                  <dd>{formatDateFull(work.airDate) || '未知'}</dd>
                  <dt>放送日</dt>
                  <dd>{work.weekday > 0 ? WEEKDAYS[work.weekday] : '未知'}</dd>
                  <dt>季度</dt>
                  <dd>{seasonLabel(work.season, work.year)}</dd>
                  <dt>制作</dt>
                  <dd>{work.studio || '未知'}</dd>
                  <dt>形式</dt>
                  <dd>{work.format || '未知'}</dd>
                  <dt>状态</dt>
                  <dd>
                    {work.status === 'RELEASING'
                      ? '放送中'
                      : work.status === 'FINISHED'
                        ? '已完结'
                        : work.status === 'NOT_YET_RELEASED'
                          ? '未开播'
                          : work.status}
                  </dd>
                  {work.stat.nextAirAt && (
                    <>
                      <dt>下一集</dt>
                      <dd>{formatAir(work.stat.nextAirAt, '')}</dd>
                    </>
                  )}
                  <dt>字幕组偏好</dt>
                  <dd>{work.subgroupPref || '尚未选择（下载时自动记住）'}</dd>
                  <dt>bgm 条目</dt>
                  <dd>
                    {work.bgmSubjectId > 0 ? (
                      <a href={`https://bgm.tv/subject/${work.bgmSubjectId}`} target="_blank" rel="noreferrer">
                        #{work.bgmSubjectId}
                      </a>
                    ) : (
                      '无'
                    )}
                  </dd>
                </dl>
              </div>
            )}
          </div>

          <div className="accordion__item">
            <button
              type="button"
              className="accordion__trigger"
              aria-expanded={!!openInfo.credits}
              onClick={() => setOpenInfo((s) => ({ ...s, credits: !s.credits }))}
            >
              <span>制作人员与声优</span>
              <span className="accordion__chev" aria-hidden>
                <Icon name="chevron-down" size={16} />
              </span>
            </button>
            {openInfo.credits && (
              <div className="accordion__panel">
                <Credits workId={work.id} />
              </div>
            )}
          </div>

          <div className="accordion__item">
            <button
              type="button"
              className="accordion__trigger"
              aria-expanded={!!openInfo.sources}
              onClick={() => setOpenInfo((s) => ({ ...s, sources: !s.sources }))}
            >
              <span>
                下载源
                {work.sourceState === 'pending' && <span className="chip chip--pref">待确认</span>}
              </span>
              <span className="accordion__chev" aria-hidden>
                <Icon name="chevron-down" size={16} />
              </span>
            </button>
            {openInfo.sources && (
              <div className="accordion__panel">
                <SourcePanel work={work} />
              </div>
            )}
          </div>

          <div className="accordion__item">
            <button
              type="button"
              className="accordion__trigger"
              aria-expanded={!!openInfo.prefs}
              onClick={() => setOpenInfo((s) => ({ ...s, prefs: !s.prefs }))}
            >
              <span>这部番的设置</span>
              <span className="accordion__chev" aria-hidden>
                <Icon name="chevron-down" size={16} />
              </span>
            </button>
            {openInfo.prefs && (
              <div className="accordion__panel">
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
                  onSaved={invalidate}
                />
              </div>
            )}
          </div>
        </div>
      </section>

      {metaDialog === 'refresh' && <MetadataDialog target={{ scope: 'work', work }} onClose={() => setMetaDialog(null)} />}
      {metaDialog === 'images' && <ImageEditor target={{ scope: 'work', work }} onClose={() => setMetaDialog(null)} />}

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
        subtitle={`${work.titleCn} · 共 ${undownloaded.length} 集未下载`}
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
                下发所选（{batchSel.size}）
              </button>
            ) : (
              <button
                type="button"
                className="btn btn--primary"
                disabled={batchPack === null || batchBusy}
                onClick={runPack}
              >
                {batchBusy ? '下发中…' : '下载这个合集'}
              </button>
            )}
          </>
        }
      >
        <div className="pills batch__tabs" role="tablist" aria-label="下载方式">
          {(
            [
              ['eps', '逐集', undownloaded.length],
              ['packs', '合集', packs.length],
            ] as ['eps' | 'packs', string, number][]
          ).map(([key, label, n]) => (
            <button
              key={key}
              type="button"
              role="tab"
              aria-selected={batchTab === key}
              className={`pill ${batchTab === key ? 'pill--active' : ''}`}
              onClick={() => setBatchTab(key)}
            >
              {label}
              <span className="dim" style={{ marginLeft: 6 }}>
                {n}
              </span>
            </button>
          ))}
        </div>

        {batchTab === 'packs' ? (
          <>
            <p className="field__hint batch__hint">
              整季打包下载；下完按正片 / 特别篇 / NCOP·NCED 归到各自位置，文件不改名。已下载的集会多出一个版本。
            </p>
            <PackList packs={packs} pref={work.subgroupPref} selected={batchPack} onSelect={setBatchPack} />
          </>
        ) : (
          <>
            <div className="field" style={{ marginBottom: 16 }}>
              <label className="field__label" htmlFor="batch-subgroup">
                字幕组
              </label>
              <select
                id="batch-subgroup"
                className="select"
                value={batchSubgroup}
                onChange={(e) => setBatchSubgroup(e.target.value)}
              >
                {batchSubgroups.map((sg) => (
                  <option key={sg} value={sg}>
                    {sg}
                    {sg === work.subgroupPref ? '（上次使用）' : ''}
                  </option>
                ))}
              </select>
              <span className="field__hint">某一集没有该字幕组的版本时，会退回该集的第一个可用版本。</span>
            </div>

            <div className="relgroup__list">
              {undownloaded.map((e) => {
                const checked = batchSel.has(e.id)
                return (
                  <button
                    key={e.id}
                    type="button"
                    role="checkbox"
                    aria-checked={checked}
                    className={`rel ${checked ? 'rel--selected' : ''}`}
                    onClick={() =>
                      setBatchSel((prev) => {
                        const next = new Set(prev)
                        if (next.has(e.id)) next.delete(e.id)
                        else next.add(e.id)
                        return next
                      })
                    }
                  >
                    <span className="rel__radio" aria-hidden />
                    <span>
                      <span className="rel__name">
                        {epLabel(e.type, e.epNo)} · {episodeTitle(e)}
                      </span>
                      <span className="rel__meta">
                        {e.releases.find((r) => r.subgroup === batchSubgroup)?.resolution ?? e.releases[0]?.resolution}
                        {' · '}
                        {e.releases.length} 个可选版本
                      </span>
                    </span>
                    <span className="rel__right">
                      <span>{formatAir(e.airAt, e.airDate)}</span>
                    </span>
                  </button>
                )
              })}
            </div>
          </>
        )}
      </Sheet>
    </div>
  )
}
