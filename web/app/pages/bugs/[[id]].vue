<script setup lang="ts">
// Hata bildirimleri: solda liste, sagda yazisma. /bugs/<id> e-postalardaki derin baglantidir.
// Bildiren kendi bildirimlerini, platform yoneticisi ayrica hepsini (view=all) gorur.
import { BUG_DESC_MAX } from '~/lib/bugReport'
import { dateLocale } from '~/plugins/i18n'
import type { BugMessage, BugReport, BugReportRow, BugReportStatus } from '~/types/api'

// Anahtar sabit: bildirim degisince sayfa yeniden kurulmaz (liste, suzgec ve arama korunur).
definePageMeta({ key: 'bugs' })

const POLL_MS = 20000

const api = useApi()
const toast = useToast()
const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const { user, platformAdmin } = useAuth()
const { relativeTime } = useFormat()
const { showModal, sentTick, refreshUnread } = useBugReports()

const id = computed(() => String((route.params as { id?: string }).id ?? ''))

// --- Liste ---
const view = computed<'mine' | 'all'>(() => platformAdmin.value && route.query.view !== 'mine' ? 'all' : 'mine')
const STATUS_FILTERS = ['open', 'in_progress', 'closed', 'all'] as const
const statusFilter = ref<typeof STATUS_FILTERS[number]>('open')
const search = ref('')
const pager = usePagedList<BugReportRow & Partial<BugReport>, { view: string, status: BugReportStatus | 'all', q: string }>(
  (p, f) => f.view === 'all' ? api.pageAdminBugReports(p, f.status, f.q) : api.pageMyBugReports(p),
  {
    queryKey: 'bugpage',
    debounceMs: 250,
    filters: () => ({ view: view.value, status: statusFilter.value, q: view.value === 'all' ? search.value.trim() : '' }),
  },
)
const rows = pager.items
// Eski suzgecin satirlari yeni secimle gorunmesin.
watch([view, statusFilter], () => {
  rows.value = []
  pager.loading.value = true
})

function setView(v: 'mine' | 'all') {
  const q: Record<string, any> = { ...route.query, view: v }
  delete q.bugpage
  router.replace({ path: route.path, query: q })
}
const linkTo = (rid: string) => ({ path: `/bugs/${encodeURIComponent(rid)}`, query: route.query })

// --- Ayrinti ---
const report = ref<BugReport | null>(null)
const messages = ref<BugMessage[]>([])
const detailLoading = ref(false)
const detailError = ref<'' | 'notFound' | 'failed'>('')
const thread = ref<HTMLElement | null>(null)
const draft = ref('')
const internal = ref(false)
const sending = ref(false)
const changing = ref(false)
const formError = ref('')

const statusOf = (err: any): number => err?.statusCode ?? err?.status ?? err?.response?.status ?? 0

let seq = 0
async function loadDetail(silent = false) {
  const rid = id.value
  const my = ++seq
  if (!rid) return
  if (!silent) detailLoading.value = true
  try {
    const r = await api.getBugReport(rid)
    if (my !== seq) return
    const last = messages.value[messages.value.length - 1]?.id
    const first = report.value?.id !== r.report.id
    report.value = r.report
    messages.value = r.messages
    detailError.value = ''
    // En yeni mesaja kaydir: ilk acilista ya da yeni mesaj gelince (yoklama okumayi bolmesin).
    if (first || r.messages[r.messages.length - 1]?.id !== last) scrollToEnd()
    const row = rows.value.find(x => x.id === rid)
    if (row) {
      const wasUnread = row.unread
      Object.assign(row, { unread: false, status: r.report.status, message_count: r.messages.length })
      if (wasUnread || !silent) refreshUnread()
    } else if (!silent) {
      refreshUnread()
    }
  } catch (err) {
    if (my !== seq) return
    if (statusOf(err) === 404) {
      report.value = null
      messages.value = []
      detailError.value = 'notFound'
    } else if (!silent) {
      detailError.value = 'failed'
    }
  } finally {
    if (my === seq) detailLoading.value = false
  }
}

