import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../api/client'
import type { ExtraFile, FileReport } from '../../api/types'
import { Select } from '../../components/Select'
import { Sheet } from '../../components/Sheet'
import { useToast } from '../../components/Toast'
import { describeGroup, groupExtra, nameOf, type ExtraGroup } from '../../lib/extraFiles'
import { epLabel, episodeTitle, relativeTime } from '../../lib/format'
import { useStickyMutation } from '../../lib/stickyMutation'

/** 一次最多列这么多条，处理完再检查就是后面的 */
const SHOWN = 50

function summary(r: FileReport): string {
  const parts = [`${r.checked} 个文件`]
  if (r.moved) parts.push(`${r.moved} 个换了位置，已经认回来`)
  if (!r.missing.length && !r.extra.length && !r.doubt.length && !r.offline.length) parts.push('没有问题')
  return parts.join('，')
}

/** 检查文件：拿硬盘和媒体库对照，丢失的、多出来的、集数可疑的都在这里处理。 */
export function FileCheck() {
  const toast = useToast()
  const qc = useQueryClient()
  const [picking, setPicking] = useState<ExtraGroup | null>(null)
  const [dropping, setDropping] = useState(false)
  const fail = (e: Error) => toast.push(e.message, 'error')
  const check = useStickyMutation('verifyLibrary', () => api.verifyLibrary(), { onError: fail })
  const again = () => {
    void qc.invalidateQueries()
    check.mutate()
  }
  const adopt = useMutation({
    mutationFn: api.adoptFiles,
    onSuccess: (r) => {
      if (r.added) toast.push(`加入了 ${r.added} 个文件`, 'success')
      if (r.failed) toast.push(`${r.failed} 个没加成：${r.error}`, 'error')
      setPicking(null)
      again()
    },
    onError: fail,
  })
  const rebind = useMutation({
    mutationFn: (b: { fileId: number; episodeId: number }) => api.remapFile(b.fileId, b.episodeId),
    onSuccess: again,
    onError: fail,
  })
  const drop = useMutation({
    mutationFn: async (ids: number[]) => {
      for (const id of ids) await api.deleteFile(id, false)
    },
    onSettled: () => {
      setDropping(false)
      again()
    },
    onError: fail,
  })

  const r = check.data
  const groups = groupExtra(r?.extra ?? [])
  const ready = (r?.extra ?? []).filter((f) => f.ready)
  const busy = check.isPending || adopt.isPending || rebind.isPending || drop.isPending
  const add = (files: ExtraFile[]) =>
    adopt.mutate(files.map((f) => ({ path: f.path, workId: f.workId, episodeId: f.episodeId })))

  return (
    <>
      <div className="settings__row">
        <button type="button" className="btn btn--ghost btn--sm" onClick={() => check.mutate()} disabled={busy}>
          {check.isPending ? '检查中…' : '检查文件'}
        </button>
        {r && (
          <span className="note" role="status">
            {summary(r)} · {relativeTime(check.at)}
          </span>
        )}
      </div>

      {r?.offline.map((dir) => (
        <p key={dir} className="note">
          <span className="probe__dot" aria-hidden /> <span className="mono">{dir}</span> 打不开或是空的，里面的视频这次没检查
        </p>
      ))}

      {r && groups.length > 0 && (
        <section className="fcheck" aria-label="没在媒体库里的文件">
          <div className="fcheck__head">
            <h3 className="fcheck__title">没在媒体库里 · {r.extra.length}</h3>
            {ready.length > 0 && (
              <button type="button" className="btn btn--subtle btn--sm" onClick={() => add(ready)} disabled={busy}>
                全部加入（{ready.length}）
              </button>
            )}
          </div>
          <ul className="fcheck__list">
            {groups.slice(0, SHOWN).map((g) => (
              <li key={`${g.workId} ${g.dir}`} className="fcheck__row">
                <div className="fcheck__main">
                  {g.workId > 0 ? <Link to={`/works/${g.workId}`}>{g.workTitle}</Link> : <span>认不出是哪部番</span>}
                  <span className="dim"> · {describeGroup(g)}</span>
                  <span className="fcheck__path mono">{g.files.length === 1 ? g.files[0].path : g.dir}</span>
                </div>
                <div className="fcheck__actions">
                  {g.ready && (
                    <button type="button" className="btn btn--subtle btn--sm" onClick={() => add(g.files)} disabled={busy}>
                      加入
                    </button>
                  )}
                  <button type="button" className="btn btn--subtle btn--sm" onClick={() => setPicking(g)} disabled={busy}>
                    {g.workId ? '选集…' : '选作品…'}
                  </button>
                </div>
              </li>
            ))}
          </ul>
          {groups.length > SHOWN && <p className="note">还有 {groups.length - SHOWN} 组</p>}
        </section>
      )}

      {r && r.doubt.length > 0 && (
        <section className="fcheck" aria-label="集数可疑的文件">
          <h3 className="fcheck__title">集数可能不对 · {r.doubt.length}</h3>
          <ul className="fcheck__list">
            {r.doubt.slice(0, SHOWN).map((d) => (
              <li key={d.fileId} className="fcheck__row">
                <div className="fcheck__main">
                  <Link to={`/works/${d.workId}`}>{d.workTitle}</Link>
                  <span className="dim">
                    {' '}
                    · 现在是{d.episode}，文件名像{d.suggest}
                  </span>
                  <span className="fcheck__path mono">{d.path}</span>
                </div>
                <div className="fcheck__actions">
                  <button
                    type="button"
                    className="btn btn--subtle btn--sm"
                    onClick={() => rebind.mutate({ fileId: d.fileId, episodeId: d.suggestId })}
                    disabled={busy}
                  >
                    改到{d.suggest}
                  </button>
                  <button
                    type="button"
                    className="btn btn--subtle btn--sm"
                    onClick={() => rebind.mutate({ fileId: d.fileId, episodeId: d.episodeId })}
                    disabled={busy}
                  >
                    没有错
                  </button>
                </div>
              </li>
            ))}
          </ul>
        </section>
      )}

      {r && r.missing.length > 0 && (
        <section className="fcheck" aria-label="找不到的文件">
          <div className="fcheck__head">
            <h3 className="fcheck__title">找不到了 · {r.missing.length}</h3>
            {dropping ? (
              <button
                type="button"
                className="btn btn--danger btn--sm"
                onClick={() => drop.mutate(r.missing.map((m) => m.fileId))}
                disabled={busy}
              >
                确认移出 {r.missing.length} 个
              </button>
            ) : (
              <button type="button" className="btn btn--subtle btn--sm" onClick={() => setDropping(true)} disabled={busy}>
                全部移出媒体库…
              </button>
            )}
          </div>
          <ul className="fcheck__list">
            {r.missing.slice(0, SHOWN).map((m) => (
              <li key={m.fileId} className="fcheck__row">
                <div className="fcheck__main">
                  <Link to={`/works/${m.workId}`}>{m.workTitle}</Link>
                  <span className="dim"> · {m.logicalName}</span>
                  <span className="fcheck__path mono">{m.path}</span>
                </div>
              </li>
            ))}
          </ul>
          {r.missing.length > SHOWN && <p className="note">还有 {r.missing.length - SHOWN} 个</p>}
        </section>
      )}

      <AdoptSheet key={picking ? `${picking.workId} ${picking.dir}` : ''} group={picking} onClose={() => setPicking(null)} onAdd={add} busy={busy} />
    </>
  )
}

