/** 复制文字。局域网用 http 打开时浏览器不给 navigator.clipboard，退回到选中文本再复制的老办法。 */
export async function copyText(text: string): Promise<void> {
  if (navigator.clipboard) return navigator.clipboard.writeText(text)
  const box = document.createElement('textarea')
  box.value = text
  box.className = 'copybox'
  document.body.append(box)
  box.select()
  const ok = document.execCommand('copy')
  box.remove()
  if (!ok) throw new Error('复制失败，请手动选中复制')
}
