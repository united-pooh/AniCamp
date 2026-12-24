import { useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { AnimatePresence } from 'framer-motion'
import { api } from '../api/client'
import type { Episode, MetadataMode, MetadataResult, Work } from '../api/types'
import { img } from '../lib/art'
import { epLabel, episodeTitle } from '../lib/format'
import { Sheet } from './Sheet'
import { useToast } from './Toast'

export type MetadataAction = 'refresh' | 'images'
export type MetadataTarget = { scope: 'work'; work: Work } | { scope: 'episode'; work: Work; episode: Episode }

const targetTitle = (t: MetadataTarget) =>
  t.scope === 'work' ? t.work.titleCn : `${t.work.titleCn} · ${epLabel(t.episode.type, t.episode.epNo)} ${episodeTitle(t.episode)}`

/** 元数据变了，所有显示它的页面都要重新取。 */
function useRefreshAll() {
  const qc = useQueryClient()
  return () => qc.invalidateQueries()
}

const MODES: { key: MetadataMode; title: string; desc: (scope: 'work' | 'episode') => string }[] = [
  {
    key: 'missing',
    title: '补齐缺少的元数据',
    desc: () => '只填还是空的内容（标题、简介、时长、剧照……）。已有的、包括你改过的，一概不动。',
  },
  {
    key: 'replace',
    title: '覆盖所有元数据',
    desc: (scope) =>
      scope === 'work'
        ? '以 bgm / TMDB 为准整个重取：作品信息、全部剧集的标题简介、剧照和海报缓存都会重新获取。你自己上传的图片不受影响。'
        : '以 bgm / TMDB 为准重取这一集的标题、简介和剧照，并清掉它缓存的封面。你自己上传的图片不受影响。',
  },
]

function resultText(r: MetadataResult, scope: 'work' | 'episode'): string {
  const parts: string[] = []
  if (scope === 'work' && r.work) parts.push('作品信息')
  if (r.episodes > 0) parts.push(scope === 'work' ? `${r.episodes} 集的信息` : '这一集的信息')
  if (r.stills > 0) parts.push(`${r.stills} 张剧照`)
  if (r.banner) parts.push('背景图')
  return parts.length ? `已处理：${parts.join('、')}。` : '没有需要更新的内容。'
}

/** 「获取元数据」：先选补齐还是覆盖，再开始；结果留在对话框里。 */
function MetadataDialog({ target, onClose }: { target: MetadataTarget; onClose: () => void }) {
  const toast = useToast()
  const refreshAll = useRefreshAll()
  const [mode, setMode] = useState<MetadataMode>('missing')
  const scope = target.scope
  const id = target.scope === 'work' ? target.work.id : target.episode.id

  const run = useMutation({
    mutationFn: () => api.refreshMetadata(scope, id, mode),
    onSuccess: () => {
      refreshAll()
    },
    onError: (e: Error) => toast.push(e.message, 'error'),
  })

  return (
    <Sheet
      open
      onClose={onClose}
      title="获取元数据"
      subtitle={targetTitle(target)}
      footer={
        <>
          <button type="button" className="btn btn--subtle" onClick={onClose}>
            {run.data ? '完成' : '取消'}
          </button>
          {!run.data && (
            <button type="button" className="btn btn--primary" onClick={() => run.mutate()} disabled={run.isPending}>
              {run.isPending ? '获取中…' : '开始获取'}
            </button>
          )}
        </>
      }
    >
      <div className="mdlg" role="radiogroup" aria-label="获取方式">
        {MODES.map((m) => (
          <button
            key={m.key}
            type="button"
            role="radio"
            aria-checked={mode === m.key}
            disabled={run.isPending}
            className={`mdlg__opt ${mode === m.key ? 'mdlg__opt--on' : ''}`}
            onClick={() => setMode(m.key)}
          >
            <span className="rel__radio" aria-hidden />
            <span>
              <span className="mdlg__title">{m.title}</span>
              <span className="mdlg__desc">{m.desc(scope)}</span>
            </span>
          </button>
        ))}
        {run.isPending && <p className="note">正在从 bgm 和 TMDB 获取，经代理可能要几十秒…</p>}
        {run.data && (
          <div className="mdlg__result" role="status">
            <p>{resultText(run.data, scope)}</p>
            {run.data.stillsError && <p className="note">剧照这一步没完成：{run.data.stillsError}</p>}
          </div>
        )}
      </div>
    </Sheet>
  )
}

function Slot({
  label,
  hint,
  src,
  custom,
  ratio,
  busy,
  onPick,
  onReset,
}: {
  label: string
  hint: string
  src?: string
  custom: boolean
  ratio: 'wide' | 'poster'
  busy: boolean
  onPick: (f: File) => void
  onReset: () => void
}) {
  const input = useRef<HTMLInputElement>(null)
  const [over, setOver] = useState(false)
  return (
    <section className="imged__slot">
      <div className="imged__head">
        <strong>{label}</strong>
        <span className="chip">{custom ? '自定义' : '自动获取'}</span>
      </div>
      <div
        className={`imged__drop imged__drop--${ratio} ${over ? 'imged__drop--over' : ''}`}
        onDragOver={(e) => {
          e.preventDefault()
          setOver(true)
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault()
          setOver(false)
          const f = e.dataTransfer.files[0]
          if (f) onPick(f)
        }}
      >
        {src ? <img src={src} alt={`${label}预览`} /> : <span className="dim">暂无图片</span>}
      </div>
      <p className="note">{hint}</p>
      <div className="imged__actions">
        <input
          ref={input}
          type="file"
          accept="image/jpeg,image/png,image/webp,image/gif"
          hidden
          onChange={(e) => {
            const f = e.target.files?.[0]
            e.target.value = ''
            if (f) onPick(f)
          }}
        />
        <button type="button" className="btn btn--ghost btn--sm" disabled={busy} onClick={() => input.current?.click()}>
          {busy ? '处理中…' : '上传图片…'}
        </button>
        {custom && (
          <button type="button" className="btn btn--subtle btn--sm" disabled={busy} onClick={onReset}>
            恢复默认
          </button>
        )}
      </div>
    </section>
  )
}

/** 「编辑图片」：自定义剧集剧照，或作品海报 / 背景图；可拖图进来，也可点上传。 */
function ImageEditor({ target, onClose }: { target: MetadataTarget; onClose: () => void }) {
  const toast = useToast()
  const refreshAll = useRefreshAll()
  const [busy, setBusy] = useState('')

  const act = async (key: string, fn: () => Promise<unknown>, done: string) => {
    setBusy(key)
    try {
      await fn()
      toast.push(done, 'success')
      refreshAll()
    } catch (e) {
      toast.push(e instanceof Error ? e.message : '操作失败', 'error')
    } finally {
      setBusy('')
    }
  }

  return (
    <Sheet
      open
      onClose={onClose}
      title="编辑图片"
      subtitle={targetTitle(target)}
      footer={
        <button type="button" className="btn btn--primary" onClick={onClose}>
          完成
        </button>
      }
    >
      <div className="imged">
        {target.scope === 'episode' ? (
          <Slot
            label="剧集剧照"
            hint="JPG / PNG / WebP / GIF，最大 12MB；建议 16:9。自定义的剧照优先于自动获取的，「覆盖所有元数据」也不会动它。"
            src={target.episode.coverUrl || undefined}
            custom={target.episode.stillCustom > 0}
            ratio="wide"
            busy={busy === 'still'}
            onPick={(f) => act('still', () => api.uploadEpisodeImage(target.episode.id, f), '已换成你上传的剧照')}
            onReset={() => act('still', () => api.deleteEpisodeImage(target.episode.id), '已恢复为自动获取')}
          />
        ) : (
          <>
            <Slot
              label="海报"
              hint="建议竖版 2:3，最大 12MB。"
              src={img(target.work.coverUrl)}
              custom={target.work.coverCustom > 0}
              ratio="poster"
              busy={busy === 'poster'}
              onPick={(f) => act('poster', () => api.uploadWorkImage(target.work.id, 'poster', f), '已换成你上传的海报')}
              onReset={() => act('poster', () => api.deleteWorkImage(target.work.id, 'poster'), '已恢复为自动获取')}
            />
            <Slot
              label="背景图"
              hint="建议横版 16:9，最大 12MB；作品页顶部和剧集封面兜底用它。"
              src={img(target.work.bannerUrl)}
              custom={target.work.bannerCustom > 0}
              ratio="wide"
              busy={busy === 'banner'}
              onPick={(f) => act('banner', () => api.uploadWorkImage(target.work.id, 'banner', f), '已换成你上传的背景图')}
              onReset={() => act('banner', () => api.deleteWorkImage(target.work.id, 'banner'), '已恢复为自动获取')}
            />
          </>
        )}
      </div>
    </Sheet>
  )
}

/** 「获取元数据」「编辑图片」两个弹窗，按 dialog 打开其中一个。 */
export function MetadataDialogs({
  target,
  dialog,
  onClose,
}: {
  target: MetadataTarget
  dialog: MetadataAction | null
  onClose: () => void
}) {
  return (
    <AnimatePresence>
      {dialog === 'refresh' && <MetadataDialog key="refresh" target={target} onClose={onClose} />}
      {dialog === 'images' && <ImageEditor key="images" target={target} onClose={onClose} />}
    </AnimatePresence>
  )
}
