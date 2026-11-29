import {afterEach, describe, expect, it, vi} from 'vitest'
import {fileIdFromImageSrc, signImageRefs, signImageSrc, stripImageSignatures} from './signedImages'

afterEach(() => vi.unstubAllGlobals())

describe('short-lived image capabilities', () => {
  it('finds file ids in stored and signed image URLs', () => {
    expect(fileIdFromImageSrc('/api2/file/getImage?fileId=0123456789abcdef01234567')).toBe('0123456789abcdef01234567')
    expect(fileIdFromImageSrc('/api2/file/getImage?fileId=0123456789ABCDEF01234567')).toBe('0123456789abcdef01234567')
    expect(fileIdFromImageSrc('/api2/file/getImage?fileId=0123456789abcdef01234567&uid=507f1f77bcf86cd799439011&token=1700000000.abcdef')).toBe('0123456789abcdef01234567')
    expect(fileIdFromImageSrc('/file/outputImage?fileId=0123456789abcdef01234567')).toBe('')
    expect(fileIdFromImageSrc('https://example.test/logo.png')).toBe('')
    expect(fileIdFromImageSrc('')).toBe('')
  })

  it('strips capabilities before note content is saved', () => {
    const stored = '<p><img src="/api2/file/getImage?fileId=0123456789abcdef01234567"></p>'
    const rendered = stored.replace('?fileId=', '?fileId=')
      .replace('0123456789abcdef01234567"', '0123456789abcdef01234567&uid=507f1f77bcf86cd799439011&token=1700000000.abcdef"')
    expect(stripImageSignatures(rendered)).toBe(stored)
    expect(stripImageSignatures(stored)).toBe(stored)
    expect(stripImageSignatures('<p><img src="/public/upload/logo.png"></p>')).toBe('<p><img src="/public/upload/logo.png"></p>')
  })

  it('leaves unrelated images untouched', () => {
    const html = '<img src="/file/outputImage?fileId=0123456789abcdef01234567"><img src="https://example.test/a.png">'
    expect(stripImageSignatures(html)).toBe(html)
  })

  it('refuses to issue or attach capabilities to foreign URLs or embedded endpoint paths', async () => {
    vi.stubGlobal('location', {href: 'https://notes.example/note'})
    const fetch = vi.fn()
    vi.stubGlobal('fetch', fetch)
    for (const src of [
      'https://evil.example/api2/file/getImage?fileId=0123456789abcdef01234567',
      '//evil.example/api2/file/getImage?fileId=0123456789abcdef01234567',
      'https://notes.example.evil.example/api2/file/getImage?fileId=0123456789abcdef01234567',
      'https://user@notes.example/api2/file/getImage?fileId=0123456789abcdef01234567',
      'http://notes.example/api2/file/getImage?fileId=0123456789abcdef01234567',
      'https://evil.example/redirect?next=/api2/file/getImage?fileId=0123456789abcdef01234567',
      'https://evil.example/redirect?next=https://notes.example/api2/file/getImage?fileId=0123456789abcdef01234567',
      '/api2/file/getImage?fileId=0123456789abcdef01234567&fileId=other',
    ]) {
      expect(fileIdFromImageSrc(src)).toBe('')
      expect(await signImageSrc(src)).toBe(src)
      const html = `<img src="${src}">`
      expect(await signImageRefs(html)).toBe(html)
      expect(stripImageSignatures(html)).toBe(html)
    }
    expect(fetch).not.toHaveBeenCalled()
  })

  it('signs same-site relative and absolute images without rewriting foreign lookalikes', async () => {
    vi.stubGlobal('location', {href: 'https://notes.example/note'})
    const id = '0123456789abcdef01234568'
    const signed = `/api2/file/getImage?fileId=${id}&uid=user&token=fixture`
    const fetch = vi.fn().mockResolvedValue({ok: true, json: async () => ({Ok: true, Item: {Url: signed, ExpiresIn: 600}})})
    vi.stubGlobal('fetch', fetch)
    const foreign = `<img src="https://evil.example/api2/file/getImage?fileId=${id}">`
    const html = `<img src="https://notes.example:443/api2/file/getImage?fileId=${id}"><img src="/api2/file/getImage?fileId=${id}">${foreign}`
    expect(await signImageRefs(html)).toBe(`<img src="${signed}"><img src="${signed}">${foreign}`)
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(stripImageSignatures(await signImageRefs(html))).toBe(`<img src="/api2/file/getImage?fileId=${id}"><img src="/api2/file/getImage?fileId=${id}">${foreign}`)
  })

  it('recognizes the Wails local origin without trusting a remote server origin', () => {
    vi.stubGlobal('location', {href: 'wails://wails/note'})
    expect(fileIdFromImageSrc('/api2/file/getImage?fileId=0123456789abcdef01234567')).toBe('0123456789abcdef01234567')
    expect(fileIdFromImageSrc('https://notes.example/api2/file/getImage?fileId=0123456789abcdef01234567')).toBe('')
  })

  it('does not reuse a previous account capability or cache its late response', async () => {
    const id = '0123456789abcdef01234569'
    const src = `/api2/file/getImage?fileId=${id}`
    let token = 'old-account'
    vi.stubGlobal('sessionStorage', {getItem: () => token})
    let resolve!: (value: unknown) => void
    const fetch = vi.fn().mockImplementationOnce(() => new Promise(r => {resolve = r}))
      .mockResolvedValue({ok: true, json: async () => ({Ok: true, Item: {Url: src + '&token=new-account-capability'}})})
    vi.stubGlobal('fetch', fetch)
    const old = signImageSrc(src)
    token = 'new-account'
    resolve({ok: true, json: async () => ({Ok: true, Item: {Url: src + '&token=old-account-capability'}})})
    expect(await old).toBe(src)
    expect(await signImageSrc(src)).toBe(src + '&token=new-account-capability')
    expect(fetch).toHaveBeenCalledTimes(2)
  })
})
