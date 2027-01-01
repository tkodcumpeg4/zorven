<script setup lang="ts">
// Yeniden gonderme onayi: nereye ne gidecegini gosterir. GET/HEAD/OPTIONS disinda
// (ya da sunucu istediginde) onay kutusu zorunlu; sayfa o durumda confirm:true gonderir.
const props = defineProps<{ open: boolean, method: string, host: string, path: string, needsCheck: boolean, again?: boolean }>()
const emit = defineEmits<{ (e: 'update:open', v: boolean): void, (e: 'confirm'): void }>()
const { t } = useI18n()

const accepted = ref(false)
const checkbox = ref<HTMLInputElement | null>(null)
const sendButton = ref<HTMLButtonElement | null>(null)
let opener: HTMLElement | null = null

watch(() => props.open, async (v) => {
  accepted.value = false
  if (v) {
    opener = document.activeElement as HTMLElement | null
    await nextTick()
    if (props.needsCheck) checkbox.value?.focus()
    else sendButton.value?.focus()
  } else {
    await nextTick()
    opener?.focus()
  }
})

function close() { emit('update:open', false) }
function onKey(e: KeyboardEvent) { if (e.key === 'Escape' && props.open) close() }
onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

function submit() { if (!props.needsCheck || accepted.value) emit('confirm') }
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
      data-testid="replay-confirm-dialog"
      @click.self="close"
    >
      <div role="dialog" aria-modal="true" aria-labelledby="replay-confirm-title" class="max-h-full w-full max-w-lg overflow-y-auto rounded-2xl border border-line bg-surface p-5 shadow-2xl">
        <div class="flex items-center justify-between gap-3 border-b border-line pb-3">
          <h3 id="replay-confirm-title" class="flex items-center gap-2 text-sm font-semibold text-fg">
            <Icon name="lucide:repeat-2" class="size-4 shrink-0 text-accent" aria-hidden="true" />
            {{ t('requests.confirmReplay.title') }}
          </h3>
          <button type="button" class="grid size-8 shrink-0 cursor-pointer place-items-center rounded-lg text-fg-muted hover:bg-bg hover:text-fg" :aria-label="t('common.close')" @click="close">
            <Icon name="lucide:x" class="size-4" />
          </button>
        </div>

        <form class="space-y-3 pt-4" @submit.prevent="submit">
          <p v-if="again" class="rounded border border-warn/40 p-2 text-xs text-fg" role="alert" data-testid="replay-confirm-again">{{ t('requests.confirmReplay.again') }}</p>
          <div class="flex items-start gap-2 rounded border border-line bg-bg p-2" data-testid="replay-confirm-target">
            <MethodBadge :method="method" />
            <span class="min-w-0 break-all font-mono text-xs text-fg">{{ host }}{{ path }}</span>
          </div>
          <ul class="list-disc space-y-1.5 break-words pl-5 text-xs leading-relaxed text-fg-muted">
            <li>{{ t('requests.confirmReplay.resend') }}</li>
            <li>{{ t('requests.confirmReplay.sideEffects') }}</li>
          </ul>
          <label v-if="needsCheck" class="flex cursor-pointer items-start gap-2 text-xs font-medium text-fg">
            <input ref="checkbox" v-model="accepted" type="checkbox" class="mt-0.5 size-4 shrink-0 accent-[var(--color-accent)]" data-testid="replay-confirm-check">
            {{ t('requests.confirmReplay.accept') }}
          </label>
          <div class="flex flex-wrap justify-end gap-2 pt-1">
            <button type="button" class="cursor-pointer rounded-lg border border-line px-3 py-1.5 text-sm text-fg-muted hover:text-fg" data-testid="replay-confirm-cancel" @click="close">{{ t('common.cancel') }}</button>
            <button ref="sendButton" type="submit" class="cursor-pointer rounded-lg bg-accent px-3 py-1.5 text-sm font-semibold text-on-accent hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50" :disabled="needsCheck && !accepted" data-testid="replay-confirm-ok">{{ t('requests.confirmReplay.send') }}</button>
          </div>
        </form>
      </div>
    </div>
  </Teleport>
</template>
