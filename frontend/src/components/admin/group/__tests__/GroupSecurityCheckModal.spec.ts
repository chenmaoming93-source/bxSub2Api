import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

const apiMocks = vi.hoisted(() => ({
  listSecurityExtractorScripts: vi.fn(),
  uploadSecurityExtractorScript: vi.fn(),
  deleteSecurityExtractorScript: vi.fn(),
  testSecurityExtractorScript: vi.fn(),
  updateSecurityCheck: vi.fn(),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    groups: {
      listSecurityExtractorScripts: apiMocks.listSecurityExtractorScripts,
      uploadSecurityExtractorScript: apiMocks.uploadSecurityExtractorScript,
      deleteSecurityExtractorScript: apiMocks.deleteSecurityExtractorScript,
      testSecurityExtractorScript: apiMocks.testSecurityExtractorScript,
      updateSecurityCheck: apiMocks.updateSecurityCheck,
    },
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
  }),
}))

vi.mock('@/components/common/BaseDialog.vue', () => ({
  default: {
    name: 'BaseDialog',
    props: ['show', 'title', 'width'],
    template: '<div v-if="show"><slot /><slot name="footer" /></div>',
  },
}))

import GroupSecurityCheckModal from '../GroupSecurityCheckModal.vue'

const existingScript = {
  schema_version: 1,
  script_id: 'extractor-00000000000000000000000000000001',
  original_filename: 'existing.py',
  sha256: '1111111111111111111111111111111111111111111111111111111111111111',
  size_bytes: 128,
  arguments: ['%{script_path}', '--body-file', '%{body_file}'],
  output_format: 'text' as const,
  created_at: '2026-12-10T00:00:00Z',
}

const uploadedScript = {
  ...existingScript,
  script_id: 'extractor-00000000000000000000000000000002',
  original_filename: 'uploaded.py',
  sha256: '2222222222222222222222222222222222222222222222222222222222222222',
}

const group = {
  id: 7,
  name: 'test-group',
  security_check_config: {
    enabled: true,
    rules: [{ dimension: 'Prompt_Injection_and_Jailbreak', threshold: 0.8, action: 'block' }],
    timeout_ms: 500,
    exception_action: 'allow',
    collect_enabled: false,
    sample_rate: 10,
    version: 3,
    extractor: {
      enabled: true,
      script_id: existingScript.script_id,
      script_sha256: existingScript.sha256,
      timeout_ms: 300,
    },
  },
} as any

async function mountModal() {
  const wrapper = mount(GroupSecurityCheckModal, {
    props: { show: false, group },
  })
  await wrapper.setProps({ show: true })
  await flushPromises()
  return wrapper
}

function buttonByText(wrapper: ReturnType<typeof mount>, text: string) {
  const button = wrapper.findAll('button').find((item) => item.text() === text)
  if (!button) throw new Error(`button ${text} not found`)
  return button
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  apiMocks.listSecurityExtractorScripts.mockResolvedValue([existingScript])
  apiMocks.uploadSecurityExtractorScript.mockResolvedValue(uploadedScript)
  apiMocks.deleteSecurityExtractorScript.mockResolvedValue(undefined)
  apiMocks.testSecurityExtractorScript.mockResolvedValue({
    status: 'success',
    normalized_text: 'test output',
    fallback_used: false,
    latency_ms: 12,
    output_bytes: 11,
    arguments: ['script.py'],
  })
  apiMocks.updateSecurityCheck.mockImplementation(async (id: number, config: unknown) => ({ ...group, id, security_check_config: config }))
})

describe('GroupSecurityCheckModal extractor', () => {
  it('loads selected script, tests it and saves its reference', async () => {
    const wrapper = await mountModal()
    expect(apiMocks.listSecurityExtractorScripts).toHaveBeenCalled()
    expect(wrapper.html()).toContain('existing.py')
    expect(wrapper.html()).toContain('python existing.py')

    await buttonByText(wrapper, '测试脚本').trigger('click')
    await flushPromises()
    expect(apiMocks.testSecurityExtractorScript).toHaveBeenCalledWith(
      7,
      expect.objectContaining({
        script_id: existingScript.script_id,
        timeout_ms: 300,
      })
    )
    expect(wrapper.html()).toContain('test output')

    await buttonByText(wrapper, '保存配置').trigger('click')
    await flushPromises()
    expect(apiMocks.updateSecurityCheck).toHaveBeenCalledWith(
      7,
      expect.objectContaining({
        extractor: expect.objectContaining({
          enabled: true,
          script_id: existingScript.script_id,
          script_sha256: existingScript.sha256,
          timeout_ms: 300,
        }),
      })
    )
  })

  it('uploads a script and selects the returned immutable version', async () => {
    const wrapper = await mountModal()
    const fileInput = wrapper.find('input[type="file"]')
    const file = new File(['print("uploaded")'], 'uploaded.py', { type: 'text/x-python' })
    Object.defineProperty(fileInput.element, 'files', { value: [file] })
    await fileInput.trigger('change')
    await buttonByText(wrapper, '上传脚本').trigger('click')
    await flushPromises()

    expect(apiMocks.uploadSecurityExtractorScript).toHaveBeenCalledWith(
      file,
      ['%{script_path}', '--body-file', '%{body_file}'],
      'text'
    )
    expect(wrapper.html()).toContain('uploaded.py')
    expect(wrapper.html()).toContain(uploadedScript.sha256.slice(0, 12))
  })
})