type AdoptSheetProps = {
  group: ExtraGroup | null
  onClose: () => void
  onAdd: (files: ExtraFile[]) => void
  busy: boolean
}

/** 认不出是哪部番、第几集的，自己选。 */
function AdoptSheet({ group, onClose, onAdd, busy }: AdoptSheetProps) {
  const [q, setQ] = useState('')
  const [workId, setWorkId] = useState(group?.workId ?? 0)
  const [chosen, setChosen] = useState<Record<string, number>>({})
  const { data: found } = useQuery({
    queryKey: ['works', 'adopt', q],
    queryFn: () => api.works({ q, limit: 12 }),
    enabled: q.trim().length > 0,
  })
  const { data: detail } = useQuery({ queryKey: ['work', workId], queryFn: () => api.work(workId), enabled: workId > 0 })
  const { data: guessed } = useQuery({
    queryKey: ['extra', group?.dir, workId],
    queryFn: () => api.guessExtra(group!.dir, workId),
    enabled: !!group && workId > 0,
  })
  const mine = new Set(group?.files.map((f) => f.path))
  const files = (guessed?.extra ?? []).filter((f) => mine.has(f.path))
  const episodeOf = (f: ExtraFile) => chosen[f.path] ?? f.episodeId
  const usable = files.filter((f) => f.ready || episodeOf(f) > 0)
  const works = found?.works ?? []

  return (
    <Sheet open={!!group} onClose={onClose} title={workId && detail ? `加入《${detail.work.titleCn}》` : '是哪部番'}>
      {group && !group.workId && (
        <div className="sources__form">
          <input className="input" value={q} onChange={(e) => setQ(e.target.value)} placeholder="搜索作品" aria-label="搜索作品" />
          <Select
            value={workId}
            onChange={(id) => {
              setWorkId(id)
              setChosen({})
            }}
            options={works.map((w) => ({ value: w.id, label: w.year ? `${w.titleCn}（${w.year}）` : w.titleCn }))}
            placeholder={q.trim() && works.length === 0 ? '没有匹配的作品' : '选择作品…'}
            aria-label="作品"
            disabled={works.length === 0}
          />
        </div>
      )}
      {workId > 0 && (
        <>
          <ul className="fcheck__list">
            {files.map((f) => (
              <li key={f.path} className="fcheck__row">
                <span className="fcheck__path mono">{nameOf(f.path)}</span>
                <Select
                  aria-label={`${nameOf(f.path)} 是第几集`}
                  value={episodeOf(f)}
                  onChange={(id) => setChosen((c) => ({ ...c, [f.path]: id }))}
                  options={(detail?.episodes ?? []).map((e) => ({
                    value: e.id,
                    label: `${epLabel(e.type, e.epNo)} · ${episodeTitle(e)}`,
                  }))}
                  placeholder={f.episode || '选第几集…'}
                />
              </li>
            ))}
          </ul>
          <button
            type="button"
            className="btn btn--primary"
            disabled={busy || usable.length === 0}
            onClick={() => onAdd(usable.map((f) => ({ ...f, episodeId: episodeOf(f) })))}
          >
            加入{usable.length > 1 ? ` ${usable.length} 个` : ''}
          </button>
        </>
      )}
    </Sheet>
  )
}
