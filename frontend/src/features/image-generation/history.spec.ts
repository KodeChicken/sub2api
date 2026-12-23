import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  clearImageAssetCache,
  hydrateImageHistoryRecord,
  listImageHistory,
  readImageAsset,
  saveImageHistory,
  saveImageSessionDraft,
} from './history'
import type { ImageGenerationHistoryRecord } from './types'

const apiMocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
}))

vi.mock('@/api/client', () => ({
  apiClient: apiMocks,
}))

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

describe('image generation history asset loading', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    clearImageAssetCache()
  })

  it('fetches metadata only in listImageHistory without fetching assets', async () => {
    const records: ImageGenerationHistoryRecord[] = [
      {
        id: 'r1',
        sessionId: 's1',
        taskId: '',
        prompt: 'p1',
        model: 'gpt-image-2',
        size: '1024x1024',
        quality: 'auto',
        outputCount: 1,
        apiKeyId: 1,
        apiKeyName: 'k1',
        createdAt: 1,
        images: [{ url: '/api/v1/image-sessions/assets/a1', mimeType: 'image/png' }],
      },
    ]
    apiMocks.get.mockResolvedValueOnce({ data: records })

    const result = await listImageHistory()

    expect(result).toEqual(records)
    expect(apiMocks.get).toHaveBeenCalledTimes(1)
    expect(apiMocks.get).toHaveBeenCalledWith('/image-sessions/records', undefined)
  })

  it('passes session_id query param when listImageHistory receives a sessionId', async () => {
    apiMocks.get.mockResolvedValueOnce({ data: [] })

    await listImageHistory('session-abc')

    expect(apiMocks.get).toHaveBeenCalledWith('/image-sessions/records', { params: { session_id: 'session-abc' } })
  })

  it('caps concurrent asset fetches at 4 across 12 assets', async () => {
    let active = 0
    let maxActive = 0
    const pending: Array<{ resolve: () => void }> = []

    apiMocks.get.mockImplementation(async (path: string) => {
      active += 1
      maxActive = Math.max(maxActive, active)
      const gate = deferred<void>()
      pending.push({ resolve: gate.resolve })
      await gate.promise
      active -= 1
      return { data: new Blob([path], { type: 'image/png' }) }
    })

    const record: ImageGenerationHistoryRecord = {
      id: 'r-many',
      sessionId: 's1',
      taskId: '',
      prompt: 'many',
      model: 'gpt-image-2',
      size: '1024x1024',
      quality: 'auto',
      outputCount: 12,
      apiKeyId: 1,
      apiKeyName: 'k1',
      createdAt: 1,
      images: Array.from({ length: 12 }, (_, index) => ({
        url: `/api/v1/image-sessions/assets/asset-${index}`,
        mimeType: 'image/png',
      })),
    }

    const hydratePromise = hydrateImageHistoryRecord(record)

    while (pending.length < 12) {
      await Promise.resolve()
      if (pending.length > 0) {
        expect(maxActive).toBeLessThanOrEqual(4)
        pending[0].resolve()
        pending.shift()
        if (apiMocks.get.mock.calls.length === 12) break
      }
    }
    while (pending.length > 0) {
      pending.shift()?.resolve()
    }

    const hydrated = await hydratePromise
    expect(maxActive).toBeLessThanOrEqual(4)
    expect(apiMocks.get).toHaveBeenCalledTimes(12)
    expect(hydrated.images.every(image => image.blob instanceof Blob)).toBe(true)
  })

  it('deduplicates concurrent reads, caches resolved blobs, and retries after failure', async () => {
    const first = deferred<{ data: Blob }>()
    apiMocks.get.mockReturnValueOnce(first.promise)

    const url = '/api/v1/image-sessions/assets/shared-1'
    const p1 = readImageAsset(url)
    const p2 = readImageAsset(url)

    expect(apiMocks.get).toHaveBeenCalledTimes(1)
    const blob = new Blob(['ok'], { type: 'image/png' })
    first.resolve({ data: blob })

    await expect(p1).resolves.toBe(blob)
    await expect(p2).resolves.toBe(blob)

    // Repeat read hits cache without another request.
    await expect(readImageAsset(url)).resolves.toBe(blob)
    expect(apiMocks.get).toHaveBeenCalledTimes(1)

    // Failure is not cached and can be retried.
    const flakyUrl = '/api/v1/image-sessions/assets/flaky-1'
    apiMocks.get.mockRejectedValueOnce(new Error('network error'))
    await expect(readImageAsset(flakyUrl)).rejects.toThrow('network error')

    const retryBlob = new Blob(['recovered'], { type: 'image/png' })
    apiMocks.get.mockResolvedValueOnce({ data: retryBlob })
    await expect(readImageAsset(flakyUrl)).resolves.toBe(retryBlob)
    expect(apiMocks.get).toHaveBeenCalledTimes(3)
  })

  it('preserves existing session asset URLs without re-uploading when unhydrated', async () => {
    apiMocks.put.mockResolvedValueOnce({ data: undefined })

    const record: ImageGenerationHistoryRecord = {
      id: 'rec-1',
      sessionId: 'sess-1',
      taskId: '',
      prompt: 'keep url',
      model: 'gpt-image-2',
      size: '1024x1024',
      quality: 'auto',
      outputCount: 1,
      apiKeyId: 1,
      apiKeyName: 'k1',
      createdAt: 100,
      images: [{ url: '/api/v1/image-sessions/assets/img-1', mimeType: 'image/png' }],
      referenceImages: [{ id: 'ref-1', name: 'ref.png', mimeType: 'image/png', assetUrl: '/api/v1/image-sessions/assets/ref-1' } as ImageGenerationHistoryRecord['referenceImages'] extends Array<infer T> ? T : never],
    }

    await saveImageHistory(record)

    expect(apiMocks.get).not.toHaveBeenCalled()
    expect(apiMocks.post).not.toHaveBeenCalled()
    expect(apiMocks.put).toHaveBeenCalledWith('/image-sessions/records/rec-1', record)
  })

  it('re-uploads a blob when saving a draft into a different session', async () => {
    const blob = new Blob(['ref-data'], { type: 'image/png' })
    apiMocks.post
      .mockResolvedValueOnce({ data: { url: '/api/v1/image-sessions/assets/in-s1' } })
      .mockResolvedValueOnce({ data: { url: '/api/v1/image-sessions/assets/in-s2' } })
    apiMocks.put.mockResolvedValue({ data: undefined })

    await saveImageSessionDraft({
      sessionId: 'session-1',
      prompt: 'first',
      referenceImages: [{ id: 'ref-1', name: 'ref.png', mimeType: 'image/png', blob }],
      updatedAt: 1,
    })
    await saveImageSessionDraft({
      sessionId: 'session-2',
      prompt: 'second',
      referenceImages: [{ id: 'ref-1', name: 'ref.png', mimeType: 'image/png', blob }],
      updatedAt: 2,
    })

    expect(apiMocks.post).toHaveBeenCalledTimes(2)
    expect(apiMocks.post).toHaveBeenNthCalledWith(1, '/image-sessions/session-1/assets', expect.any(FormData), expect.anything())
    expect(apiMocks.post).toHaveBeenNthCalledWith(2, '/image-sessions/session-2/assets', expect.any(FormData), expect.anything())
    expect(apiMocks.put).toHaveBeenNthCalledWith(2, '/image-sessions/session-2/draft', expect.objectContaining({
      referenceImages: [expect.objectContaining({ assetUrl: '/api/v1/image-sessions/assets/in-s2' })],
    }))
  })
})
