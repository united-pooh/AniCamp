import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { motion, useReducedMotion } from 'framer-motion'
import { api } from '../api/client'
import type { ContinueItem, WeekDay, Work } from '../api/types'
import { Icon } from '../components/Icon'
import { Poster } from '../components/Poster'
import { Rail } from '../components/Rail'
import { WorkCard } from '../components/WorkCard'
import { epLabel, formatDuration, pct, seasonLabel, WEEKDAYS } from '../lib/format'
import { wideArt } from '../lib/art'

function Hero({ work, eyebrow }: { work: Work; eyebrow: string }) {
  const reduce = useReducedMotion()
  const hasBanner = Boolean(work.bannerUrl)

  return (
    <section className="hero">
      <motion.div
        className={`hero__bg ${hasBanner ? '' : 'hero__bg--blur'}`}
        initial={{ opacity: 0, scale: reduce ? 1 : 1.08 }}
        animate={{ opacity: 1, scale: 1 }}
        transition={{ duration: 0.7, ease: [0.2, 0.8, 0.2, 1] }}
      >
        {(work.bannerUrl || work.coverUrl) && (
          <img src={hasBanner ? work.bannerUrl : work.coverUrl} alt="" />
        )}
      </motion.div>
      <div className="hero__scrim" aria-hidden />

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

      <motion.div
        className="hero__body"
        initial={{ opacity: 0, y: reduce ? 0 : 18 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.45, delay: 0.06, ease: [0.2, 0.8, 0.2, 1] }}
      >
        <span className="hero__eyebrow">
          <span className="hero__eyebrow-dot" aria-hidden />
          {eyebrow}
        </span>
        <h1 className="hero__title">{work.titleCn}</h1>
        <div className="hero__meta">
          <span>{seasonLabel(work.season, work.year)}</span>
          {work.studio && (
            <>
              <span className="hero__sep">·</span>
              <span>{work.studio}</span>
            </>
          )}
          {work.rating > 0 && (
            <>
              <span className="hero__sep">·</span>
              <span>★ {work.rating.toFixed(1)}</span>
            </>
          )}
          <span className="hero__sep">·</span>
          <span>{work.stat.totalMain} 话</span>
        </div>
        {work.summary && <p className="hero__summary clamp-3">{work.summary}</p>}
        <div className="hero__actions">
          <Link className="btn btn--primary btn--lg" to={`/works/${work.id}`}>
            <Icon name="play" size={16} />
            查看详情
          </Link>
          <Link className="btn btn--ghost btn--lg" to={`/works/${work.id}`}>
            选集下载
          </Link>
        </div>
      </motion.div>
    </section>
  )
}

function ContinueCard({ item }: { item: ContinueItem }) {
  const p = pct(item.positionSec, item.durationSec)
  const remain = Math.max(0, item.durationSec - item.positionSec)
  const art = wideArt(item.bannerUrl, item.coverUrl)
  return (
    <Link className="continuecard" to={`/play/${item.fileId}`} aria-label={`继续观看 ${item.workTitle}`}>
      <Poster
        src={art.src}
        backdrop={art.backdrop}
        title={item.workTitle}
        accent={item.accentColor}
        ratio="wide"
      />
      <span className="continuecard__play" aria-hidden>
        <Icon name="play" size={14} />
      </span>
      <div className="continuecard__body">
        <span className="continuecard__title clamp-2">{item.workTitle}</span>
        <span className="continuecard__sub">
          看到 {epLabel(item.episodeType, item.episodeNo)} · {Math.round(p)}% · 剩{' '}
          {formatDuration(remain)}
        </span>
      </div>
      <span className="continuecard__bar" aria-hidden>
        <span className="continuecard__fill" style={{ width: `${p}%` }} />
      </span>
    </Link>
  )
}

