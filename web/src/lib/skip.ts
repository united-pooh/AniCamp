import type { SkipSegment } from '../api/types'

/** 自动跳过前先提示几秒。按播放位置数，暂停、缓冲时跟着停 */
export const SKIP_NOTICE = 7
/** 离结束不到这么多秒就当这一段已经放完：跳到结尾时落点会差一点，不能又算回这一段里 */
const SLACK = 1

export type SkipKind = SkipSegment['kind']

/** 正在放的片头 / 片尾。until：放到第几秒自动跳；null = 不自动跳，只给「跳过」按钮 */
export type SkipPrompt = { seg: SkipSegment; until: number | null }

/**
 * 放到 pos 秒时该提示什么；prev 是上一刻的提示，还在同一段里就接着用。
 * notice：刚放进这一段时要不要倒计时。剩下的不够提示完就不倒计时。
 */
export function skipPrompt(
  prev: SkipPrompt | null,
  segments: SkipSegment[],
  pos: number,
  notice: (kind: SkipKind) => boolean,
): SkipPrompt | null {
  const seg = segments.find((s) => pos >= s.startSec && pos < s.endSec - SLACK)
  if (!seg) return null
  if (prev?.seg.kind === seg.kind) return prev.seg === seg ? prev : { seg, until: prev.until }
  const until = pos + SKIP_NOTICE
  return { seg, until: notice(seg.kind) && until <= seg.endSec - SLACK ? until : null }
}

/** 这一段后面没有内容了，跳过它就等于这一集放完 */
export const endsFile = (seg: SkipSegment, dur: number) => dur > 0 && dur - seg.endSec < SLACK
