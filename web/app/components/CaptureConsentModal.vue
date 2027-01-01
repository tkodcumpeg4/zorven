<script setup lang="ts">
// Yakalamayi ACMADAN once okutulan metin. Onay kutusu isaretlenmeden dugme pasif;
// API cagrisini sayfa yapar (confirm). Kapatirken bu pencere gosterilmez.
const props = defineProps<{ open: boolean, busy?: boolean, again?: boolean }>()
const emit = defineEmits<{ (e: 'update:open', v: boolean): void, (e: 'confirm'): void }>()
const { t } = useI18n()

const read = ref(false)
const checkbox = ref<HTMLInputElement | null>(null)
const items = ['recorded', 'storage', 'sensitive', 'duty', 'masked'] as const
let opener: HTMLElement | null = null

watch(() => props.open, async (v) => {
  read.value = false
  if (v) {
    opener = document.activeElement as HTMLElement | null
    await nextTick()
    checkbox.value?.focus()
  } else {
    await nextTick()
    opener?.focus()
  }
})
// Sunucu onayi yeniden isterse kutu bastan isaretlenir.
watch(() => props.again, (v) => { if (v) read.value = false })

function close() { if (!props.busy) emit('update:open', false) }
function onKey(e: KeyboardEvent) { if (e.key === 'Escape' && props.open) close() }
onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

function submit() { if (read.value && !props.busy) emit('confirm') }
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
      data-testid="capture-consent-dialog"
      @click.self="close"
    >
      <div role="dialog" aria-modal="true" aria-labelledby="capture-consent-title" class="max-h-full w-full max-w-lg overflow-y-auto rounded-2xl border border-line bg-surface p-5 shadow-2xl">
        <div class="flex items-center justify-between gap-3 border-b border-line pb-3">
          <h3 id="capture-consent-title" class="flex items-center gap-2 text-sm font-semibold text-fg">
            <Icon name="lucide:circle-dot" class="size-4 shrink-0 text-accent" aria-hidden="true" />
            {{ t('requests.consent.title') }}
          </h3>
          <button type="button" class="grid size-8 shrink-0 cursor-pointer place-items-center rounded-lg text-fg-muted hover:bg-bg hover:text-fg" :aria-label="t('common.close')" @click="close">
            <Icon name="lucide:x" class="size-4" />
          </button>
        </div>

        <form class="space-y-3 pt-4" @submit.prevent="submit">
          <p v-if="again" class="rounded border border-warn/40 p-2 text-xs text-fg" role="alert" data-testid="capture-consent-again">{{ t('requests.consent.again') }}</p>
          <ul class="list-disc space-y-1.5 break-words pl-5 text-xs leading-relaxed text-fg-muted" data-testid="capture-consent-notice">
            <li v-for="k in items" :key="k">{{ t(`requests.consent.${k}`) }}</li>
          </ul>
          <label class="flex cursor-pointer items-start gap-2 text-xs font-medium text-fg">
            <input ref="checkbox" v-model="read" type="checkbox" class="mt-0.5 size-4 shrink-0 accent-[var(--color-accent)]" data-testid="capture-consent-check">
            {{ t('requests.consent.read') }}
          </label>
          <div class="flex flex-wrap justify-end gap-2 pt-1">
            <button type="button" class="cursor-pointer rounded-lg border border-line px-3 py-1.5 text-sm text-fg-muted hover:text-fg disabled:opacity-50" :disabled="busy" data-testid="capture-consent-cancel" @click="close">{{ t('common.cancel') }}</button>
            <button type="submit" class="inline-flex cursor-pointer items-center gap-1.5 rounded-lg bg-accent px-3 py-1.5 text-sm font-semibold text-on-accent hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50" :disabled="!read || busy" data-testid="capture-consent-ok">
              <Icon v-if="busy" name="lucide:loader-circle" class="size-4 animate-spin" />
              {{ t('requests.consent.enable') }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </Teleport>
</template>
