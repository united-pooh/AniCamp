import { test } from 'node:test'
import assert from 'node:assert/strict'

// 假浏览器：只解得了 can 里列的编码
let can = []
const known = (mime) => can.some((c) => mime.includes(`"${c}`))
globalThis.document = { createElement: () => ({ canPlayType: (mime) => (known(mime) ? 'probably' : '') }) }
globalThis.MediaSource = { isTypeSupported: known }
const { canReencode, hlsParams, isOriginal, isRemux, keepsVideo, modeFor, streamOf } = await import('../src/lib/playback.ts')

const CODEC = { h264: 'avc1.640028', hevc: 'hvc1.2.4.L120.B0', av1: 'av01.0.08M.10' }
const TIERS = [
  { id: '10m', height: 0, videoKbps: 10000, sameAsOriginal: true },
  { id: '720p', height: 720, videoKbps: 2500, sameAsOriginal: false },
]
const probe = (videoCodec, over = {}, playback = {}) => ({
  videoCodec, codecString: CODEC[videoCodec] ?? '', directLikely: false, audio: [{ codec: 'ac3' }], ...over,
  playback: { rule: 'auto', target: 'h264', defaultQuality: 'auto', qualities: TIERS, copyVideo: true, ...playback },
})
const hls = (quality = 'original', more = {}) => ({ mode: 'hls', quality, audio: 0, ...more })

test('解得了原片就只换封装，不管设置里的目标格式', () => {
  can = ['avc1', 'hvc1', 'av01', 'mp4a']
  for (const codec of ['h264', 'hevc', 'av1'])
    for (const target of ['h264', 'hevc']) assert.equal(hlsParams(probe(codec, {}, { target }), hls()).copy, true, `${codec} → ${target}`)
  // 音频浏览器解不了，所以不能直放，但画面不用重新编码
  assert.equal(modeFor(probe('hevc'), 'auto', 0), 'hls')
})

test('解不了原片、或装不进 MP4 时照旧重新编码', () => {
  can = ['avc1', 'mp4a']
  assert.deepEqual(hlsParams(probe('hevc'), hls()), { audio: 0, quality: 'original', target: 'h264', copy: false })
  assert.equal(hlsParams(probe('hevc', {}, { target: 'hevc' }), hls()).target, 'h264')
  can = ['avc1', 'hvc1', 'mp4a']
  assert.equal(hlsParams(probe('h264', { codecString: 'avc1.6E0033' }, { copyVideo: false }), hls()).copy, false)
})

test('MSE 不认的编码不能换封装，哪怕 <video> 说能放', () => {
  can = ['avc1', 'hvc1', 'mp4a']
  globalThis.MediaSource = { isTypeSupported: (mime) => mime.includes('avc1') }
  assert.equal(keepsVideo(probe('hevc')), false)
  assert.equal(hlsParams(probe('hevc', {}, { target: 'hevc' }), hls()).target, 'h264')
  globalThis.MediaSource = { isTypeSupported: known }
})

test('选了「总是转」的格式照旧转成目标格式', () => {
  can = ['avc1', 'hvc1', 'mp4a']
  assert.equal(keepsVideo(probe('hevc', {}, { rule: 'always' })), false)
  assert.equal(keepsVideo(probe('h264', {}, { rule: 'always' })), true)
  assert.equal(keepsVideo(probe('hevc', {}, { rule: 'always', target: 'hevc' })), true)
})

test('原样发来放不出来时改为重新编码，只改一次', () => {
  can = ['avc1', 'hvc1', 'mp4a']
  const p = probe('hevc', {}, { target: 'hevc' })
  assert.equal(canReencode(p, hls()), true)
  const again = hls('original', { reencode: true })
  assert.deepEqual(hlsParams(p, again), { audio: 0, quality: 'original', target: 'h264', copy: false })
  assert.notEqual(streamOf(again), streamOf(hls()), '要当成另一路，播放器才会重新载入')
  assert.equal(canReencode(p, again), false)
  assert.equal(isRemux(p, hls('10m')), true)
  assert.equal(isRemux(p, hls('720p')), false)
  assert.equal(canReencode(p, hls('720p')), false, '这一档本来就在重新编码')
  assert.equal(canReencode(probe('h264'), hls()), false)
})

test('码率没超、又只换封装的档位标成「同原画」', () => {
  can = ['avc1', 'hvc1', 'mp4a']
  assert.equal(isOriginal(probe('hevc'), TIERS[0]), true)
  assert.equal(isOriginal(probe('hevc'), TIERS[1]), false)
  can = ['avc1', 'mp4a']
  assert.equal(isOriginal(probe('hevc'), TIERS[0]), false)
})
