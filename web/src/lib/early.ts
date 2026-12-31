declare global {
  interface Window {
    /** index.html 里在脚本下载之前就发出去的请求，键是接口路径 */
    early?: Record<string, Promise<Response>>
  }
}

/** 取走提前发出的那次请求；只能用一次，之后照常自己请求。 */
export function takeEarly(path: string): Promise<Response> | undefined {
  const sent = globalThis.window?.early?.[path]
  if (sent) delete window.early![path]
  return sent
}
