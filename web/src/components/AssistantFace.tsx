/** 助手的样子：帐篷里探出来的一双眼睛。回答时会左右看。 */
export function AssistantFace({ size, busy = false }: { size: number; busy?: boolean }) {
  return (
    <svg className={`face ${busy ? 'face--busy' : ''}`} width={size} height={size} viewBox="0 0 32 32" strokeLinejoin="round" strokeLinecap="round" aria-hidden>
      <path className="logo__pole" d="M16 6.2 13.9 2.8M16 6.2l2.1-3.4" />
      <path className="logo__tent" d="M16 7 28.5 27h-25z" />
      <path className="face__door" d="M16 13.5 23 27H9z" />
      <g className="face__eyes">
        <ellipse cx="13.9" cy="22.4" rx="1.15" ry="1.7" />
        <ellipse cx="18.1" cy="22.4" rx="1.15" ry="1.7" />
      </g>
    </svg>
  )
}
