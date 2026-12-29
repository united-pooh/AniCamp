import { createContext, useCallback, useContext, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AnimatePresence } from 'framer-motion'
import { api } from '../api/client'
import type { PersonWork } from '../api/types'
import { Poster } from './Poster'
import { Sheet } from './Sheet'
import { useToast } from './Toast'

/** 打开时手上已经有的内容，别的等简介取回来再补 */
type Outside = Pick<PersonWork, 'bgmId' | 'title'> & Partial<Pick<PersonWork, 'cover' | 'date'>>

const OpenSubject = createContext<(work: Outside) => void>(() => {})

/** 打开一部库外作品的简介 */
export const useSubject = () => useContext(OpenSubject)

export function SubjectProvider({ children }: { children: React.ReactNode }) {
  const [work, setWork] = useState<Outside | null>(null)
  const close = useCallback(() => setWork(null), [])
  return (
    <OpenSubject.Provider value={setWork}>
      {children}
      <AnimatePresence>{work && <SubjectSheet key={work.bgmId} work={work} onClose={close} />}</AnimatePresence>
    </OpenSubject.Provider>
  )
}

/** 先看看，再决定加不加进媒体库。 */
function SubjectSheet({ work, onClose }: { work: Outside; onClose: () => void }) {
  const navigate = useNavigate()
  const toast = useToast()
  const qc = useQueryClient()
  const { data, error } = useQuery({
    queryKey: ['subject', work.bgmId],
    queryFn: () => api.subject(work.bgmId),
    staleTime: 5 * 60_000,
  })
  const open = (workId: number) => {
    onClose()
    navigate(`/works/${workId}`)
  }
  const add = useMutation({
    mutationFn: () => api.importSubject(work.bgmId),
    onSuccess: (r) => {
      for (const key of ['works', 'series', 'person', 'subject']) void qc.invalidateQueries({ queryKey: [key] })
      open(r.workId)
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  const facts = data
    ? [data.format, data.date, data.episodes > 0 && `${data.episodes} 话`, data.score > 0 && `${data.score.toFixed(1)}\u00a0分`]
    : [work.date]

  return (
    <Sheet
      open
      onClose={onClose}
      title={data?.title ?? work.title}
      subtitle={data && data.titleOrig !== data.title ? data.titleOrig : undefined}
      footer={
        <>
          <a className="btn btn--ghost" href={`https://bgm.tv/subject/${work.bgmId}`} target="_blank" rel="noreferrer">
            在 bgm 查看
          </a>
          {data?.workId ? (
            <button type="button" className="btn btn--primary" onClick={() => open(data.workId)}>
              打开
            </button>
          ) : (
            <button type="button" className="btn btn--primary" disabled={add.isPending} onClick={() => add.mutate()}>
              {add.isPending ? '加入中…' : '加入媒体库'}
            </button>
          )}
        </>
      }
    >
      <div className="subject">
        <Poster src={data?.cover || work.cover} title={work.title} className="subject__poster" />
        <div className="subject__info">
          <p className="subject__facts">{facts.filter(Boolean).join(' · ')}</p>
          {error ? (
            <p className="dim">{(error as Error).message}</p>
          ) : data ? (
            <p className="subject__summary">{data.summary || '暂无简介。'}</p>
          ) : (
            <div className="subject__summary skeleton" aria-hidden />
          )}
        </div>
      </div>
    </Sheet>
  )
}
