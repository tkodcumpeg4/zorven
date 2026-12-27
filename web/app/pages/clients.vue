<script setup lang="ts">
import type { Client } from '~/types/api'

const api = useApi()
const { t } = useI18n()
const toast = useToast()
const { relativeTime } = useFormat()
const { openUpgrade, loadBillingData } = useBilling()

const pager = usePagedList<Client>(p => api.pageClients(p))
const clients = pager.items
const { isPrivileged } = useRole()
// Istemci adini degistirme.
const renameTarget = ref<Client | null>(null)
const renameName = ref('')
const renaming = ref(false)

function openRename(c: Client) {
  renameTarget.value = c
  renameName.value = c.name
}

async function saveRename() {
  if (!renameTarget.value) return
  renaming.value = true
  try {
    const nn = renameName.value.trim()
    if (nn && nn !== renameTarget.value.name) {
      const upd = await api.renameClient(renameTarget.value.id, nn)
      const i = clients.value.findIndex(x => x.id === renameTarget.value!.id)
      if (i >= 0) clients.value[i] = { ...clients.value[i], ...upd }
    }
    renameTarget.value = null
    toast.success(t('clients.renamed'))
  } catch (e: any) {
    toast.error(e?.data?.error?.message || e?.data?.error || t('clients.renameError'))
  } finally {
    renaming.value = false
  }
}

const pending = pager.loading
const saving = ref(false)
const newName = ref('')

/** Token yalnizca olusturma yanitinda bir kez doner (api_contract.md §1). */
const issuedToken = ref<{ name: string, token: string } | null>(null)
const copied = ref(false)
const selectedTab = ref<'linux' | 'windows' | 'cli'>('linux')

const origin = computed(() => {
  if (typeof window !== 'undefined') {
    return window.location.origin
  }
  return 'https://zorven.app'
})

// Temizlik setup'ta senkron kaydedilir (await sonrasi kayit calismaz).
// client.* olayinda yenile; SSE ayaktayken 60 sn, degilken eski 10 sn;
// hatada ussel bekleme, sekme gizliyken durur.
useLiveRefresh(fetchClients, { events: ['client.*'], fallbackMs: 10000 })

async function fetchClients() {
  try {
    await pager.reload(true) // sessiz tazeleme; hata sessizce yutulur
    return !pager.error.value
  } catch {
    return false
  }
}

async function create() {
  saving.value = true
  try {
    const res = await api.createClient(newName.value.trim())
    clients.value.push(res.client)
    issuedToken.value = { name: res.client.name, token: res.token }
    copied.value = false
    newName.value = ''
    toast.success(t('clients.created'))
    loadBillingData()
  } catch (err: any) {
    // Entitlement hatasi {code, error:"metin"} bicimindedir; digerleri {error:{code,message}}.
    const data = err?.data
    const code = data?.error?.code ?? data?.code
    const msg = data?.error?.message || (typeof data?.error === 'string' ? data.error : '') || t('clients.createFailed')
    if (code === 'plan_limit_reached') {
      openUpgrade(msg, 'clients')
    } else {
      toast.error(msg)
    }
  } finally {
    saving.value = false
  }
}

async function copyText(txt: string) {
  if (!txt) return
  await navigator.clipboard.writeText(txt)
  copied.value = true
  toast.success(t('clients.cmdCopied'))
  setTimeout(() => (copied.value = false), 2000)
}

async function remove(c: Client) {
  try {
    await api.deleteClient(c.id)
    clients.value = clients.value.filter(x => x.id !== c.id)
    toast.info(t('clients.removed', { name: c.name }))
  } catch (err: any) {
    toast.error(err?.data?.error?.message || err?.message || t('clients.removeFailed'))
  }
}

// Belirteç kopyalama (komut kopyalamadan ayrı durum: iki düğme aynı anda "kopyalandı" görünmesin).
const tokenCopied = ref(false)
async function copyToken() {
  if (!issuedToken.value) return
  try {
    await navigator.clipboard.writeText(issuedToken.value.token)
    tokenCopied.value = true
    setTimeout(() => (tokenCopied.value = false), 2000)
  } catch {
    toast.error(t('clients.copyFailed'))
  }
}

