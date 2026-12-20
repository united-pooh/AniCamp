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
 */
export function img(url?: string): string | undefined {
  if (!url) return url
  return PROXIED.test(url) ? `/api/v1/img?u=${encodeURIComponent(url)}` : url
}
