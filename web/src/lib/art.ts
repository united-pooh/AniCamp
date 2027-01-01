/**
 * 宽幅位的取图策略：有横幅用横幅；只有竖版封面时模糊铺底，
 * 避免把 2:3 的封面硬裁成 16:9 之后只剩一条黑边。
 */
export function wideArt(banner?: string, cover?: string): { src?: string; backdrop: boolean } {
  if (banner) return { src: banner, backdrop: false }
  return { src: cover, backdrop: true }
}

// 蜜柑海报按路径认（域名随设置里的镜像变），域名由服务端核对
const PROXIED = /^https:\/\/(lain\.bgm\.tv\/|image\.tmdb\.org\/|[^/]+\/images\/Bangumi\/)/

/**
 * bgm / TMDB / 蜜柑的图改走服务端中转（D28：经数据源代理并缓存），
 * 浏览器直连图床不通时海报也能显示；本站地址（单集封面等）原样返回。
 * card：海报卡和模糊铺底用的小图，原图一张几百 KB，一屏二十来张太慢。
 */
export function img(url?: string, size?: 'card'): string | undefined {
  if (!url || !PROXIED.test(url)) return url
  return `/api/v1/img?u=${encodeURIComponent(url)}${size ? `&size=${size}` : ''}`
}

/** 背景大图加载不出来就藏起来，露出下面的封面色，不留破图标 */
export function hideBroken(e: { currentTarget: HTMLImageElement }): void {
  e.currentTarget.style.visibility = 'hidden'
}
