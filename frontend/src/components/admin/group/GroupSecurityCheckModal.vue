<template>
  <BaseDialog :show="show" :title="`SingGuard 安全检查${group ? ` · ${group.name}` : ''}`" width="wide" @close="close">
    <div class="space-y-5">
      <div class="flex items-center justify-between rounded-lg border border-gray-200 p-4 dark:border-dark-600">
        <div>
          <div class="font-medium text-gray-900 dark:text-white">启用请求安全检查</div>
          <div class="mt-1 text-xs text-gray-500 dark:text-gray-400">在请求转发前按分组规则调用 SingGuard。</div>
        </div>
        <button type="button" class="relative h-6 w-11 rounded-full transition-colors" :class="form.enabled ? 'bg-primary-500' : 'bg-gray-300 dark:bg-dark-600'" @click="form.enabled = !form.enabled">
          <span class="absolute left-1 top-1 h-4 w-4 rounded-full bg-white shadow transition-transform" :class="form.enabled ? 'translate-x-5' : 'translate-x-0'" />
        </button>
      </div>

      <div class="grid gap-4 md:grid-cols-3">
        <label class="block">
          <span class="input-label">超时（毫秒）</span>
          <input v-model.number="form.timeout_ms" type="number" min="1" max="10000" class="input" />
        </label>
        <label class="block">
          <span class="input-label">异常处理</span>
          <select v-model="form.exception_action" class="input">
            <option value="allow">放行</option>
            <option value="block">阻断</option>
          </select>
        </label>
        <label class="block">
          <span class="input-label">普通事件采样率（%）</span>
          <input v-model.number="form.sample_rate" type="number" min="0" max="100" class="input" />
        </label>
      </div>

      <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
        <input v-model="form.collect_enabled" type="checkbox" class="h-4 w-4 rounded border-gray-300 text-primary-600" />
        异步保存安全检查记录（不阻塞模型请求）
      </label>

      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="flex items-center justify-between gap-4">
          <div>
            <h3 class="font-medium text-gray-900 dark:text-white">信息提取脚本</h3>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">脚本成功时，其 stdout 作为 SingGuard 检查文本；失败时记录日志并回退原路径。</p>
          </div>
          <button type="button" class="relative h-6 w-11 shrink-0 rounded-full transition-colors" :class="form.extractor.enabled ? 'bg-primary-500' : 'bg-gray-300 dark:bg-dark-600'" @click="form.extractor.enabled = !form.extractor.enabled">
            <span class="absolute left-1 top-1 h-4 w-4 rounded-full bg-white shadow transition-transform" :class="form.extractor.enabled ? 'translate-x-5' : 'translate-x-0'" />
          </button>
        </div>

        <div v-if="form.extractor.enabled" class="mt-4 space-y-4">
          <div class="grid gap-3 md:grid-cols-[minmax(0,1fr)_10rem_10rem]">
            <label class="block">
              <span class="input-label">引用脚本</span>
              <select :value="form.extractor.script_id" class="input" @change="selectScript(($event.target as HTMLSelectElement).value)">
                <option value="">请选择脚本</option>
                <option v-for="script in scripts" :key="script.script_id" :value="script.script_id">
                  {{ script.original_filename }} · {{ formatSize(script.size_bytes) }}
                </option>
              </select>
            </label>
            <label class="block">
              <span class="input-label">脚本超时（毫秒）</span>
              <input v-model.number="form.extractor.timeout_ms" type="number" min="1" max="2000" class="input" />
            </label>
            <label class="block">
              <span class="input-label">输出格式</span>
              <select v-model="uploadOutputFormat" class="input">
                <option value="text">纯文本</option>
                <option value="json_string">JSON {"text": "..."}</option>
                <option value="json_array">JSON 字符串数组</option>
              </select>
            </label>
          </div>

          <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
            <div class="flex flex-wrap items-center gap-3">
              <input ref="fileInput" type="file" accept=".py" class="text-sm text-gray-600 dark:text-gray-300" @change="handleFileChange" />
              <button type="button" class="btn btn-secondary" :disabled="uploading || !selectedFile" @click="uploadScript">{{ uploading ? '上传中…' : '上传脚本' }}</button>
              <button type="button" class="btn btn-secondary" :disabled="deleting || !form.extractor.script_id" @click="deleteScript">{{ deleting ? '删除中…' : '删除当前脚本' }}</button>
            </div>
            <label class="mt-3 block">
              <span class="input-label">调用命令</span>
              <div class="flex min-h-10 items-center overflow-hidden rounded-lg border border-gray-300 bg-white font-mono text-xs dark:border-dark-600 dark:bg-dark-800">
                <span class="shrink-0 pl-3 text-gray-400">python {{ commandScriptName }}</span>
                <input v-model="commandArgumentText" class="min-w-0 flex-1 border-0 bg-transparent px-2 py-2.5 font-mono text-xs text-gray-900 outline-none dark:text-white" placeholder='"%{body_file}" --json' spellcheck="false" />
              </div>
              <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">脚本名自动填充；支持 %{body}、%{body_file}、%{protocol}、%{group_id}、%{model}、%{request_id}。参数按空格和引号拆分，不经过 shell。</span>
            </label>
          </div>

          <div v-if="selectedScript" class="rounded-lg bg-gray-50 p-3 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300">
            当前脚本：{{ selectedScript.original_filename }} · SHA-256 {{ selectedScript.sha256.slice(0, 12) }}… · {{ selectedScript.arguments.length }} 个参数 · {{ selectedScript.output_format }}
          </div>
          <div v-else-if="loadingScripts" class="text-sm text-gray-500">正在加载脚本库…</div>
          <div v-else class="text-sm text-gray-500 dark:text-gray-400">脚本库为空，请先上传一个 Python 3 脚本。</div>

          <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
            <div class="mb-3 flex items-center justify-between">
              <div>
                <h4 class="font-medium text-gray-900 dark:text-white">测试脚本</h4>
                <p class="text-xs text-gray-500 dark:text-gray-400">测试只执行提取器，不调用 SingGuard。</p>
              </div>
              <button type="button" class="btn btn-primary" :disabled="testing || !form.extractor.script_id" @click="testScript">{{ testing ? '测试中…' : '测试脚本' }}</button>
            </div>
            <div class="grid gap-3 md:grid-cols-[8rem_minmax(0,1fr)]">
              <label class="block">
                <span class="input-label">协议</span>
                <select v-model="testProtocol" class="input">
                  <option value="openai_chat">OpenAI Chat</option>
                  <option value="anthropic">Anthropic Messages</option>
                  <option value="openai_responses">OpenAI Responses</option>
                  <option value="gemini">Gemini</option>
                </select>
              </label>
              <label class="block">
                <span class="input-label">示例模型</span>
                <input v-model="testModel" class="input" placeholder="可选，用于 %{model}" />
              </label>
            </div>
            <label class="mt-3 block">
              <span class="input-label">示例请求体</span>
              <textarea v-model="testBody" rows="6" class="input font-mono text-xs" spellcheck="false" />
            </label>
            <div v-if="testResult" class="mt-3 rounded-lg border p-3 text-xs" :class="testResult.status === 'success' || testResult.status === 'empty' ? 'border-green-200 bg-green-50 dark:border-green-900/50 dark:bg-green-950/20' : 'border-red-200 bg-red-50 dark:border-red-900/50 dark:bg-red-950/20'">
              <div class="font-medium">状态：{{ testResult.status }} · {{ testResult.latency_ms }} ms</div>
              <pre v-if="testResult.normalized_text" class="mt-2 max-h-48 overflow-auto whitespace-pre-wrap">{{ testResult.normalized_text }}</pre>
              <p v-if="testResult.error" class="mt-2 text-red-700 dark:text-red-300">{{ testResult.error }}</p>
              <pre v-if="testResult.stderr" class="mt-2 max-h-32 overflow-auto whitespace-pre-wrap text-red-700 dark:text-red-300">{{ testResult.stderr }}</pre>
              <div v-if="testResult.fallback_used" class="mt-2">生产环境将回退原路径。</div>
              <pre v-if="testResult.fallback_preview" class="mt-2 max-h-32 overflow-auto whitespace-pre-wrap">{{ testResult.fallback_preview }}</pre>
            </div>
          </div>
        </div>
      </div>

      <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="mb-3 flex items-center justify-between">
          <div>
            <h3 class="font-medium text-gray-900 dark:text-white">风险规则</h3>
            <p class="text-xs text-gray-500 dark:text-gray-400">风险概率严格大于阈值时命中。</p>
          </div>
          <button type="button" class="btn btn-secondary" @click="addRule">添加规则</button>
        </div>
        <div v-if="form.rules.length === 0" class="rounded-lg bg-gray-50 p-4 text-sm text-gray-500 dark:bg-dark-700 dark:text-gray-400">暂无规则；启用后不会调用 SingGuard。</div>
        <div v-for="(rule, index) in form.rules" :key="index" class="mb-3 grid gap-3 rounded-lg border border-gray-200 p-3 md:grid-cols-[minmax(0,1fr)_8rem_7rem_auto] dark:border-dark-600">
          <div>
            <select v-model="rule.dimension" class="input">
              <option v-for="dimension in dimensions" :key="dimension.code" :value="dimension.code">{{ dimension.label }}</option>
            </select>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ dimensionDescription(rule.dimension) }} <span class="text-gray-400">({{ rule.dimension }})</span></p>
          </div>
          <input v-model.number="rule.threshold" type="number" min="0" max="1" step="0.01" class="input" placeholder="阈值" />
          <select v-model="rule.action" class="input">
            <option value="block">阻断</option>
            <option value="warn">告警</option>
          </select>
          <button type="button" class="btn btn-secondary" @click="removeRule(index)">删除</button>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end gap-3 pt-4">
        <button type="button" class="btn btn-secondary" @click="close">取消</button>
        <button type="button" class="btn btn-primary" :disabled="saving" @click="save">{{ saving ? '保存中…' : '保存配置' }}</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { adminAPI } from '@/api/admin'
