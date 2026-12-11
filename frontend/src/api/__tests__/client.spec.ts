import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { AxiosRequestConfig } from 'axios'

vi.mock('@/i18n', () => ({
  getLocale: () => 'zh-CN',
}))

import { apiClient } from '../client'

beforeEach(() => {
  localStorage.clear()
})

describe('apiClient multipart requests', () => {
  it('removes the default JSON content type for FormData', async () => {
    let capturedContentType: string | null | undefined
    const originalAdapter = apiClient.defaults.adapter
    apiClient.defaults.adapter = async (config: AxiosRequestConfig) => {
      capturedContentType = config.headers?.get?.('Content-Type') as string | null | undefined
      return {
        data: { code: 0, message: 'success', data: null },
        status: 200,
        statusText: 'OK',
        headers: {},
        config: config as never,
      }
    }

    try {
      const form = new FormData()
      form.append('file', new File(['print("ok")'], 'extractor.py'))
      await apiClient.post('/test-upload', form)
      expect(capturedContentType).not.toBe('application/json')
    } finally {
      apiClient.defaults.adapter = originalAdapter
    }
  })
})