// İndirme düğmeleri: dosya adları sunucunun /bin/ altında yayınladıklarıyla aynı (site indirme sayfasıyla eşit).
const downloads = [
  { file: 'Zorven-Setup-windows-amd64.exe', icon: 'simple-icons:windows', label: 'clients.dlWindows' },
  { file: 'Zorven-macos-universal.zip', icon: 'simple-icons:apple', label: 'clients.dlMac' },
  { file: 'Zorven-linux-amd64.tar.gz', icon: 'simple-icons:linux', label: 'clients.dlLinux' },
  { file: 'zorven-linux-amd64', icon: 'lucide:terminal', label: 'clients.dlCli' },
]

const linuxCmd = computed(() => {
  if (!issuedToken.value) return ''
  return `curl -fsSL "${origin.value}/install.sh?token=${issuedToken.value.token}" | sudo bash`
})

const windowsCmd = computed(() => {
  if (!issuedToken.value) return ''
  return `irm "${origin.value}/install.ps1?token=${issuedToken.value.token}" | iex`
})

const cliCmd = computed(() => {
  if (!issuedToken.value) return ''
  return `zorven authtoken ${issuedToken.value.token}\nzorven 8080`
})

const currentCmd = computed(() => {
  if (selectedTab.value === 'linux') return linuxCmd.value
  if (selectedTab.value === 'windows') return windowsCmd.value
  return cliCmd.value
})
</script>