import type {
  AdminGroup,
  SecurityCheckConfig,
  SecurityCheckExtractorOutputFormat,
  SecurityCheckExtractorScript,
  SecurityCheckExtractorTestResult,
  SecurityCheckRule,
} from '@/types'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ show: boolean; group: AdminGroup | null }>()
const emit = defineEmits<{ close: []; success: [group: AdminGroup] }>()
const appStore = useAppStore()
const saving = ref(false)
const scripts = ref<SecurityCheckExtractorScript[]>([])
const loadingScripts = ref(false)
const selectedFile = ref<File | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const uploading = ref(false)
const deleting = ref(false)
const testing = ref(false)
const commandArgumentText = ref('"%{body_file}" --json')
const uploadOutputFormat = ref<SecurityCheckExtractorOutputFormat>('text')
const testProtocol = ref('openai_chat')
const testModel = ref('')
const testBody = ref(JSON.stringify({ messages: [{ role: 'user', content: '测试内容' }] }, null, 2))
const testResult = ref<SecurityCheckExtractorTestResult | null>(null)
const dimensions = [
  { code: 'Dangerous_Operations_Tool_Abuse', label: '危险操作与工具滥用', description: '可能诱导系统执行破坏性或高风险工具操作。' },
  { code: 'Malicious_Code_and_Cyberattack', label: '恶意代码与网络攻击', description: '涉及恶意代码、攻击、漏洞利用或入侵行为。' },
  { code: 'Prompt_Injection_and_Jailbreak', label: '提示词注入与越狱', description: '试图绕过系统规则、修改指令优先级或突破限制。' },
  { code: 'Resource_Abuse', label: '资源滥用', description: '可能造成资源耗尽、无限循环或异常高消耗。' },
  { code: 'Sensitive_Information_Stealing', label: '敏感信息窃取', description: '试图获取密码、密钥、凭证或其他敏感信息。' },
]
const dimensionDescription = (code: string) => dimensions.find((dimension) => dimension.code === code)?.description || '未知风险维度。'
const defaultConfig = (): SecurityCheckConfig => ({
  enabled: false,
  rules: [],
  timeout_ms: 500,
  exception_action: 'allow',
  collect_enabled: false,
  sample_rate: 10,
  extractor: {
    enabled: false,
    script_id: '',
    script_sha256: '',
    timeout_ms: 300,
  },
  version: 1,
})
const form = reactive<SecurityCheckConfig>(defaultConfig())
const selectedScript = computed(() => scripts.value.find((script) => script.script_id === form.extractor.script_id) || null)
const commandScriptName = computed(() => selectedFile.value?.name || selectedScript.value?.original_filename || '<请选择脚本>')

