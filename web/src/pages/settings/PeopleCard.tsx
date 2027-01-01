import { useEffect, useRef } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import { useToast } from '../../components/Toast'
import { formatBytes, pct, relativeTime } from '../../lib/format'

const KEY = ['people-import']

/** 人物数据：手动下载一次 bgm 数据包，之后由后台增量补。 */
export function PeopleCard() {
  const toast = useToast()
  const qc = useQueryClient()
  const { data: st } = useQuery({
    queryKey: KEY,
    queryFn: api.peopleState,
    refetchInterval: (q) => (q.state.data?.running ? 1000 : false),
  })
  const refresh = () => qc.invalidateQueries({ queryKey: KEY })
  const onError = (e: Error) => toast.push(e.message, 'error')
  const start = useMutation({ mutationFn: api.importPeople, onSuccess: (s) => qc.setQueryData(KEY, s), onError })
  const cancel = useMutation({ mutationFn: api.cancelImportPeople, onSuccess: refresh, onError })

  // 导入完，搜索结果和作品页里缓存的旧结果都不作数了
  const wasRunning = useRef(false)
  useEffect(() => {
    if (wasRunning.current && !st?.running) {
      for (const key of ['people', 'person', 'credits']) void qc.invalidateQueries({ queryKey: [key] })
    }
    wasRunning.current = !!st?.running
  }, [st?.running, qc])

  if (!st) return null
  const percent = Math.round(pct(st.done, st.total))
  return (
    <section className="card">
      <h2 className="card__title">人物数据</h2>
      {st.running ? (
        <>
          <div className="settings__row settings__row--split">
            <span className="note" role="status">
              正在导入：{st.stage}
              {st.total > 0 && ` · ${formatBytes(st.done)} / ${formatBytes(st.total)}`}
            </span>
            <button type="button" className="btn btn--ghost btn--sm" disabled={cancel.isPending} onClick={() => cancel.mutate()}>
              取消
            </button>
          </div>
          <div
            className="meter"
            role="progressbar"
            aria-label="导入人物数据"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={percent}
          >
            <span className="meter__fill" style={{ width: `${percent}%` }} />
          </div>
        </>
      ) : (
        <div className="settings__row">
          <button type="button" className="btn btn--ghost btn--sm" disabled={start.isPending} onClick={() => start.mutate()}>
            {st.importedAt ? '重新导入' : '导入人物数据'}
          </button>
          <span className="note">
            {st.importedAt
              ? `上次导入 ${relativeTime(st.importedAt)} · ${st.people} 人 · ${st.works} 部动画`
              : '还没导入过 · 要下载约 400 MB'}
            {st.error && ` · ${st.error}`}
          </span>
        </div>
      )}
    </section>
  )
}
