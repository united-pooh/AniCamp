import { lazyPage } from '../lib/lazyPage'

/** 播放器（hls.js）占了全部脚本的一半，进播放页时才下载。 */
export const play = lazyPage(() => import('./PlayPage').then((m) => m.PlayPage))
