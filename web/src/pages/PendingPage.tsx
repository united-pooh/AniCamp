import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import { Poster } from '../components/Poster'
import { SourcePanel } from '../components/SourcePanel'

/** 待确认（D25）：在看的番里没对上蜜柑番剧、也没有自定义 RSS 的。 */
export function PendingPage() {
  const { data, isLoading } = useQuery({ queryKey: ['pending'], queryFn: api.pending })
  const works = data?.works ?? []

  return (
    <div className="page">
      <header className="page__head">
        <div>
          <h1 className="page__title">待确认</h1>
          <p className="page__sub">没对上蜜柑番剧，查不到更新</p>
        </div>
      </header>
      {isLoading ? (
        <div className="skeleton" style={{ height: 160 }} />
      ) : works.length === 0 ? (
        <div className="empty">
          <p className="empty__title">没有待确认的番</p>
        </div>
      ) : (
        <div className="pending">
          {works.map((w) => (
            <section key={w.id} className="card pending__item">
              <Link to={`/works/${w.id}`} className="pending__poster" aria-label={w.titleCn}>
                <Poster src={w.coverUrl} title={w.titleCn} accent={w.accentColor} ratio="poster" />
              </Link>
              <div className="pending__body">
                <header>
                  <h2 className="card__title">
                    <Link to={`/works/${w.id}`}>{w.titleCn}</Link>
                  </h2>
                  {w.titleOrig && w.titleOrig !== w.titleCn && <p className="card__desc">{w.titleOrig}</p>}
                </header>
                <SourcePanel work={w} compact />
              </div>
            </section>
          ))}
        </div>
      )}
    </div>
  )
}
