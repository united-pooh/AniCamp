/** 夜里亮着灯的帐篷，门是播放键。 */
export function Logo({ size = 36 }: { size?: number }) {
  return (
    <svg className="logo" width={size} height={size} viewBox="0 0 32 32" strokeLinejoin="round" strokeLinecap="round" aria-hidden>
      <path className="logo__pole" d="M16 6.2 13.9 2.800M16 6.200l2.1-3.4" />
      <path className="logo__tent" d="M16 7 28.5 27h-25z" />
      <path className="logo__door" d="M13 15.300v8.600l7.2-4.300z" />
    </svg>
  )
}
