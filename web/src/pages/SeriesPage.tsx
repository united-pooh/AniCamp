import { hideBroken, img } from '../lib/art'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import { WithCollectionMenu } from '../components/CollectionMenu'
import { Icon } from '../components/Icon'
import { Lights } from '../components/Lights'
import { Poster } from '../components/Poster'
import { Select } from '../components/Select'
import { SeriesBatchSheet } from '../components/SeriesBatchSheet'
import { useToast } from '../components/Toast'
import { ambientStyle, useAmbient } from '../lib/ambient'
import { COLLECTION_LABEL, epNumber, formatDateFull, seasonLabel } from '../lib/format'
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

  const color = useAmbient(data?.works[0]?.coverUrl)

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
      <div className="work">
        <section className="work__hero">
          <div className="work__cover skeleton" data-zoom-hero="" />
        </section>
      </div>
    )
  }

  const next = data.works.find((w) => w.id === data.progress.lastWorkId && w.lights.playFile) ?? data.works.find((w) => w.lights.playFile)
  const banner = data.works.find((w) => w.bannerUrl)?.bannerUrl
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
    <div className="work" style={ambientStyle(color)}>
      <section className={`work__hero ${banner ? 'work__hero--banner' : ''}`}>
        {banner && (
          <div className="work__art" aria-hidden>
            <img key={img(banner)} src={img(banner)} alt="" onError={hideBroken} />
          </div>
        )}
        <div className="work__cover" data-zoom-hero={`series-${seriesId}`}>
          <Poster src={data.works[0]?.coverUrl} title={data.name} accent={data.works[0]?.accentColor} ratio="poster" eager />
        </div>
        <div className="work__body">
          <h1 className="work__title display">{data.name}</h1>
          <p className="work__meta">
            <span>{data.works.length} 部</span>
            <span>
              看过 {data.progress.watchedEpisodes} / {data.progress.totalEpisodes} 话
            </span>
            {data.progress.downloadedEpisodes > 0 && <span>已下载 {data.progress.downloadedEpisodes} 话</span>}
          </p>
          <div className="work__actions">
            {next && (
              <Link className="btn btn--play btn--lg" to={`/play/${next.lights.playFile}`}>
                <Icon name="play" />
                播放{next.titleCn === data.name ? '' : `《${next.titleCn}》`}第 {epNumber(next.lights.playEp)} 话
              </Link>
            )}
            <button
              type="button"
              className={`btn btn--lg ${next || allDoing ? 'btn--ghost' : 'btn--primary'}`}
              onClick={() => doingAll.mutate(!allDoing)}
              disabled={doingAll.isPending}
            >
              <Icon name={allDoing ? 'check' : 'plus'} />
              {allDoing ? '都在看' : '全部在看'}
            </button>
            <button type="button" className="btn btn--ghost btn--lg" onClick={() => setBatchOpen(true)}>
              <Icon name="tasks" size={20} />
              批量下载
            </button>
            <button type="button" className="btn btn--ghost btn--lg" onClick={() => (editing ? setEditing(false) : startEdit())}>
              {editing ? '取消编辑' : '编辑'}
            </button>
          </div>
        </div>
      </section>

      {editing && (
        <section className="card work__section series-edit" aria-label="编辑系列">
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
                  <button type="button" className="icon-btn" onClick={() => move(i, -1)} disabled={i === 0} aria-label="上移">
                    <Icon name="arrow-up" size={16} />
                  </button>
                  <button
                    type="button"
                    className="icon-btn"
                    onClick={() => move(i, 1)}
                    disabled={i === order.length - 1}
                    aria-label="下移"
                  >
                    <Icon name="arrow-down" size={16} />
                  </button>
                  <button type="button" className="btn btn--subtle btn--sm" onClick={() => removeWork.mutate(wid)}>
                    移出
                  </button>
                </div>
              )
            })}
          </div>
          <div className="sources__form">
            <Select
              value={mergeFrom}
              onChange={setMergeFrom}
              options={(allSeries?.series ?? [])
                .filter((sr) => sr.id !== seriesId)
                .map((sr) => ({ value: sr.id, label: `${sr.name}（${sr.works.length} 部）` }))}
              placeholder="把另一个系列并进来…"
              aria-label="合并另一个系列"
            />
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

      <ul className="work__section rows" aria-label="系列里的作品">
        {data.works.map((w) => (
          <li key={w.id} className="row">
            <WithCollectionMenu work={w}>
              <article className="row__body">
                <Link className="row__link" to={`/works/${w.id}`} aria-label={w.titleCn}>
                  <span className="row__cover" data-zoom={`work-${w.id}`}>
                    <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} />
                  </span>
                  <span className="row__text">
                    <span className="row__title">
                      <span className="clamp-2">{w.titleCn}</span>
                    </span>
                    <span className="row__status clamp-1">
                      {[
                        seasonLabel(w.season, w.year) || formatDateFull(w.airDate),
                        w.stat.totalMain > 0 && `${w.stat.totalMain} 话`,
                        w.collection && COLLECTION_LABEL[w.collection],
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </span>
                  </span>
                  <Lights lights={w.lights} />
                </Link>
                <span className="row__action">
                  {w.lights.playFile > 0 && (
                    <Link
                      className="playbtn"
                      to={`/play/${w.lights.playFile}`}
                      aria-label={`播放 ${w.titleCn} 第 ${epNumber(w.lights.playEp)} 话`}
                    >
                      <Icon name="play" size={16} />
                      <span className="num">{epNumber(w.lights.playEp)}</span>
                    </Link>
                  )}
                </span>
              </article>
            </WithCollectionMenu>
          </li>
        ))}
      </ul>
    </div>
  )
}
