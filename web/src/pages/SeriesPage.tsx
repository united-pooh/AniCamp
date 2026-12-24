import { img } from '../lib/art'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import { Poster } from '../components/Poster'
import { SeriesBatchSheet } from '../components/SeriesBatchSheet'
import { useToast } from '../components/Toast'
import { COLLECTION_LABEL, formatDateFull, pct, seasonLabel } from '../lib/format'
import { seriesQuery } from '../lib/pageQueries'

export function SeriesPage() {
  const { id } = useParams()
  const seriesId = Number(id)
  const qc = useQueryClient()
  const toast = useToast()

  const { data, isLoading } = useQuery({
    ...seriesQuery(seriesId),
    enabled: Number.isFinite(seriesId) && seriesId > 0,
  })

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: ['series'] })
    qc.invalidateQueries({ queryKey: ['home'] })
    qc.invalidateQueries({ queryKey: ['works'] })
  }

  // 整系列设为在看 / 取消（B3 系列级动作；收藏状态见 D26）
  const doingAll = useMutation({
    mutationFn: async (doing: boolean) => {
      if (!data) return 0
      let n = 0
      for (const w of data.works) {
        const want = doing ? 'doing' : ''
        if (doing ? w.collection === 'doing' : w.collection !== 'doing') continue
        await api.setCollection(w.id, want)
        n++
      }
      return n
    },
    onSuccess: (n) => {
      toast.push(n > 0 ? `已更新 ${n} 部作品的收藏状态` : '收藏状态没有变化')
      invalidate()
    },
  })

  const navigate = useNavigate()
  const [editing, setEditing] = useState(false)
  const [batchOpen, setBatchOpen] = useState(false)
  const [name, setName] = useState('')
  const [order, setOrder] = useState<number[]>([])
  const [splitSel, setSplitSel] = useState<Set<number>>(new Set())
  const [mergeFrom, setMergeFrom] = useState(0)
  const { data: allSeries } = useQuery({ queryKey: ['series'], queryFn: api.series, enabled: editing })

  const saveEdit = useMutation({
    mutationFn: () => api.editSeries(seriesId, { name: name.trim(), workIds: order }),
    onSuccess: () => {
      toast.push('已保存系列', 'success')
      setEditing(false)
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const removeWork = useMutation({
    mutationFn: (workId: number) => api.removeFromSeries(seriesId, workId),
    onSuccess: (_, workId) => {
      setOrder((o) => o.filter((x) => x !== workId))
      toast.push('已移出系列')
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const merge = useMutation({
    mutationFn: () => api.mergeSeries(seriesId, mergeFrom),
    onSuccess: (sr) => {
      toast.push('已合并', 'success')
      setOrder(sr.works.map((w) => w.id))
      setMergeFrom(0)
      invalidate()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })
  const split = useMutation({
    mutationFn: () => api.createSeries(`${name.trim() || data?.name} · 拆分`, [...splitSel]),
    onSuccess: (r) => {
      toast.push('已拆成新系列', 'success')
      invalidate()
      navigate(`/series/${r.id}`)
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  if (isLoading || !data) {
    return (
      <div className="page">
        <div className="skeleton" style={{ height: 220 }} />
      </div>
    )
  }

  const first = data.works[0]
  const lastWork = data.works.find((w) => w.id === data.progress.lastWorkId)
  const lastEp = data.progress.lastEpisodeId
  const allDoing = data.works.every((w) => w.collection === 'doing')
  const startEdit = () => {
    setName(data.name)
    setOrder(data.works.map((w) => w.id))
    setSplitSel(new Set())
    setEditing(true)
  }
  const move = (i: number, d: -1 | 1) =>
    setOrder((o) => {
      const next = [...o]
      const j = i + d
      if (j < 0 || j >= next.length) return o
      ;[next[i], next[j]] = [next[j], next[i]]
      return next
    })
  const byId = new Map(data.works.map((w) => [w.id, w]))

  return (
    <div>
      <section className="series-hero" data-zoom-hero={first?.bannerUrl ? `series-${seriesId}` : undefined}>
        <div className="series-hero__bg" aria-hidden>
          {first?.bannerUrl && <img src={img(first.bannerUrl)} alt="" />}
        </div>
        <div className="series-hero__scrim" aria-hidden />
        <div className="series-hero__body">
          <span className="eyebrow">系列</span>
          <h1 className="series-hero__title">{data.name}</h1>
          <div className="series-hero__stats">
            <span>{data.works.length} 部作品</span>
            <span>·</span>
            <span>
              已看 {data.progress.watchedEpisodes} / {data.progress.totalEpisodes} 话
            </span>
            <span>·</span>
            <span>已下载 {data.progress.downloadedEpisodes} 话</span>
          </div>

          {lastWork && lastEp > 0 && (
            <p className="dim" style={{ fontSize: 14 }}>
              上次看到《{lastWork.titleCn}》
              {data.progress.lastDurationSec > 0 &&
                ` · ${Math.round(pct(data.progress.lastPositionSec, data.progress.lastDurationSec))}%`}
            </p>
          )}

          <div className="work__actions">
            <button
              type="button"
              className="btn btn--primary"
              onClick={() => doingAll.mutate(!allDoing)}
              disabled={doingAll.isPending}
            >
              {allDoing ? '整系列取消在看' : '整系列设为在看'}
            </button>
            <button type="button" className="btn btn--ghost" onClick={() => setBatchOpen(true)}>
              批量下载
            </button>
            <button type="button" className="btn btn--ghost" onClick={() => (editing ? setEditing(false) : startEdit())}>
              {editing ? '取消编辑' : '编辑系列'}
            </button>
            {lastWork && (
              <Link className="btn btn--ghost" to={`/works/${lastWork.id}`}>
                跳到上次那部
              </Link>
            )}
          </div>
        </div>
      </section>

      {editing && (
        <section className="card series-edit" aria-label="编辑系列">
          <p className="card__desc">编辑过的系列不会再被自动聚类改动；归档目录在下载时已经定死，不会因为改名而搬移。</p>
          <div className="field">
            <label className="field__label" htmlFor="series-name">
              系列名
            </label>
            <input id="series-name" className="input" value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="series-edit__list">
            {order.map((wid, i) => {
              const w = byId.get(wid)
              if (!w) return null
              return (
                <div key={wid} className="series-edit__row">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={splitSel.has(wid)}
                      onChange={(e) =>
                        setSplitSel((sel) => {
                          const next = new Set(sel)
                          if (e.target.checked) next.add(wid)
                          else next.delete(wid)
                          return next
                        })
                      }
                      aria-label={`选中 ${w.titleCn} 用于拆分`}
                    />
                  </label>
                  <span className="clamp-1">
                    {i + 1}. {w.titleCn}
                  </span>
                  <button type="button" className="btn btn--subtle btn--sm" onClick={() => move(i, -1)} disabled={i === 0} aria-label="上移">
                    ↑
                  </button>
                  <button
                    type="button"
                    className="btn btn--subtle btn--sm"
                    onClick={() => move(i, 1)}
                    disabled={i === order.length - 1}
                    aria-label="下移"
                  >
                    ↓
                  </button>
                  <button type="button" className="btn btn--subtle btn--sm" onClick={() => removeWork.mutate(wid)}>
                    移出
                  </button>
                </div>
              )
            })}
          </div>
          <div className="sources__form">
            <select
              className="select"
              value={mergeFrom}
              onChange={(e) => setMergeFrom(Number(e.target.value))}
              aria-label="合并另一个系列"
            >
              <option value={0}>把另一个系列并进来…</option>
              {(allSeries?.series ?? [])
                .filter((sr) => sr.id !== seriesId)
                .map((sr) => (
                  <option key={sr.id} value={sr.id}>
                    {sr.name}（{sr.works.length} 部）
                  </option>
                ))}
            </select>
            <button type="button" className="btn btn--subtle" disabled={!mergeFrom || merge.isPending} onClick={() => merge.mutate()}>
              合并
            </button>
            <button
              type="button"
              className="btn btn--subtle"
              disabled={splitSel.size === 0 || splitSel.size === order.length || split.isPending}
              onClick={() => split.mutate()}
            >
              把选中的 {splitSel.size} 部拆成新系列
            </button>
          </div>
          <div>
            <button type="button" className="btn btn--primary" disabled={!name.trim() || saveEdit.isPending} onClick={() => saveEdit.mutate()}>
              保存名字和顺序
            </button>
          </div>
        </section>
      )}

      <SeriesBatchSheet series={data} open={batchOpen} onClose={() => setBatchOpen(false)} />

      <section className="timeline" aria-label="系列时间线">
        {data.works.map((w, i) => (
          <div
            key={w.id}
            className={`timeline__item ${w.id === data.progress.lastWorkId ? 'timeline__item--current' : ''}`}
          >
            <span className="timeline__dot" aria-hidden />
            <Link className="timeline__card" to={`/works/${w.id}`}>
              {/* 系列没有横幅时，点进来的海报落在第一部上 */}
              <div
                className="timeline__poster"
                data-zoom={`work-${w.id}`}
                data-zoom-hero={i === 0 && !w.bannerUrl ? `series-${seriesId}` : undefined}
              >
                <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} ratio="poster" eager={i === 0} />
              </div>
              <div className="timeline__body">
                <span className="eyebrow">
                  {i === 0 ? '最早' : i === data.works.length - 1 ? '最新' : `第 ${i + 1} 部`}
                </span>
                <span className="timeline__title">{w.titleCn}</span>
                <div className="timeline__meta">
                  <span>{formatDateFull(w.airDate) || seasonLabel(w.season, w.year)}</span>
                  <span>{w.stat.totalMain} 话</span>
                  <span>已下载 {w.stat.downloadedMain}</span>
                  <span>已看 {w.stat.watchedMain}</span>
                  {w.collection && <span className="chip chip--pref">{COLLECTION_LABEL[w.collection]}</span>}
                </div>
                <div className="meter" style={{ maxWidth: 260 }}>
                  <span
                    className="meter__fill"
                    style={{ width: `${pct(w.stat.watchedMain, w.stat.totalMain)}%` }}
                  />
                </div>
                {w.stat.lastEpisodeId > 0 && (
                  <span className="dim" style={{ fontSize: 12.5 }}>
                    上次看到这一部 ·{' '}
                    {Math.round(pct(w.stat.lastPositionSec, w.stat.lastDurationSec))}%
                  </span>
                )}
              </div>
            </Link>
          </div>
        ))}
      </section>
    </div>
  )
}