function scrollToEnd() {
  nextTick(() => requestAnimationFrame(() => {
    if (thread.value) thread.value.scrollTop = thread.value.scrollHeight
  }))
}

watch(id, () => {
  report.value = null
  messages.value = []
  detailError.value = ''
  draft.value = ''
  internal.value = false
  formError.value = ''
  loadDetail()
}, { immediate: true })

// Acik bildirim: sekme gorunurken 20 sn'de bir yeni mesaj denetlenir.
let timer: ReturnType<typeof setInterval> | undefined
const poll = () => {
  if (id.value && report.value && document.visibilityState === 'visible') loadDetail(true)
}
onMounted(() => {
  timer = setInterval(poll, POLL_MS)
  document.addEventListener('visibilitychange', poll)
})
onBeforeUnmount(() => {
  clearInterval(timer)
  document.removeEventListener('visibilitychange', poll)
  seq++
})

watch(sentTick, () => pager.reload(true))
// Liste ayrintidan sonra gelirse acik bildirim yine okunmus kalsin.
watch(rows, (list) => {
  const row = list.find(x => x.id === report.value?.id)
  if (row) row.unread = false
})

/** Sunucu iletisi Turkcedir; kullaniciya kendi dilinde, duruma gore ileti gosterilir. */
function actionError(err: unknown): string {
  const s = statusOf(err)
  if (s === 429) return t('bugs.rateLimited')
  if (s === 422) return t('bugs.invalidMessage')
  if (s === 404) return t('bugs.notFound')
  if (s === 403) return t('bugs.forbidden')
  return t('bugs.actionFailed')
}

async function send() {
  const rid = id.value
  const body = draft.value.trim()
  if (sending.value || !body || !report.value) return
  sending.value = true
  formError.value = ''
  try {
    await api.postBugMessage(rid, body, platformAdmin.value && internal.value)
    if (id.value === rid) {
      draft.value = ''
      internal.value = false
      await loadDetail(true)
      scrollToEnd()
    }
    pager.reload(true)
  } catch (err) {
    if (id.value === rid) formError.value = actionError(err)
  } finally {
    sending.value = false
  }
}

function onComposerKey(e: KeyboardEvent) {
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.isComposing) {
    e.preventDefault()
    send()
  }
}

async function setStatus(status: BugReportStatus) {
  const rid = id.value
  changing.value = true
  formError.value = ''
  try {
    await api.setBugReportStatus(rid, status)
    toast.success(t('bugs.statusChanged', { status: statusLabel(status) }))
    if (id.value === rid) await loadDetail(true)
    pager.reload(true)
  } catch (err) {
    toast.error(actionError(err))
  } finally {
    changing.value = false
  }
}

// --- Gorunum yardimcilari ---
const STATUS_KEY: Record<BugReportStatus, string> = { open: 'bugs.statusOpen', in_progress: 'bugs.statusInProgress', closed: 'bugs.statusClosed' }
const statusLabel = (s: BugReportStatus) => t(STATUS_KEY[s] ?? 'bugs.statusOpen')
const statusClass = (s: BugReportStatus) => s === 'open'
  ? 'border-accent/40 bg-accent/10 text-accent'
  : s === 'in_progress' ? 'border-warn/40 bg-warn/10 text-warn' : 'border-line bg-surface-2 text-fg-muted'
const fullTime = (iso: string) => new Date(iso).toLocaleString(dateLocale(), { dateStyle: 'medium', timeStyle: 'short' })

// Sunucunun sistem mesaji sabit Turkcedir ("Durum: ..."); panel dilinde gosterilir.
const SYSTEM_STATUS: Record<string, BugReportStatus> = { 'Durum: Açık': 'open', 'Durum: İşlemde': 'in_progress', 'Durum: Kapalı': 'closed' }
function systemText(m: BugMessage) {
  const s = SYSTEM_STATUS[m.body]
  const text = s ? t('bugs.systemStatus', { status: statusLabel(s) }) : m.body
  return m.author_name ? `${text} · ${m.author_name}` : text
}