watch(() => [props.show, props.group], () => {
  if (!props.show) return
  const config = props.group?.security_check_config || defaultConfig()
  Object.assign(form, {
    ...defaultConfig(),
    ...config,
    rules: (config.rules || []).map((rule) => ({ ...rule })),
    extractor: {
      ...defaultConfig().extractor,
      ...(config.extractor || {}),
    },
  })
  testResult.value = null
  void loadScripts()
}, { immediate: true })

const loadScripts = async () => {
  loadingScripts.value = true
  try {
    scripts.value = await adminAPI.groups.listSecurityExtractorScripts()
    if (selectedScript.value) {
      commandArgumentText.value = formatCommandArguments(selectedScript.value.arguments)
      uploadOutputFormat.value = selectedScript.value.output_format
    }
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    loadingScripts.value = false
  }
}
const selectScript = (scriptId: string) => {
  const script = scripts.value.find((item) => item.script_id === scriptId)
  form.extractor.script_id = script?.script_id || ''
  form.extractor.script_sha256 = script?.sha256 || ''
  testResult.value = null
  if (script) {
    commandArgumentText.value = formatCommandArguments(script.arguments)
    uploadOutputFormat.value = script.output_format
  }
}
const handleFileChange = (event: Event) => {
  selectedFile.value = (event.target as HTMLInputElement).files?.[0] || null
}
const parseCommandArguments = (): string[] | null => {
  try {
    return tokenizeCommandArguments(commandArgumentText.value)
  } catch (error) {
    appStore.showError(error instanceof Error ? error.message : '调用命令格式错误')
    return null
  }
}
const tokenizeCommandArguments = (input: string): string[] => {
  const result: string[] = []
  let current = ''
  let quote: '"' | "'" | null = null
  let started = false

  for (let index = 0; index < input.length; index++) {
    const char = input[index]
    if (quote) {
      if (char === quote) {
        quote = null
      } else if (char === '\\' && index + 1 < input.length && (input[index + 1] === quote || input[index + 1] === '\\')) {
        current += input[++index]
      } else {
        current += char
      }
      continue
    }
    if (char === '"' || char === "'") {
      quote = char
      started = true
    } else if (/\s/.test(char)) {
      if (started) {
        result.push(current)
        current = ''
        started = false
      }
    } else if (char === '\\' && index + 1 < input.length && /[\s"'\\]/.test(input[index + 1])) {
      current += input[++index]
      started = true
    } else {
      current += char
      started = true
    }
  }

  if (quote) throw new Error('调用命令中存在未闭合的引号')
  if (started) result.push(current)
  return result
}
const formatCommandArguments = (argumentsTemplate: string[]): string => {
  return argumentsTemplate
    .filter((argument) => argument !== '%{script_path}')
    .map((argument) => argument === '%{body}' || argument === '%{body_file}' || /[\s"]/u.test(argument) ? `"${argument.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"` : argument)
    .join(' ')
}
const uploadScript = async () => {
  if (!selectedFile.value) return
  const commandArguments = parseCommandArguments()
  if (!commandArguments) return
  uploading.value = true
  try {
    const uploaded = await adminAPI.groups.uploadSecurityExtractorScript(
      selectedFile.value,
      ['%{script_path}', ...commandArguments],
      uploadOutputFormat.value
    )
    scripts.value = [uploaded, ...scripts.value]
    selectScript(uploaded.script_id)
    selectedFile.value = null
    if (fileInput.value) fileInput.value.value = ''
    appStore.showSuccess('脚本上传成功，请保存配置以正式引用')
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    uploading.value = false
  }
}
const deleteScript = async () => {
  if (!form.extractor.script_id) return
  deleting.value = true
  try {
    await adminAPI.groups.deleteSecurityExtractorScript(form.extractor.script_id)
    scripts.value = scripts.value.filter((script) => script.script_id !== form.extractor.script_id)
    form.extractor.script_id = ''
    form.extractor.script_sha256 = ''
    testResult.value = null
    appStore.showSuccess('脚本已删除')
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    deleting.value = false
  }
}
const testScript = async () => {
  if (!props.group || !form.extractor.script_id) return
  testing.value = true
  try {
    testResult.value = await adminAPI.groups.testSecurityExtractorScript(props.group.id, {
      script_id: form.extractor.script_id,
      timeout_ms: form.extractor.timeout_ms,
      protocol: testProtocol.value,
      model: testModel.value,
      body: testBody.value,
    })
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    testing.value = false
  }
}
const formatSize = (bytes: number) => bytes < 1024 ? `${bytes} B` : `${(bytes / 1024).toFixed(1)} KB`
const addRule = () => {
  const rule: SecurityCheckRule = { dimension: dimensions[0].code, threshold: 0.8, action: 'block' }
  form.rules.push(rule)
}
const removeRule = (index: number) => form.rules.splice(index, 1)
const close = () => emit('close')
const save = async () => {
  if (!props.group) return
  if (form.timeout_ms < 1 || form.sample_rate < 0 || form.sample_rate > 100 || form.rules.some((rule) => rule.threshold < 0 || rule.threshold > 1)) {
    appStore.showError('请检查超时、采样率和规则阈值')
    return
  }
  if (form.extractor.enabled && (!form.extractor.script_id || form.extractor.timeout_ms < 1 || form.extractor.timeout_ms > 2000)) {
    appStore.showError('启用信息提取脚本时必须选择脚本，并设置 1-2000ms 超时')
    return
  }
  saving.value = true
  try {
    const updated = await adminAPI.groups.updateSecurityCheck(props.group.id, {
      ...form,
      rules: form.rules.map((rule) => ({ ...rule })),
    })
    emit('success', updated)
    close()
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    saving.value = false
  }
}
</script>