function WeekCalendar({ week, today }: { week: WeekDay[]; today: number }) {
  return (
    <section className="rail">
      <header className="rail__head">
        <div className="rail__titles">
          <h2 className="rail__title">放送日历</h2>
          <span className="rail__subtitle">按星期 · 东京时间</span>
        </div>
      </header>
      <div className="week">
        {week.map((d) => (
          <div key={d.weekday} className={`week__day ${d.weekday === today ? 'week__day--today' : ''}`}>
            <div className="week__label">
              <span>
                {WEEKDAYS[d.weekday]}
                {d.weekday === today ? ' · 今日' : ''}
              </span>
              <span className="week__count">{d.works.length}</span>
            </div>
            {d.works.length === 0 && <span className="dim">无放送</span>}
            {d.works.map((w) => (
              <Link key={w.id} className="week__item" to={`/works/${w.id}`}>
                <div className="week__thumb">
                  <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} ratio="poster" />
                </div>
                <span className="week__name clamp-2">{w.titleCn}</span>
              </Link>
            ))}
          </div>
        ))}
      </div>
    </section>
  )
}

function HomeSkeleton() {
  return (
    <div>
      <div className="hero">
        <div className="skeleton" style={{ position: 'absolute', inset: 0, borderRadius: 0 }} />
      </div>
      <div className="page" style={{ paddingTop: 24 }}>
        <div className="skeleton" style={{ height: 180 }} />
      </div>
    </div>
  )
}

export function HomePage() {
  const { data, isLoading } = useQuery({ queryKey: ['home'], queryFn: api.home })
  if (isLoading || !data) return <HomeSkeleton />

  const { hero, today, week, continue: cont, season, following, series, todayWeekday } = data

  return (
    <>
      {hero && <Hero work={hero} eyebrow={`今日放送 · ${WEEKDAYS[todayWeekday]}`} />}

      {cont.length > 0 && (
        <Rail title="继续观看" subtitle={`${cont.length} 部`} itemWidth="300px">
          {cont.map((item) => (
            <ContinueCard key={`${item.workId}-${item.episodeId}`} item={item} />
          ))}
        </Rail>
      )}

      {today.length > 0 && (
        <Rail title="今日放送" subtitle={WEEKDAYS[todayWeekday]}>
          {today.map((w) => (
            <WorkCard key={w.id} work={w} />
          ))}
        </Rail>
      )}

      <WeekCalendar week={week} today={todayWeekday} />

      <Rail title="当季热播" subtitle="按热度">
        {season.map((w) => (
          <WorkCard key={w.id} work={w} showWeekday />
        ))}
      </Rail>

      {following.length > 0 && (
        <Rail title="追番中" subtitle={`${following.length} 部`}>
          {following.map((w) => (
            <WorkCard key={w.id} work={w} />
          ))}
        </Rail>
      )}

      {series.length > 0 && (
        <Rail title="系列" subtitle="前传 · 正片 · 续集" itemWidth="340px">
          {series.map((sr) => {
            const art = wideArt(sr.works[0]?.bannerUrl, sr.works[0]?.coverUrl)
            return (
              <Link key={sr.id} className="continuecard" to={`/series/${sr.id}`}>
                <Poster
                  src={art.src}
                  backdrop={art.backdrop}
                  title={sr.name}
                  accent={sr.works[0]?.accentColor}
                  ratio="wide"
                />
              <div className="continuecard__body">
                <span className="continuecard__title clamp-2">{sr.name}</span>
                <span className="continuecard__sub">
                  {sr.works.length} 部 · 已看 {sr.progress.watchedEpisodes}/{sr.progress.totalEpisodes} 话
                </span>
              </div>
                <span className="continuecard__bar" aria-hidden>
                  <span
                    className="continuecard__fill"
                    style={{
                      width: `${pct(sr.progress.watchedEpisodes, sr.progress.totalEpisodes)}%`,
                    }}
                  />
                </span>
              </Link>
            )
          })}
        </Rail>
      )}

      <p className="note" style={{ padding: `8px var(--gutter) 0` }}>
        元数据为演示种子数据（来自 AniList），章节表与字幕组候选按规则合成；接入 bgm.tv 后会被真实数据覆盖。
      </p>
    </>
  )
}