<template>
  <div class="space-y-6">
    <header>
      <h1 class="text-xl font-semibold tracking-tight">{{ t('clients.title') }}</h1>
      <p class="mt-0.5 text-sm text-fg-muted">{{ t('clients.subtitle') }}</p>
    </header>

    <!-- Token ve Tek Komutla Kurulum Paneli -->
    <div
      v-if="issuedToken"
      class="rounded-lg border border-accent/40 bg-accent/5 p-5"
      role="status"
    >
      <div class="flex items-start justify-between gap-3">
        <div class="flex items-center gap-2.5">
          <div class="flex size-8 items-center justify-center rounded-lg bg-accent/20 text-accent">
            <Icon name="lucide:terminal" class="size-5" />
          </div>
          <div>
            <p class="text-sm font-medium">
              <span class="font-mono text-accent-bright font-bold">{{ issuedToken.name }}</span> {{ t('clients.createdFor') }}
            </p>
            <p class="text-xs text-fg-muted">{{ t('clients.createdHint') }}</p>
          </div>
        </div>

        <button
          class="cursor-pointer rounded p-1 text-fg-muted transition-colors duration-150 hover:text-fg"
          :aria-label="t('common.close')"
          @click="issuedToken = null"
        >
          <Icon name="lucide:x" class="size-4" />
        </button>
      </div>

      <!-- 1) Belirteç: yalnız kopyala -->
      <div class="mt-4">
        <div class="mb-1.5 flex items-center justify-between text-xs text-fg-muted">
          <span>{{ t('clients.tokenLabel') }}</span>
          <button
            type="button"
            class="cursor-pointer flex items-center gap-1 text-accent hover:underline"
            data-testid="copy-token"
            @click="copyToken"
          >
            <Icon :name="tokenCopied ? 'lucide:check' : 'lucide:copy'" class="size-3.5" />
            {{ tokenCopied ? t('common.copied') : t('clients.copyToken') }}
          </button>
        </div>
        <pre class="overflow-x-auto rounded border border-line bg-bg p-3 font-mono text-xs text-fg selection:bg-accent selection:text-on-accent whitespace-pre-wrap break-all" data-testid="issued-token">{{ issuedToken.token }}</pre>
        <p class="mt-1.5 flex items-center gap-1.5 text-[11px] text-fg-subtle">
          <Icon name="lucide:eye-off" class="size-3.5 shrink-0" />
          <span>{{ t('clients.tokenOnce') }}</span>
        </p>
      </div>

      <!-- 2) İstemciyi indir -->
      <div class="mt-4">
        <p class="mb-1.5 text-xs text-fg-muted">{{ t('clients.downloadTitle') }}</p>
        <div class="flex flex-wrap items-center gap-2" data-testid="client-downloads">
          <a
            v-for="d in downloads"
            :key="d.file"
            :href="`${origin}/bin/${d.file}`"
            download
            class="inline-flex items-center gap-1.5 rounded border border-line bg-surface-2 px-3 py-1.5 text-xs font-medium text-fg transition-colors duration-150 hover:border-accent hover:text-accent"
          >
            <Icon :name="d.icon" class="size-3.5" />
            {{ t(d.label) }}
          </a>
        </div>
        <p class="mt-1.5 text-[11px] text-fg-subtle">{{ t('clients.afterInstall') }}</p>
      </div>

      <!-- 3) Tek komutla kurulum (sunucular ve terminal için; kapalı gelir) -->
      <details class="mt-4 group">
        <summary class="cursor-pointer select-none text-xs font-medium text-fg-muted hover:text-fg">
          {{ t('clients.oneLineInstall') }}
        </summary>
      <!-- İşletim Sistemi Sekmeleri -->
      <div class="mt-3 border-b border-line flex gap-2">
        <button
          type="button"
          class="cursor-pointer flex items-center gap-1.5 px-3 py-2 text-xs font-medium border-b-2 transition-colors duration-150 -mb-px"
          :class="selectedTab === 'linux' ? 'border-accent text-accent' : 'border-transparent text-fg-muted hover:text-fg'"
          @click="selectedTab = 'linux'"
        >
          <Icon name="simple-icons:linux" class="size-3.5" />
          {{ t('clients.tabLinux') }}
        </button>
        <button
          type="button"
          class="cursor-pointer flex items-center gap-1.5 px-3 py-2 text-xs font-medium border-b-2 transition-colors duration-150 -mb-px"
          :class="selectedTab === 'windows' ? 'border-accent text-accent' : 'border-transparent text-fg-muted hover:text-fg'"
          @click="selectedTab = 'windows'"
        >
          <Icon name="simple-icons:windows" class="size-3.5" />
          {{ t('clients.tabWindows') }}
        </button>
        <button
          type="button"
          class="cursor-pointer flex items-center gap-1.5 px-3 py-2 text-xs font-medium border-b-2 transition-colors duration-150 -mb-px"
          :class="selectedTab === 'cli' ? 'border-accent text-accent' : 'border-transparent text-fg-muted hover:text-fg'"
          @click="selectedTab = 'cli'"
        >
          <Icon name="lucide:zap" class="size-3.5" />
          {{ t('clients.tabCli') }}
        </button>
      </div>

      <!-- Komut Kutusu -->
      <div class="mt-3">
        <div class="flex items-center justify-between text-xs text-fg-muted mb-1.5">
          <span v-if="selectedTab === 'linux'">{{ t('clients.hintLinux') }}</span>
          <span v-else-if="selectedTab === 'windows'">{{ t('clients.hintWindows') }}</span>
          <span v-else>{{ t('clients.hintCli') }}</span>

          <button
            type="button"
            class="cursor-pointer flex items-center gap-1 text-accent hover:underline"
            @click="copyText(currentCmd)"
          >
            <Icon :name="copied ? 'lucide:check' : 'lucide:copy'" class="size-3.5" />
            {{ copied ? t('common.copied') : t('clients.copyCmd') }}
          </button>
        </div>

        <pre class="overflow-x-auto rounded border border-line bg-bg p-3 font-mono text-xs text-fg selection:bg-accent selection:text-on-accent whitespace-pre-wrap">{{ currentCmd }}</pre>

        <!-- Masaustu uygulamasi (Windows): CLI yerine hazir .exe kurulumu. -->
        <div v-if="selectedTab === 'windows'" class="mt-2.5 flex flex-wrap items-center gap-2">
          <a
            :href="`${origin}/bin/Zorven-Setup-windows-amd64.exe`"
            download
            class="inline-flex items-center gap-1.5 rounded border border-line bg-surface-2 px-3 py-1.5 text-xs font-medium text-fg transition-colors duration-150 hover:border-accent hover:text-accent"
          >
            <Icon name="lucide:monitor-down" class="size-3.5" />
            {{ t('clients.downloadDesktop') }}
          </a>
          <span class="text-[11px] text-fg-subtle">{{ t('clients.desktopHint') }}</span>
        </div>

        <div class="mt-2.5 flex items-center gap-2 text-[11px] text-fg-subtle">
          <Icon name="lucide:shield-check" class="size-3.5 text-accent shrink-0" />
          <span>{{ t('clients.installNote') }}</span>
        </div>
      </div>
      </details>
    </div>

    <!-- Yeni İstemci Formu -->
    <PanelFrame :label="t('clients.newClient')">
      <form class="p-4" @submit.prevent="create">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-end">
        <div class="flex-1">
          <label for="cname" class="label-sys mb-1 block">{{ t('clients.clientName') }}</label>
          <input
            id="cname"
            v-model="newName"
            :placeholder="t('clients.namePh')"
            class="w-full rounded border border-line bg-bg px-2.5 py-1.5 font-mono text-sm placeholder:text-fg-subtle focus:border-accent"
          >
        </div>
        <button
          type="submit"
          :disabled="saving"
          class="cursor-pointer rounded bg-accent px-4 py-1.5 text-sm font-medium text-on-accent transition-opacity duration-150 hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50"
        >
          {{ saving ? t('common.creating') : t('clients.createBtn') }}
        </button>
        </div>
        <p class="mt-1.5 text-[11px] text-fg-subtle">{{ t('clients.nameOptional') }}</p>
      </form>
    </PanelFrame>

    <!-- Kayıtlı İstemciler Listesi -->
    <PanelFrame :label="t('clients.registered')" :meta="String(pager.total.value ?? clients.length)">
      <p v-if="pending" class="px-4 py-6 text-sm text-fg-muted">{{ t('common.loading') }}</p>

      <div v-else class="overflow-x-auto">
        <table class="zv-cards w-full text-sm">
          <thead>
            <tr class="border-b border-line text-left">
              <th class="label-sys px-4 py-2 font-normal">{{ t('clients.colName') }}</th>
              <th class="label-sys px-4 py-2 font-normal">{{ t('clients.colStatus') }}</th>
              <th class="label-sys px-4 py-2 font-normal">{{ t('clients.colMetrics') }}</th>
              <th class="label-sys px-4 py-2 font-normal">{{ t('clients.colVersion') }}</th>
              <th class="label-sys px-4 py-2 font-normal">{{ t('clients.colLastSeen') }}</th>
              <th class="px-4 py-2"><span class="sr-only">{{ t('clients.colActions') }}</span></th>
            </tr>
          </thead>
          <tbody class="divide-y divide-line">
            <tr v-for="c in clients" :key="c.id" class="hover:bg-surface-2/40">
              <td class="px-4 py-3">
                <div class="font-medium text-fg">{{ c.name }}</div>
                <div class="font-mono text-xs text-fg-subtle">{{ c.id }}</div>
                <!-- F14: cihaz kimligi — baglanti kopsa da kalicidir -->
                <div v-if="c.hostname || c.os" class="mt-0.5 flex flex-wrap items-center gap-1.5 text-[10px] text-fg-subtle">
                  <span v-if="c.hostname" class="inline-flex items-center gap-1">
                    <Icon name="lucide:monitor" class="size-3" />{{ c.hostname }}
                  </span>
                  <span v-if="c.os" class="font-mono">{{ c.os }}<span v-if="c.arch">/{{ c.arch }}</span></span>
                </div>
                <div v-if="c.ips?.length" class="mt-0.5 font-mono text-[10px] text-fg-subtle" :title="c.ips.join(', ')">
                  {{ c.ips.slice(0, 2).join(', ') }}<span v-if="c.ips.length > 2"> +{{ c.ips.length - 2 }}</span>
                </div>
                <ClientSpecs v-if="hasSpecs(c.specs)" :client-id="c.id" :specs="c.specs!" :at="c.specs_at" />
              </td>
              <td class="px-4 py-3" :data-label="t('clients.colStatus')">
                <div class="flex flex-col gap-1 items-start">
                  <StatusPill :status="c.status" />
                  <span
                    v-if="c.status === 'online' && c.is_service"
                    class="inline-flex items-center gap-1 rounded bg-accent/15 px-1.5 py-0.5 text-[10px] font-medium text-accent"
                    :title="t('clients.systemServiceTitle')"
                  >
                    <Icon name="lucide:cog" class="size-3 animate-spin-slow" />
                    {{ t('clients.systemService') }}
                  </span>
                  <span
                    v-else-if="c.status === 'online'"
                    class="inline-flex items-center gap-1 rounded bg-surface-2 px-1.5 py-0.5 text-[10px] font-medium text-fg-muted"
                    :title="t('clients.cliSessionTitle')"
                  >
                    {{ t('clients.cliSession') }}
                  </span>
                </div>
              </td>

              <!-- Canlı Metrikler (CPU / RAM / Disk) -->
              <td class="px-4 py-3" :data-label="t('clients.colMetrics')">
                <div v-if="c.status === 'online' && c.metrics" class="space-y-1.5 min-w-[160px] max-w-[200px]">
                  <!-- CPU -->
                  <div>
                    <div class="flex justify-between text-[11px] text-fg-muted mb-0.5">
                      <span>CPU</span>
                      <span class="font-mono font-medium" :class="c.metrics.cpu_percent > 85 ? 'text-danger' : 'text-fg'">{{ pct(c.metrics.cpu_percent) }}</span>
                    </div>
                    <div class="h-1.5 w-full rounded-full bg-surface-2 overflow-hidden">
                      <div
                        class="h-full transition-all duration-300 rounded-full"
                        :class="c.metrics.cpu_percent > 85 ? 'bg-danger' : c.metrics.cpu_percent > 60 ? 'bg-amber-500' : 'bg-accent'"
                        :style="{ width: `${Math.min(100, Math.max(2, c.metrics.cpu_percent))}%` }"
                      />
                    </div>
                  </div>

                  <!-- RAM -->
                  <div>
                    <div class="flex justify-between text-[11px] text-fg-muted mb-0.5">
                      <span>RAM</span>
                      <span class="font-mono font-medium" :class="c.metrics.memory_percent > 85 ? 'text-danger' : 'text-fg'">
                        {{ pct(c.metrics.memory_percent) }}
                        <span v-if="c.metrics.memory_used_mb" class="text-[10px] text-fg-subtle font-normal">({{ (c.metrics.memory_used_mb / 1024).toFixed(1) }} GB)</span>
                      </span>
                    </div>
                    <div class="h-1.5 w-full rounded-full bg-surface-2 overflow-hidden">
                      <div
                        class="h-full transition-all duration-300 rounded-full"
                        :class="c.metrics.memory_percent > 85 ? 'bg-danger' : c.metrics.memory_percent > 60 ? 'bg-amber-500' : 'bg-accent'"
                        :style="{ width: `${Math.min(100, Math.max(2, c.metrics.memory_percent))}%` }"
                      />
                    </div>
                  </div>

                  <!-- Disk -->
                  <div v-if="c.metrics.disk_percent" class="text-[10px] text-fg-subtle">{{ t('clients.diskUsage', { p: c.metrics.disk_percent.toFixed(0) }) }}</div>
                </div>
                <span v-else-if="c.status === 'online'" class="text-xs text-fg-subtle">{{ t('clients.waitingMetrics') }}</span>
                <!-- Offline: son BILINEN metrikler, "canli" gibi sunulmaz -->
                <div v-else-if="c.last_metrics" class="text-[10px] leading-relaxed text-fg-subtle">
                  <div>{{ t('clients.lastKnownMetrics') }}</div>
                  <div class="font-mono">
                    CPU {{ pct(c.last_metrics.cpu_percent) }} ·
                    RAM {{ pct(c.last_metrics.memory_percent) }}
                  </div>
                </div>
                <span v-else class="text-xs text-fg-muted">—</span>
              </td>

              <td class="px-4 py-3" :data-label="t('clients.colVersion')">
                <div class="font-mono text-xs text-fg-muted">
                  {{ c.version ?? c.agent_version ?? '—' }}
                  <!-- Offline iken gosterilen surum CANLI degil, son bilinendir. -->
                  <span v-if="!c.version && c.agent_version" class="text-[10px] text-fg-subtle">({{ t('clients.lastKnown') }})</span>
                </div>
                <span
                  v-if="c.update_available"
                  class="mt-0.5 inline-flex items-center gap-1 rounded bg-warning/15 px-1.5 py-0.5 text-[10px] font-medium text-warning"
                  :title="t('clients.updateAvailableTitle', { version: c.latest_version ?? '' })"
                >
                  <svg class="size-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 19V5"/><path d="m5 12 7-7 7 7"/></svg>
                  {{ t('clients.updateAvailable') }}
                </span>
                <div class="font-mono text-xs text-fg-subtle">{{ c.remote_addr ?? '—' }}</div>
              </td>
              <td class="px-4 py-3 text-xs text-fg-muted" :data-label="t('clients.colLastSeen')">{{ relativeTime(c.last_seen_at) }}</td>
              <td class="px-4 py-3">
                <div class="flex justify-end gap-1">
                  <button
                    v-if="isPrivileged"
                    class="cursor-pointer rounded p-1.5 text-fg-muted transition-colors duration-150 hover:bg-surface-2 hover:text-accent-bright"
                    :aria-label="t('clients.editClient')"
                    :title="t('clients.editClient')"
                    @click="openRename(c)"
                  >
                    <Icon name="lucide:pencil" class="size-4" />
                  </button>
                  <NuxtLink
                    v-if="c.status === 'online'"
                    :to="`/terminal/${c.id}`"
                    class="cursor-pointer rounded p-1.5 text-fg-muted transition-colors duration-150 hover:bg-surface-2 hover:text-accent-bright"
                    :aria-label="t('clients.openTerminalAria', { name: c.name })"
                    :title="t('clients.openTerminal')"
                  >
                    <Icon name="lucide:square-terminal" class="size-4" />
                  </NuxtLink>
                  <NuxtLink
                    v-if="c.status === 'online'"
                    :to="`/screen/${c.id}`"
                    class="cursor-pointer rounded p-1.5 text-fg-muted transition-colors duration-150 hover:bg-surface-2 hover:text-accent-bright"
                    :aria-label="t('clients.watchScreenAria', { name: c.name })"
                    :title="t('clients.watchScreen')"
                  >
                    <Icon name="lucide:monitor" class="size-4" />
                  </NuxtLink>
                  <button
                    class="cursor-pointer rounded p-1.5 text-fg-muted transition-colors duration-150 hover:bg-danger/10 hover:text-danger disabled:cursor-not-allowed disabled:opacity-40"
                    :aria-label="t('clients.deleteAria', { name: c.name })"
                    :disabled="!isPrivileged"
                    :title="isPrivileged ? undefined : t('common.adminOnly')"
                    @click="remove(c)"
                  >
                    <Icon name="lucide:trash-2" class="size-4" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <ListPager class="px-4 pb-3" :list="pager" />
    </PanelFrame>

    <!-- Istemci adini degistirme -->
    <div v-if="renameTarget" class="fixed inset-0 z-50 grid place-items-center bg-black/40 p-4" @click.self="renameTarget = null">
      <form class="w-full max-w-md rounded-xl border border-line bg-surface p-5 shadow-lg" @submit.prevent="saveRename">
        <h2 class="text-lg font-semibold text-fg">{{ t('clients.editClient') }}: {{ renameTarget.name }}</h2>
        <label for="cl-name" class="label-sys mt-3 mb-1 block">{{ t('clients.clientName') }}</label>
        <input id="cl-name" v-model="renameName" maxlength="63" data-testid="client-rename" class="w-full rounded-lg border border-line bg-bg px-3 py-2 font-mono text-sm text-fg outline-none focus:border-accent">
        <p class="mt-1 text-[11px] leading-relaxed text-fg-subtle">{{ t('clients.renameHint') }}</p>
        <div class="mt-4 flex justify-end gap-2">
          <button type="button" class="rounded-lg border border-line px-3 py-2 text-sm text-fg-muted hover:text-fg" @click="renameTarget = null">{{ t('common.cancel') }}</button>
          <button type="submit" class="inline-flex items-center gap-1.5 rounded-lg bg-accent px-3 py-2 text-sm font-medium text-white disabled:opacity-50" :disabled="renaming">
            <Icon v-if="renaming" name="lucide:loader-circle" class="size-4 animate-spin" />
            {{ t('common.save') }}
          </button>
        </div>
      </form>
    </div>
  </div>
</template>
