import {request} from './api'

// Browser <img> elements cannot send an Authorization header, so image reads
// use a short-lived, file-scoped capability issued for the signed-in user.
// Stored note content keeps plain /api2/file/getImage?fileId=... URLs; the
// signature is only added while rendering and is stripped again before saving.
const imagePath = '/api2/file/getImage'
const fallbackLifetime = 10 * 60 * 1000
// Consume the entire URL, including foreign hosts and redirect query strings.
// Replacing only an endpoint substring can append a capability to an attacker URL.
const imagePattern = /(^|[\s"'(<=>])((?:https?:\/\/|\/\/|\/)[^\s"'<>)]*)/gim

const cache = new Map<string, {url: string; expires: number}>()
const pending = new Map<string, Promise<string>>()
let cacheIdentity = ''

function imageIdentity(): string {
  let token = ''
  try { token = sessionStorage.getItem('gemsnote:api2-token') || '' } catch { /* Native bridge has no browser token. */ }
  return `${typeof location === 'undefined' ? '' : location.href.split('/').slice(0, 3).join('/')}|${token}`
}

export function fileIdFromImageSrc(src: string): string {
  try {
    const base = new URL(typeof location === 'undefined' ? 'http://localhost/' : location.href)
    const url = new URL(src.replaceAll('&amp;', '&'), base)
    if (url.protocol !== base.protocol || url.hostname !== base.hostname || url.port !== base.port || url.username || url.password || url.pathname !== imagePath) return ''
    const ids = url.searchParams.getAll('fileId')
    return ids.length === 1 && /^[0-9a-f]{24}$/i.test(ids[0]) ? ids[0].toLowerCase() : ''
  } catch {
    return ''
  }
}

export function stripImageSignatures(content: string): string {
  if (!content.includes(imagePath)) return content
  return content.replace(imagePattern, (raw, prefix: string, src: string) => {
    const id = fileIdFromImageSrc(src)
    return id ? `${prefix}${imagePath}?fileId=${id}` : raw
  })
}

async function capability(fileId: string): Promise<string> {
  const identity = imageIdentity()
  if (cacheIdentity !== identity) {
    cacheIdentity = identity
    cache.clear()
    pending.clear()
  }
  const cached = cache.get(fileId)
  if (cached && cached.expires - Date.now() > 30_000) return cached.url
  const inflight = pending.get(fileId)
  if (inflight) return inflight
  const task = (async () => {
    try {
      const data: any = await request('/api2/file/imageToken', {fileId})
      if (imageIdentity() !== identity) return ''
      if (data?.Ok && typeof data?.Item?.Url === 'string' && fileIdFromImageSrc(data.Item.Url) === fileId) {
        const seconds = Number(data.Item.ExpiresIn)
        const lifetime = (Number.isFinite(seconds) && seconds > 0 ? seconds : fallbackLifetime / 1000) * 1000
        cache.set(fileId, {url: data.Item.Url, expires: Date.now() + lifetime})
        return data.Item.Url as string
      }
    } catch {
      // Fall through: the plain URL may still work for token-authenticated clients.
    }
    return ''
  })().finally(() => { if (pending.get(fileId) === task) pending.delete(fileId) })
  pending.set(fileId, task)
  return task
}

export async function signImageSrc(src: string): Promise<string> {
  const fileId = fileIdFromImageSrc(src)
  if (!fileId) return src
  const signed = await capability(fileId)
  return signed || src
}

export async function signImageRefs(html: string): Promise<string> {
  if (!html.includes(imagePath)) return html
  const ids = Array.from(new Set(Array.from(html.matchAll(imagePattern), match => fileIdFromImageSrc(match[2])).filter(Boolean)))
  if (!ids.length) return html
  const signed = new Map<string, string>()
  await Promise.all(ids.map(async id => {
    const url = await capability(id)
    if (url) signed.set(id, url)
  }))
  if (!signed.size) return html
  return html.replace(imagePattern, (raw, prefix: string, src: string) => {
    const url = signed.get(fileIdFromImageSrc(src))
    return url ? prefix + url : raw
  })
}
