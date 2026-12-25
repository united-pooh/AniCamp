import { splitHits } from '../lib/textSearch'
import type { Search } from '../lib/textSearch'

/** 把命中搜索的片段包上高亮底色。 */
export function Highlight({ text, search }: { text: string; search: Search }) {
  if (search.patterns.length === 0) return <>{text}</>
  return (
    <>
      {splitHits(text, search).map((p, i) =>
        p.hit ? (
          <mark key={i} className="hit">
            {p.text}
          </mark>
        ) : (
          p.text
        ),
      )}
    </>
  )
}
