import { useEffect, useState } from 'react'
import { img } from './art'
import { whenPacked } from './coverPack'

const KEY = 'ambient:'
const SIZE = 24

/** 取封面里最有存在感的颜色：越鲜艳的像素说话越算数，太黑太白的不算。 */
function pick(data: Uint8ClampedArray): string {
  const bins = Array.from({ length: 18 }, () => ({ w: 0, x: 0, y: 0, s: 0 }))
  for (let i = 0; i < data.length; i += 4) {
    const [r, g, b] = [data[i] / 255, data[i + 1] / 255, data[i + 2] / 255]
    const max = Math.max(r, g, b)
    const min = Math.min(r, g, b)
    const c = max - min
    if (max < 0.15 || c < 0.08) continue
    const h = (max === r ? ((g - b) / c + 6) % 6 : max === g ? (b - r) / c + 2 : (r - g) / c + 4) * 60
    const w = c * c * max
    const bin = bins[Math.floor(h / 20) % 18]
    const a = (h * Math.PI) / 180
    bin.w += w
    bin.x += Math.cos(a) * w
    bin.y += Math.sin(a) * w
    bin.s += (c / max) * w
  }
  const top = bins.reduce((a, b) => (b.w > a.w ? b : a))
  if (top.w < 0.4) return 'hsl(160 12% 30%)' // 几乎是黑白图
  const hue = Math.round(((Math.atan2(top.y, top.x) * 180) / Math.PI + 360) % 360)
  return `hsl(${hue} ${Math.round(Math.min(0.62, 0.25 + (top.s / top.w) * 0.45) * 100)}% 34%)`
}

const running = new Map<string, Promise<string>>()

async function measure(cover: string, url: string): Promise<string> {
  const image = new Image()
  image.src = (await whenPacked(cover)) ?? url
  return image.decode().then(() => {
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = SIZE
    const ctx = canvas.getContext('2d', { willReadFrequently: true })
    if (!ctx) return ''
    ctx.drawImage(image, 0, 0, SIZE, SIZE)
    const color = pick(ctx.getImageData(0, 0, SIZE, SIZE).data)
    localStorage.setItem(KEY + url, color)
    return color
  })
}

/** 这张封面的氛围色；没取到之前是空，用底色顶着。图片都经自己的服务端中转，所以画布读得到。 */
export function useAmbient(cover?: string): string {
  const url = img(cover, 'card') ?? ''
  const [color, setColor] = useState(() => localStorage.getItem(KEY + url) ?? '')
  useEffect(() => {
    if (!cover || !url.startsWith('/')) return setColor('')
    const known = localStorage.getItem(KEY + url)
    if (known) return setColor(known)
    let stale = false
    const job = running.get(url) ?? measure(cover, url).catch(() => '')
    running.set(url, job)
    void job.then((c) => !stale && setColor(c))
    return () => {
      stale = true
    }
  }, [cover, url])
  return color
}

export const ambientStyle = (color: string) => (color ? ({ '--ambient': color } as React.CSSProperties) : undefined)
