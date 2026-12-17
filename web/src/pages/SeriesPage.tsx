import { Link, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import { Poster } from '../components/Poster'
import { useToast } from '../components/Toast'
import { formatDateFull, pct, seasonLabel } from '../lib/format'

export function SeriesPage() {
  const { id } = useParams()
  const seriesId = Number(id)
  const qc = useQueryClient()
  const toast = useToast()

  const { data, isLoading } = useQuery({
    queryKey: ['series', seriesId],
    queryFn: () => api.seriesDetail(seriesId),
    enabled: Number.isFinite(seriesId) && seriesId > 0,
  })

  const followAll = useMutation({
    mutationFn: async (follow: boolean) => {
      if (!data) return 0
      let n = 0
      for (const w of data.works) {
        if (w.followed === follow) continue
        await api.follow(w.id, follow)
        n++
      }
      return n
    },
    onSuccess: (n) => {
      toast.push(n > 0 ? `已更新 ${n} 部作品的追番状态` : '追番状态没有变化')
      qc.invalidateQueries({ queryKey: ['series', seriesId] })
      qc.invalidateQueries({ queryKey: ['home'] })
    },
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
  const allFollowed = data.works.every((w) => w.followed)

  return (
    <div>
      <section className="series-hero">
        <div className="series-hero__bg" aria-hidden>
          {first?.bannerUrl && <img src={first.bannerUrl} alt="" />}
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
              onClick={() => followAll.mutate(!allFollowed)}
              disabled={followAll.isPending}
            >
              {allFollowed ? '取消整系列追番' : '整系列加入追番'}
            </button>
            {lastWork && (
              <Link className="btn btn--ghost" to={`/works/${lastWork.id}`}>
                跳到上次那部
              </Link>
            )}
          </div>
        </div>
      </section>

      <section className="timeline" aria-label="系列时间线">
        {data.works.map((w, i) => (
          <div
            key={w.id}
            className={`timeline__item ${w.id === data.progress.lastWorkId ? 'timeline__item--current' : ''}`}
          >
            <span className="timeline__dot" aria-hidden />
            <Link className="timeline__card" to={`/works/${w.id}`}>
              <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} ratio="poster" />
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
                  {w.followed && <span className="chip chip--pref">追番中</span>}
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
