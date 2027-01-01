<script setup lang="ts">
// "Hata bildir" penceresi (ust bardan ve /bugs sayfasindan acilir). Teknik ayrintilar yalniz kullanici isaretlerse,
// kutuda gordugu metnin aynisi gonderilir.
import { BUG_DESC_MAX, BUG_TITLE_MAX, bugDiagnostics, invalidBugFields, serverBugFields, shortPlatform, type BugField } from '~/lib/bugReport'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ (e: 'update:open', v: boolean): void, (e: 'sent', id: string): void }>()
const { t } = useI18n()
const api = useApi()
const router = useRouter()

const title = ref('')
const description = ref('')
const includeDiag = ref(false)
const version = ref('')
const platform = ref('')
// Yalniz yol: sorgu dizgisi belirtec tasiyabilir.
const page = ref('')
const sending = ref(false)
const sentId = ref('')
const formError = ref('')
const badFields = ref<BugField[]>([])
const titleInput = ref<HTMLInputElement | null>(null)

// Alan duzeltilmeye baslayinca hatasi kalkar.
watch(title, () => { badFields.value = badFields.value.filter(f => f !== 'title') })
watch(description, () => { badFields.value = badFields.value.filter(f => f !== 'description') })

const diagnostics = computed(() => bugDiagnostics({ page: page.value, version: version.value, platform: platform.value }))

watch(() => props.open, async (v) => {
  if (!v) return
  if (sentId.value) {
    sentId.value = ''
    title.value = ''
    description.value = ''
    includeDiag.value = false
  }
  formError.value = ''
  badFields.value = []
  page.value = router.currentRoute.value.path.slice(0, 300)
  platform.value = shortPlatform(navigator.userAgent)
  nextTick(() => titleInput.value?.focus())
  if (!version.value) version.value = (await api.getServerVersion()).slice(0, 40)
})

function close() { if (!sending.value) emit('update:open', false) }
function onKey(e: KeyboardEvent) { if (e.key === 'Escape' && props.open) close() }
onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

