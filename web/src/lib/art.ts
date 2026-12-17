/**
 * 宽幅位的取图策略：有横幅用横幅；只有竖版封面时模糊铺底，
 * 避免把 2:3 的封面硬裁成 16:9 之后只剩一条黑边。
 */
export function wideArt(banner?: string, cover?: string): { src?: string; backdrop: boolean } {
  if (banner) return { src: banner, backdrop: false }
  return { src: cover, backdrop: true }
}
