import { Link } from 'react-router-dom'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import { seriesListQuery } from '../lib/pageQueries'
import { PersonCard } from './PersonCard'
import { Rail } from './Rail'
import { SeriesCard } from './SeriesCard'
import { WorkCard } from './WorkCard'

/** 番、系列、人物一起搜；系列和人物只在这里出现，没有单独的列表。 */
export function SearchResults({ keyword }: { keyword: string }) {
  const works = useQuery({
    queryKey: ['works', 'search', keyword],
    queryFn: () => api.works({ q: keyword, limit: 60 }),
    placeholderData: keepPreviousData,
  })
  const people = useQuery({
    queryKey: ['people', 'search', keyword],
    queryFn: () => api.searchPeople(keyword),
    placeholderData: keepPreviousData,
  })
  const allSeries = useQuery(seriesListQuery())

  const needle = keyword.toLowerCase()
  const series = (allSeries.data?.series ?? []).filter(
    (s) => s.name.toLowerCase().includes(needle) || s.works.some((w) => w.titleCn.toLowerCase().includes(needle)),
  )
  const found = { works: works.data?.works ?? [], people: people.data?.people ?? [] }
  const error = works.error ?? people.error ?? allSeries.error

  if (works.isLoading || people.isLoading || allSeries.isLoading) return <div className="skeleton search__loading" />
  if (error) return <p className="dim">{(error as Error).message}</p>
  if (found.works.length + found.people.length + series.length === 0)
    return (
      <div className="empty">
        <p className="empty__title">没有找到「{keyword}」</p>
        {people.data && !people.data.imported && (
          <Link className="btn btn--subtle" to="/settings/sources">
            {people.data.importing ? '正在导入人物数据' : '还没导入人物数据，去导入'}
          </Link>
        )}
      </div>
    )
  return (
    <>
      {found.works.length > 0 && (
        <Rail title="番" className="rail--board">
          {found.works.map((w) => (
            <WorkCard key={w.id} work={w} />
          ))}
        </Rail>
      )}
      {series.length > 0 && (
        <Rail title="系列" className="rail--board">
          {series.map((s) => (
            <SeriesCard key={s.id} series={s} />
          ))}
        </Rail>
      )}
      {found.people.length > 0 && (
        <Rail title="人物" className="rail--board rail--faces">
          {found.people.map((p) => (
            <PersonCard key={p.id} person={p} />
          ))}
        </Rail>
      )}
    </>
  )
}