async function submit() {
  if (sending.value) return
  formError.value = ''
  badFields.value = invalidBugFields(title.value, description.value)
  if (badFields.value.length) return
  sending.value = true
  try {
    const res = await api.createBugReport({
      title: title.value.trim(),
      description: description.value.trim(),
      source: 'panel',
      page: page.value,
      ...(includeDiag.value
        ? { version: version.value || undefined, platform: platform.value || undefined, diagnostics: diagnostics.value }
        : {}),
    })
    sentId.value = res.id
    emit('sent', res.id)
  } catch (err: any) {
    const status = err?.statusCode ?? err?.status ?? err?.response?.status
    if (status === 429) {
      formError.value = t('bugReport.rateLimited')
    } else if (status === 422) {
      badFields.value = serverBugFields(err?.data)
      if (!badFields.value.length) formError.value = err?.data?.error?.message || t('bugReport.failed')
    } else {
      formError.value = err?.data?.error?.message || t('bugReport.failed')
    }
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
      data-testid="bug-report-dialog"
      @click.self="close"
    >
      <div role="dialog" aria-modal="true" :aria-label="t('bugReport.title')" class="max-h-full w-full max-w-lg overflow-y-auto rounded-2xl border border-line bg-surface p-5 shadow-2xl">
        <div class="flex items-center justify-between gap-3 border-b border-line pb-3">
          <h3 class="flex items-center gap-2 text-sm font-semibold text-fg">
            <Icon name="lucide:bug" class="size-4 text-accent" aria-hidden="true" />
            {{ t('bugReport.title') }}
          </h3>
          <button type="button" class="grid size-8 cursor-pointer place-items-center rounded-lg text-fg-muted hover:bg-bg hover:text-fg" :aria-label="t('common.close')" @click="close">
            <Icon name="lucide:x" class="size-4" />
          </button>
        </div>

        <div v-if="sentId" class="pt-4 text-sm" role="status" data-testid="bug-report-success">
          <p class="flex items-start gap-2 text-fg"><Icon name="lucide:circle-check" class="mt-0.5 size-4 shrink-0 text-accent" />{{ t('bugReport.sent') }}</p>
          <p class="mt-2 text-xs text-fg-muted">{{ t('bugReport.reference') }} <code class="select-all break-all font-mono text-fg">{{ sentId }}</code></p>
          <div class="mt-5 flex justify-end">
            <button type="button" class="cursor-pointer rounded-lg bg-accent px-3 py-1.5 text-sm font-semibold text-on-accent hover:opacity-90" @click="close">{{ t('common.close') }}</button>
          </div>
        </div>

        <form v-else class="space-y-3 pt-4" novalidate @submit.prevent="submit">
          <p v-if="formError" class="rounded border border-danger/30 bg-danger/10 p-2 text-xs text-danger" role="alert" data-testid="bug-report-error">{{ formError }}</p>
          <div>
            <label for="bug-title" class="mb-1 block text-xs font-medium text-fg-muted">{{ t('bugReport.fieldTitle') }}</label>
            <input
              id="bug-title"
              ref="titleInput"
              v-model="title"
              type="text"
              :maxlength="BUG_TITLE_MAX"
              :placeholder="t('bugReport.titlePlaceholder')"
              :aria-invalid="badFields.includes('title')"
              class="w-full rounded border bg-bg px-3 py-1.5 text-sm text-fg placeholder:text-fg-subtle focus:border-accent focus:outline-none"
              :class="badFields.includes('title') ? 'border-danger' : 'border-line'"
            >
            <p v-if="badFields.includes('title')" class="mt-1 text-xs text-danger" data-testid="bug-report-title-error">{{ t('bugReport.titleError') }}</p>
          </div>
          <div>
            <label for="bug-description" class="mb-1 block text-xs font-medium text-fg-muted">{{ t('bugReport.fieldDescription') }}</label>
            <textarea
              id="bug-description"
              v-model="description"
              rows="5"
              :maxlength="BUG_DESC_MAX"
              :placeholder="t('bugReport.descriptionPlaceholder')"
              :aria-invalid="badFields.includes('description')"
              class="w-full rounded border bg-bg px-3 py-1.5 text-sm text-fg placeholder:text-fg-subtle focus:border-accent focus:outline-none"
              :class="badFields.includes('description') ? 'border-danger' : 'border-line'"
            />
            <p v-if="badFields.includes('description')" class="mt-1 text-xs text-danger" data-testid="bug-report-description-error">{{ t('bugReport.descriptionError') }}</p>
          </div>

          <label class="flex cursor-pointer items-center gap-2 text-xs text-fg">
            <input v-model="includeDiag" type="checkbox" class="size-4 accent-[var(--color-accent)]" data-testid="bug-report-diag-toggle">
            {{ t('bugReport.includeDiagnostics') }}
          </label>
          <div v-if="includeDiag">
            <p class="mb-1 text-xs text-fg-muted">{{ t('bugReport.diagnosticsPreview') }}</p>
            <pre class="max-h-32 overflow-auto whitespace-pre-wrap break-all rounded border border-line bg-bg p-2 font-mono text-[11px] text-fg-muted" data-testid="bug-report-diag">{{ diagnostics }}</pre>
          </div>
          <p class="text-[11px] leading-relaxed text-fg-subtle">{{ t('bugReport.privacyNote') }}</p>

          <div class="flex justify-end gap-2 pt-1">
            <button type="button" class="cursor-pointer rounded-lg border border-line px-3 py-1.5 text-sm text-fg-muted hover:text-fg" :disabled="sending" @click="close">{{ t('common.cancel') }}</button>
            <button type="submit" class="inline-flex cursor-pointer items-center gap-1.5 rounded-lg bg-accent px-3 py-1.5 text-sm font-semibold text-on-accent hover:opacity-90 disabled:opacity-60" :disabled="sending" data-testid="bug-report-send">
              <Icon v-if="sending" name="lucide:loader-circle" class="size-4 animate-spin" />
              {{ t('bugReport.send') }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </Teleport>
</template>