/** Bakan kisi bildiren mi: yonetici olmayan yalniz kendi bildirimini gorebilir. */
const isOwn = computed(() => !!report.value && (!platformAdmin.value || (!!user.value?.email && report.value.user_email === user.value.email)))
const mineSide = (m: BugMessage) => m.author === (isOwn.value ? 'reporter' : 'admin')
const authorLabel = (m: BugMessage) => {
  if (mineSide(m)) return t('bugs.you')
  if (m.author === 'admin') return m.author_name && m.author_name !== 'Zorven' ? `${m.author_name} · ${t('bugs.supportTeam')}` : t('bugs.supportTeam')
  return m.author_name || t('bugs.reporter')
}
const technical = computed(() => {
  const r = report.value
  if (!r) return ''
  return [r.diagnostics, r.user_agent && `user-agent: ${r.user_agent}`, r.ip && `ip: ${r.ip}`, `id: ${r.id}`].filter(Boolean).join('\n')
})
const contact = computed(() => report.value?.user_email || report.value?.email || '')
</script>

<template>
  <div class="zv-page space-y-4">
    <header class="flex flex-wrap items-end justify-between gap-3" :class="id ? 'hidden lg:flex' : ''">
      <div class="min-w-0">
        <h1 class="text-xl font-semibold tracking-tight">{{ t('bugs.nav') }}</h1>
        <p class="mt-0.5 text-sm text-fg-muted">{{ t('bugs.subtitle') }}</p>
      </div>
      <button type="button" class="inline-flex cursor-pointer items-center gap-1.5 rounded-lg bg-accent px-3.5 py-2 text-xs font-semibold text-on-accent hover:opacity-90" data-testid="bug-new" @click="showModal = true">
        <Icon name="lucide:plus" class="size-4" />
        {{ t('bugs.newReport') }}
      </button>
    </header>

    <div class="grid items-start gap-4 lg:grid-cols-[minmax(0,21rem)_minmax(0,1fr)]">
      <!-- Liste -->
      <section class="min-w-0 overflow-hidden rounded-xl border border-line bg-surface/70 backdrop-blur-sm" :class="id ? 'hidden lg:block' : ''" data-testid="bugs-pane">
        <div v-if="platformAdmin" class="space-y-2 border-b border-line p-3">
          <div class="grid grid-cols-2 gap-1 rounded-lg border border-line p-0.5">
            <button
              v-for="v in (['all', 'mine'] as const)" :key="v" type="button"
              class="cursor-pointer rounded-md px-2 py-1.5 text-xs"
              :class="view === v ? 'bg-surface-2 font-medium text-fg' : 'text-fg-muted hover:text-fg'"
              :aria-pressed="view === v" :data-testid="`bugs-view-${v}`" @click="setView(v)"
            >{{ t(v === 'all' ? 'bugs.viewAll' : 'bugs.viewMine') }}</button>
          </div>
          <template v-if="view === 'all'">
            <div class="flex flex-wrap gap-1">
              <button
                v-for="s in STATUS_FILTERS" :key="s" type="button"
                class="cursor-pointer rounded-lg border px-2.5 py-1 text-xs"
                :class="statusFilter === s ? 'border-line bg-surface-2 text-fg' : 'border-transparent text-fg-muted hover:text-fg'"
                :aria-pressed="statusFilter === s" :data-testid="`bugs-filter-${s}`" @click="statusFilter = s"
              >{{ s === 'all' ? t('bugs.filterAll') : statusLabel(s) }}</button>
            </div>
            <input
              v-model="search" type="search" maxlength="200" :placeholder="t('bugs.search')" :aria-label="t('bugs.search')"
              class="w-full rounded border border-line bg-bg px-3 py-1.5 text-sm text-fg placeholder:text-fg-subtle focus:border-accent focus:outline-none"
              data-testid="bugs-search"
            >
          </template>
        </div>

        <p v-if="pager.loading.value" class="px-4 py-6 text-sm text-fg-muted">{{ t('common.loading') }}</p>
        <p v-else-if="pager.error.value" class="px-4 py-8 text-center text-sm text-danger" role="alert">{{ t('bugs.listFailed') }}</p>
        <p v-else-if="!rows.length" class="px-4 py-8 text-center text-sm text-fg-muted" data-testid="bugs-empty">{{ t(view === 'all' ? 'bugs.emptyAll' : 'bugs.emptyMine') }}</p>
        <ul v-else class="divide-y divide-line lg:max-h-[70vh] lg:overflow-y-auto" data-testid="bugs-list">
          <li v-for="r in rows" :key="r.id">
            <NuxtLink
              :to="linkTo(r.id)"
              class="block px-4 py-3 transition-colors hover:bg-surface-2"
              :class="r.id === id ? 'bg-surface-2' : ''"
              :aria-current="r.id === id ? 'page' : undefined"
              data-testid="bug-row"
            >
              <span class="flex items-start gap-2">
                <span v-if="r.unread && r.id !== id" class="mt-1.5 size-2 shrink-0 rounded-full bg-accent" role="img" :aria-label="t('bugs.unread')" data-testid="bug-unread" />
                <span class="min-w-0 flex-1 break-words text-sm text-fg" :class="r.unread ? 'font-semibold' : 'font-medium'">{{ r.title }}</span>
                <span class="shrink-0 rounded border px-1.5 text-[10px] leading-4" :class="statusClass(r.status)">{{ statusLabel(r.status) }}</span>
              </span>
              <span class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-fg-muted">
                <span class="font-mono">{{ r.source }}</span>
                <span v-if="view === 'all' && (r.tenant_name || r.tenant_id)" class="min-w-0 truncate font-mono">{{ r.tenant_name || r.tenant_id }}</span>
                <span v-if="view === 'all' && (r.user_email || r.email)" class="min-w-0 break-all">{{ r.user_email || r.email }}</span>
                <span>{{ relativeTime(r.updated_at || r.created_at) }}</span>
                <span class="ml-auto inline-flex items-center gap-1" :title="t('bugs.messageCount', { n: r.message_count ?? 0 })">
                  <Icon name="lucide:message-square" class="size-3" />{{ r.message_count ?? 0 }}
                </span>
              </span>
            </NuxtLink>
          </li>
        </ul>
        <ListPager class="px-4 pb-3" :list="pager" />
      </section>

      <!-- Yazisma -->
      <section class="min-w-0 overflow-hidden rounded-xl border border-line bg-surface/70 backdrop-blur-sm" :class="id ? '' : 'hidden lg:block'" data-testid="bug-pane">
        <NuxtLink v-if="id" :to="{ path: '/bugs', query: route.query }" class="flex min-h-10 items-center gap-1.5 border-b border-line px-4 py-2 text-xs text-fg-muted hover:text-fg lg:hidden" data-testid="bug-back">
          <Icon name="lucide:arrow-left" class="size-4" />{{ t('bugs.back') }}
        </NuxtLink>

        <p v-if="!id" class="px-4 py-16 text-center text-sm text-fg-muted">{{ t('bugs.pick') }}</p>
        <div v-else-if="detailError === 'notFound'" class="px-4 py-14 text-center" role="alert" data-testid="bug-not-found">
          <Icon name="lucide:search-x" class="size-6 text-fg-subtle" />
          <p class="mt-2 text-sm text-fg-muted">{{ t('bugs.notFound') }}</p>
        </div>
        <div v-else-if="!report && detailError" class="px-4 py-14 text-center" role="alert">
          <p class="text-sm text-danger">{{ t('bugs.detailFailed') }}</p>
          <button type="button" class="mt-3 cursor-pointer rounded-lg border border-line px-3 py-1.5 text-xs text-fg-muted hover:text-fg" @click="loadDetail()">{{ t('bugs.retry') }}</button>
        </div>
        <p v-else-if="!report" class="px-4 py-16 text-center text-sm text-fg-muted">{{ t('common.loading') }}</p>

        <div v-else data-testid="bug-detail">
          <div class="space-y-2 border-b border-line p-4">
            <div class="flex flex-wrap items-start justify-between gap-2">
              <h2 class="min-w-0 flex-1 break-words text-base font-semibold text-fg" data-testid="bug-title">{{ report.title }}</h2>
              <span class="shrink-0 rounded border px-2 py-0.5 text-xs" :class="statusClass(report.status)" data-testid="bug-status">{{ statusLabel(report.status) }}</span>
            </div>
            <div class="flex flex-wrap gap-x-3 gap-y-1 text-xs text-fg-muted" data-testid="bug-meta">
              <span class="font-mono">{{ report.version ? `${report.source} ${report.version}` : report.source }}</span>
              <span v-if="report.platform" class="break-all font-mono">{{ report.platform }}</span>
              <span v-if="report.page" class="break-all">{{ t('bugs.page') }}: <span class="font-mono">{{ report.page }}</span></span>
              <span>{{ fullTime(report.created_at) }}</span>
              <template v-if="platformAdmin">
                <span v-if="report.tenant_name || report.tenant_id" class="break-all font-mono">{{ report.tenant_name || report.tenant_id }}</span>
                <a v-if="contact" :href="`mailto:${contact}`" class="break-all text-accent hover:underline">{{ contact }}</a>
                <span v-if="report.email && report.user_email && report.email !== report.user_email" class="break-all">{{ t('bugs.replyEmail') }}: <a :href="`mailto:${report.email}`" class="text-accent hover:underline">{{ report.email }}</a></span>
              </template>
            </div>
            <div class="flex flex-wrap gap-2 pt-1">
              <button v-if="platformAdmin && report.status === 'open'" type="button" :disabled="changing" class="inline-flex cursor-pointer items-center gap-1 rounded border border-line px-2.5 py-1.5 text-xs text-fg-muted hover:text-fg disabled:opacity-50" data-testid="bug-start" @click="setStatus('in_progress')">
                <Icon name="lucide:play" class="size-3" />{{ t('bugs.start') }}
              </button>
              <button v-if="report.status !== 'closed'" type="button" :disabled="changing" class="inline-flex cursor-pointer items-center gap-1 rounded border border-line px-2.5 py-1.5 text-xs text-fg-muted hover:text-fg disabled:opacity-50" data-testid="bug-close" @click="setStatus('closed')">
                <Icon name="lucide:check" class="size-3" />{{ t('bugs.close') }}
              </button>
              <button v-else type="button" :disabled="changing" class="inline-flex cursor-pointer items-center gap-1 rounded border border-line px-2.5 py-1.5 text-xs text-fg-muted hover:text-fg disabled:opacity-50" data-testid="bug-reopen" @click="setStatus('open')">
                <Icon name="lucide:rotate-ccw" class="size-3" />{{ t('bugs.reopen') }}
              </button>
            </div>
          </div>

          <div ref="thread" class="max-h-[60vh] space-y-3 overflow-y-auto p-4" data-testid="bug-thread" aria-live="polite">
            <div class="rounded-lg border border-line bg-bg p-3">
              <p class="label-sys mb-1 text-fg-muted">{{ t('bugs.description') }}</p>
              <p class="whitespace-pre-wrap break-words text-sm text-fg" data-testid="bug-description-text">{{ report.description }}</p>
              <details v-if="technical" class="mt-2 text-xs" data-testid="bug-technical">
                <summary class="cursor-pointer text-fg-muted hover:text-fg">{{ t('bugs.technical') }}</summary>
                <pre class="mt-1 max-h-56 overflow-auto whitespace-pre-wrap break-all rounded border border-line p-2 font-mono text-[11px] text-fg-muted">{{ technical }}</pre>
              </details>
            </div>

            <template v-for="m in messages" :key="m.id">
              <p v-if="m.author === 'system'" class="px-4 text-center text-xs text-fg-subtle" data-testid="bug-msg-system">
                {{ systemText(m) }} · <time :datetime="m.created_at">{{ fullTime(m.created_at) }}</time>
              </p>
              <div v-else class="flex" :class="mineSide(m) ? 'justify-end' : 'justify-start'" :data-testid="`bug-msg-${m.internal ? 'internal' : m.author}`" :data-side="mineSide(m) ? 'right' : 'left'">
                <div
                  class="min-w-0 max-w-[85%] rounded-xl border px-3 py-2"
                  :class="m.internal ? 'border-dashed border-warn/50 bg-warn/10' : mineSide(m) ? 'border-accent/30 bg-accent/10' : 'border-line bg-surface-2'"
                >
                  <p class="flex flex-wrap items-center gap-x-2 text-[11px] text-fg-muted">
                    <span class="font-medium text-fg">{{ authorLabel(m) }}</span>
                    <span v-if="m.internal" class="inline-flex items-center gap-1 text-warn"><Icon name="lucide:lock" class="size-3" />{{ t('bugs.internalNote') }}</span>
                    <time :datetime="m.created_at">{{ fullTime(m.created_at) }}</time>
                  </p>
                  <p class="mt-1 whitespace-pre-wrap break-words text-sm text-fg">{{ m.body }}</p>
                </div>
              </div>
            </template>
            <p v-if="!messages.length" class="py-2 text-center text-xs text-fg-subtle">{{ t('bugs.noMessages') }}</p>
          </div>

          <form class="space-y-2 border-t border-line p-3" @submit.prevent="send">
            <p v-if="formError" class="rounded border border-danger/30 bg-danger/10 p-2 text-xs text-danger" role="alert" data-testid="bug-send-error">{{ formError }}</p>
            <p v-if="platformAdmin && !isOwn && !contact" class="text-xs text-warn">{{ t('bugs.noRecipient') }}</p>
            <p v-if="!platformAdmin && report.status === 'closed'" class="text-xs text-fg-muted" data-testid="bug-closed-hint">{{ t('bugs.closedHint') }}</p>
            <textarea
              v-model="draft" rows="3" :maxlength="BUG_DESC_MAX" :disabled="sending"
              :placeholder="t(internal ? 'bugs.internalPlaceholder' : 'bugs.messagePlaceholder')" :aria-label="t('bugs.message')"
              class="w-full rounded border bg-bg px-3 py-2 text-sm text-fg placeholder:text-fg-subtle focus:border-accent focus:outline-none disabled:opacity-60"
              :class="internal ? 'border-dashed border-warn/50' : 'border-line'"
              data-testid="bug-input"
              @keydown="onComposerKey"
            />
            <div class="flex flex-wrap items-center justify-between gap-2">
              <label v-if="platformAdmin" class="flex min-h-8 cursor-pointer items-center gap-2 text-xs text-fg">
                <input v-model="internal" type="checkbox" class="size-4 accent-[var(--color-accent)]" data-testid="bug-internal">
                {{ t('bugs.internalToggle') }}
              </label>
              <span class="ml-auto hidden text-[11px] text-fg-subtle sm:inline">{{ t('bugs.shortcut') }}</span>
              <button type="submit" :disabled="sending || !draft.trim()" class="ml-auto inline-flex cursor-pointer items-center gap-1.5 rounded-lg bg-accent px-3 py-1.5 text-sm font-semibold text-on-accent hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-60 sm:ml-0" data-testid="bug-send">
                <Icon :name="sending ? 'lucide:loader-circle' : 'lucide:send'" class="size-4" :class="{ 'animate-spin': sending }" />
                {{ t('bugs.send') }}
              </button>
            </div>
          </form>
        </div>
      </section>
    </div>
  </div>
</template>
