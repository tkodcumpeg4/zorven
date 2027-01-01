<script setup lang="ts">
import type { Project } from '~/types/api'

const {
  authed,
  method,
  logout,
  tenantSlug,
  userLogin,
  user,
  tenant,
  organizations,
  platformAdmin,
  switchOrganization,
  createOrganization,
  check,
} = useAuth()

const api = useApi()
const { adminTenant } = useAdminTenant()
const toast = useToast()
const { isLight, toggleTheme, initTheme } = useTheme()
const { t } = useI18n()

// Urun duyurusu e-postasi (opt-in): bekleyen kayit secimini uygula; hic sorulmamissa bir kez bant goster.
const { showBanner: announceBanner, busy: announceBusy, init: initAnnounce, answer: answerAnnounce } = useAnnouncementConsent()
let announceChecked = false
watch(() => [authed.value, method.value, user.value?.email], () => {
  if (announceChecked || !authed.value || method.value !== 'better-auth' || !user.value?.email) return
  announceChecked = true
  initAnnounce(user.value.email)
}, { immediate: true })
async function onAnnounceAnswer(yes: boolean) {
  const ok = await answerAnnounce(yes)
  if (!ok) toast.error(t('profile.announceFailed'))
  else if (yes) toast.success(t('profile.announceSaved'))
}

// Huni olcumu: kiracinin ilk istemci/tunel cevrimici ani (kisisel veri yok; bkz. composables/useFunnel).
const funnel = useFunnel()
async function observeFunnel() {
  try { return await funnel.observe() } catch { return false }
}
watch(() => tenant.value?.id, () => { observeFunnel() }, { immediate: true })
useLiveRefresh(observeFunnel, { events: ['client.*', 'tunnel.*'], fallbackMs: 30000 })

onMounted(() => {
  initTheme()
  loadProjects()
})

const nav = computed(() => {
  // Menu urun alanlarina gore gruplanir (Tunel / Erisim); hicbir alana ait olmayanlar "Platform" altinda.
  // Adresler degismedi, yalniz sira ve baslik.
  type NavItem = { to: string, label: string, icon: string, group?: 'tunnel' | 'access' | 'platform' }
  const items: NavItem[] = [
    { to: '/',         label: t('nav.overview'), icon: 'lucide:layout-dashboard' },
    { to: '/tunnels',  label: t('nav.tunnels'),  icon: 'lucide:route', group: 'tunnel' },
    { to: '/domains',  label: t('nav.domains'),  icon: 'lucide:globe', group: 'tunnel' },
    { to: '/requests', label: t('nav.logs'),     icon: 'lucide:list', group: 'tunnel' },
    { to: '/captcha',  label: t('captcha.nav'),  icon: 'lucide:bot', group: 'tunnel' },
    { to: '/clients',  label: t('nav.clients'),  icon: 'lucide:monitor-smartphone', group: 'access' },
    { to: '/network',  label: t('nav.network'),  icon: 'lucide:network', group: 'access' },
    { to: '/shares',   label: t('nav.shares'),   icon: 'lucide:share-2', group: 'access' },
    { to: '/policies', label: t('nav.policies'), icon: 'lucide:shield-half', group: 'access' },
    { to: '/tokens',   label: t('nav.security'), icon: 'lucide:shield-check', group: 'platform' },
    { to: '/secrets',  label: t('nav.secrets'),  icon: 'lucide:key-round', group: 'platform' },
    { to: '/organization', label: t('nav.organization'), icon: 'lucide:building-2', group: 'platform' },
    { to: '/team',     label: t('nav.team'),     icon: 'lucide:users', group: 'platform' },
    { to: '/mail',     label: t('nav.mail'),     icon: 'lucide:mail', group: 'platform' },
  ]
  // Profil her oturum acmis kullanicida gorunur (sayfa, e-posta/sifre disi
  // hesaplar icin uygun bir mesaj gosterir). 2FA yalnizca Better Auth'ta anlamli.
  if (authed.value) {
    items.push({ to: '/profile', label: t('nav.profile'), icon: 'lucide:user-round', group: 'platform' })
  }
  if (method.value === 'better-auth') {
    items.push({ to: '/security', label: t('nav.accountSecurity'), icon: 'lucide:shield-check', group: 'platform' })
  }
  if (platformAdmin.value) {
    items.push({ to: '/platform', label: t('nav.platform'), icon: 'lucide:server', group: 'platform' })
    items.push({ to: '/platform-updates', label: t('nav.updates'), icon: 'lucide:megaphone', group: 'platform' })
  }
  return items
})

function handleNavClick() {
  // Menuden secim yapilinca mobil cekmece hemen kapansin.
  sidebarOpen.value = false
}

// Hata bildirimleri: pencere durumu /bugs sayfasiyla ortak; menu rozeti 60 sn'de bir tazelenir.
const { showModal: showBugReport, sentTick: bugSentTick, unread: bugUnread, refreshUnread: refreshBugUnread } = useBugReports()
let bugTimer: ReturnType<typeof setInterval> | undefined
watch(authed, (v) => { if (v) refreshBugUnread() }, { immediate: true })
onMounted(() => {
  bugTimer = setInterval(() => { if (authed.value && document.visibilityState === 'visible') refreshBugUnread() }, 60000)
})
onBeforeUnmount(() => clearInterval(bugTimer))
function onBugSent() {
  bugSentTick.value++
  refreshBugUnread()
}

// Mobilde sol kenar cubugu acik mi. Masaustunde (lg+) her zaman gorunur.
const sidebarOpen = ref(false)
// Rota degisince (geri/ileri dahil) mobil cekmece kapansin. useRoute() DEGIL
// router.currentRoute: layout'taki useRoute sayfa bileseni cozulene kadar
// guncellenmez; oturum kontrolunde bekleyen sayfada cekmece acik kaliyordu.
const router = useRouter()
watch(() => router.currentRoute.value.path, () => { sidebarOpen.value = false })

const showOrgMenu = ref(false)
const showNewOrgModal = ref(false)
const newOrgName = ref('')
const newOrgSlug = ref('')
const orgError = ref('')
const creatingOrg = ref(false)

async function handleSwitchOrg(id: string) {
  showOrgMenu.value = false
  try {
    if (platformAdmin.value) {
      await api.adminSwitchTenant(id)
    } else {
      await switchOrganization(id)
    }
    toast.success(t('shell.orgSwitched'))
    // Proje slug'i kiraciya ozeldir; yeni organizasyona tasinmamali.
    clearActiveProject()
    await check()
    window.location.reload()
  } catch (err: any) {
    toast.error(err?.data?.error?.message || err?.message || t('shell.orgSwitchFailed'))
  }
}

async function handleCreateOrg() {
  if (!newOrgName.value.trim() || !newOrgSlug.value.trim()) {
    orgError.value = t('shell.errNameSlug')
    toast.warn(orgError.value)
    return
  }
  creatingOrg.value = true
  orgError.value = ''
  try {
    await createOrganization(newOrgName.value.trim(), newOrgSlug.value.trim().toLowerCase())
    showNewOrgModal.value = false
    newOrgName.value = ''
    newOrgSlug.value = ''
    toast.success(t('shell.orgCreated'))
    window.location.reload()
  } catch (err: any) {
    orgError.value = err?.data?.error?.message || err?.message || t('shell.orgCreateFailed')
    toast.error(orgError.value)
  } finally {
    creatingOrg.value = false
  }
}

// Proje Yönetimi (FAZ 0 / F00)
const { activeProject, setActiveProject, clearActiveProject } = useActiveProject()
const projects = ref<Project[]>([])
const showProjectMenu = ref(false)
const showNewProjectModal = ref(false)
const newProjectName = ref('')
const newProjectSlug = ref('')
const creatingProject = ref(false)
const projectError = ref('')

const activeProjectObj = computed(() => {
  if (!activeProject.value) return projects.value.find(p => p.slug === 'default')
  return projects.value.find(p => p.slug === activeProject.value || p.id === activeProject.value)
})

async function loadProjects() {
  if (!authed.value) return
  try {
    const list = await api.listProjects()
    projects.value = list
    if (!activeProject.value && list.length > 0) {
      const def = list.find(p => p.slug === 'default') || list[0]
      if (def) setActiveProject(def.slug)
    }
    // Saklanan proje bu kiracida yoksa (org degismis olabilir) default'a don.
    if (activeProject.value && !list.some(p => p.slug === activeProject.value)) {
      const def = list.find(p => p.slug === 'default') || list[0]
      setActiveProject(def ? def.slug : null)
    }
  } catch {
    // sessizce geç
  }
}

function handleSelectProject(proj: Project) {
  showProjectMenu.value = false
  if (activeProject.value === proj.slug) return
  setActiveProject(proj.slug)
  window.location.reload()
}

async function handleCreateProject() {
  if (!newProjectName.value.trim() || !newProjectSlug.value.trim()) {
    projectError.value = t('shell.errNameSlug') || 'Ad ve slug zorunludur'
    toast.warn(projectError.value)
    return
  }
  creatingProject.value = true
  projectError.value = ''
  try {
    const created = await api.createProject({
      name: newProjectName.value.trim(),
      slug: newProjectSlug.value.trim().toLowerCase(),
    })
    showNewProjectModal.value = false
    newProjectName.value = ''
    newProjectSlug.value = ''
    toast.success(t('projects.created'))
    setActiveProject(created.slug)
    await loadProjects()
    window.location.reload()
  } catch (err: any) {
    projectError.value = err?.data?.error?.message || err?.data?.error || err?.message || t('projects.createFailed')
    toast.error(projectError.value)
  } finally {
    creatingProject.value = false
  }
}

watch(authed, (isAuth) => {
  if (isAuth) loadProjects()
})
</script>

<template>
  <div class="relative min-h-screen">
    <StarField />

    <!-- Mobil: kenar cubugu acikken arka plani karart, tiklayinca kapat -->
    <div
      v-if="sidebarOpen"
      class="fixed inset-0 z-30 bg-black/50 backdrop-blur-sm lg:hidden"
      @click="sidebarOpen = false"
    />

    <!-- Sol kenar cubugu: logo, organizasyon/proje secici, dikey menu -->
    <aside
      class="fixed inset-y-0 left-0 z-40 flex w-64 flex-col border-r border-line bg-bg/95 backdrop-blur transition-transform duration-200 lg:translate-x-0"
      :class="sidebarOpen ? 'translate-x-0' : '-translate-x-full'"
    >
      <div class="flex items-center justify-between gap-2 px-4 pb-2 pt-4">
        <NuxtLink to="/" class="flex cursor-pointer items-center gap-2.5">
          <Logo class="size-7 shrink-0" />
          <span class="font-mono text-base font-bold tracking-tight text-fg">zorven</span>
        </NuxtLink>
        <button
          type="button"
          class="grid size-10 cursor-pointer place-items-center rounded-lg text-fg-muted hover:bg-surface hover:text-fg sm:size-8 lg:hidden"
          :aria-label="t('shell.closeMenu')"
          @click="sidebarOpen = false"
        >
          <Icon name="lucide:x" class="size-4" />
        </button>
      </div>

      <div class="space-y-2 border-b border-line px-3 pb-3 pt-2">
        <!-- Better Auth Organizasyon / Kiraci Secici -->
        <div v-if="authed && method === 'better-auth'" class="relative min-w-0">
          <button
            type="button"
            class="flex w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-surface/60 px-2.5 py-1.5 text-xs text-fg transition-colors hover:border-accent/40 hover:bg-surface"
            @click="showOrgMenu = !showOrgMenu"
          >
            <Icon name="lucide:building-2" class="size-3.5 shrink-0 text-accent" />
            <span class="truncate font-mono font-medium">{{ tenantSlug || t('shell.orgDefault') }}</span>
            <Icon name="lucide:chevron-down" class="ml-auto size-3 shrink-0 text-fg-subtle transition-transform" :class="{ 'rotate-180': showOrgMenu }" />
          </button>

          <!-- Dropdown Menu -->
          <div
            v-if="showOrgMenu"
            class="absolute left-0 top-full mt-1.5 w-full rounded-lg border border-line bg-surface p-1.5 shadow-xl backdrop-blur-md z-30"
          >
            <div class="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-fg-subtle">
              {{ t('shell.orgsHeader') }}
            </div>
            <div class="max-h-48 overflow-y-auto space-y-0.5">
              <button
                v-for="org in organizations"
                :key="org.id"
                type="button"
                class="flex w-full cursor-pointer items-center justify-between rounded-md px-2 py-1.5 text-left text-xs transition-colors hover:bg-bg"
                :class="org.slug === tenantSlug ? 'bg-bg text-accent font-medium' : 'text-fg'"
                @click="handleSwitchOrg(org.id)"
              >
                <div class="flex items-center gap-2 truncate">
                  <Icon name="lucide:layers" class="size-3.5 shrink-0 opacity-70" />
                  <span class="truncate">{{ org.name }}</span>
                </div>
                <Icon v-if="org.slug === tenantSlug" name="lucide:check" class="size-3.5 text-accent shrink-0" />
              </button>
            </div>

            <div class="mt-1 border-t border-line pt-1">
              <button
                type="button"
                class="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-xs text-fg-muted transition-colors hover:bg-bg hover:text-fg"
                @click="showOrgMenu = false; showNewOrgModal = true"
              >
                <Icon name="lucide:plus" class="size-3.5" />
                <span>{{ t('shell.newOrg') }}</span>
              </button>
            </div>
          </div>
        </div>

        <!-- Proje Seçici (FAZ 0 / F00) -->
        <div v-if="authed" class="relative min-w-0">
          <button
            type="button"
            class="flex w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-lg border border-line bg-surface/60 px-2.5 py-1.5 text-xs text-fg transition-colors hover:border-accent/40 hover:bg-surface"
            @click="showProjectMenu = !showProjectMenu"
          >
            <Icon name="lucide:folder-git-2" class="size-3.5 shrink-0 text-accent" />
            <span class="truncate font-mono font-medium">{{ activeProjectObj?.name || activeProject || t('projects.default') }}</span>
            <Icon name="lucide:chevron-down" class="ml-auto size-3 shrink-0 text-fg-subtle transition-transform" :class="{ 'rotate-180': showProjectMenu }" />
          </button>

          <!-- Dropdown Menu -->
          <div
            v-if="showProjectMenu"
            class="absolute left-0 top-full mt-1.5 w-full rounded-lg border border-line bg-surface p-1.5 shadow-xl backdrop-blur-md z-30"
          >
            <div class="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-fg-subtle">
              {{ t('projects.title') }}
            </div>
            <div class="max-h-48 overflow-y-auto space-y-0.5">
              <button
                v-for="proj in projects"
                :key="proj.id"
                type="button"
                class="flex w-full cursor-pointer items-center justify-between rounded-md px-2 py-1.5 text-left text-xs transition-colors hover:bg-bg"
                :class="(activeProject === proj.slug || (!activeProject && proj.slug === 'default')) ? 'bg-bg text-accent font-medium' : 'text-fg'"
                @click="handleSelectProject(proj)"
              >
                <div class="flex items-center gap-2 truncate">
                  <Icon name="lucide:folder" class="size-3.5 shrink-0 opacity-70" />
                  <span class="truncate">{{ proj.name }}</span>
                  <span class="text-[10px] text-fg-muted font-mono">({{ proj.slug }})</span>
                </div>
                <Icon v-if="(activeProject === proj.slug || (!activeProject && proj.slug === 'default'))" name="lucide:check" class="size-3.5 text-accent shrink-0" />
              </button>
            </div>

            <div class="mt-1 border-t border-line pt-1">
              <button
                type="button"
                class="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-xs text-fg-muted transition-colors hover:bg-bg hover:text-fg"
                @click="showProjectMenu = false; showNewProjectModal = true"
              >
                <Icon name="lucide:plus" class="size-3.5" />
                <span>{{ t('projects.new') }}</span>
              </button>
            </div>
          </div>
        </div>

        <!-- Admin Key veya Legacy badge -->
        <div v-else-if="authed && tenantSlug" class="inline-flex items-center gap-1 rounded border border-line px-2 py-0.5 font-mono text-[10px] text-fg-muted">
          <Icon :name="method === 'key' ? 'lucide:shield' : 'lucide:github'" class="size-3" />
          <span>{{ method === 'key' ? (adminTenant ? `${t('shell.adminBadge')} / ${tenantSlug}` : t('shell.adminBadge')) : tenantSlug }}</span>
        </div>
      </div>

      <nav class="flex-1 space-y-0.5 overflow-y-auto px-3 py-3 no-scrollbar" :aria-label="t('shell.mainNav')">
        <template v-for="(item, i) in nav" :key="item.to">
        <p v-if="item.group && item.group !== nav[i - 1]?.group" class="label-sys px-2.5 pb-1 pt-4 text-[10px] text-fg-subtle" :data-testid="`nav-group-${item.group}`">{{ t(`shell.group.${item.group}`) }}</p>
        <NuxtLink
          :to="item.to"
          class="chip flex w-full cursor-pointer items-center gap-2.5 border border-transparent
                 px-2.5 py-2 text-[13px] font-medium text-fg-muted hover:bg-surface hover:text-fg transition-all"
          active-class="chip-active !border-accent/40"
          @click="handleNavClick"
        >
          <Icon :name="item.icon" class="size-4 shrink-0" aria-hidden="true" />
          <span class="truncate">{{ item.label }}</span>
        </NuxtLink>
        </template>
      </nav>

      <div class="border-t border-line px-3 py-2">
        <NuxtLink
          to="/bugs"
          class="chip flex w-full cursor-pointer items-center gap-2.5 border border-transparent px-2.5 py-2 text-[13px] font-medium text-fg-muted transition-all hover:bg-surface hover:text-fg"
          active-class="chip-active !border-accent/40"
          data-testid="nav-bugs"
          @click="sidebarOpen = false"
        >
          <Icon name="lucide:bug" class="size-4 shrink-0" aria-hidden="true" />
          <span class="truncate">{{ t('bugs.nav') }}</span>
          <span
            v-if="bugUnread > 0"
            class="ml-auto min-w-5 rounded-full bg-accent px-1.5 text-center font-mono text-[10px] font-semibold leading-5 text-on-accent"
            :aria-label="t('bugs.unreadCount', { n: bugUnread })"
            data-testid="nav-bugs-badge"
          >{{ bugUnread > 99 ? '99+' : bugUnread }}</span>
        </NuxtLink>
      </div>
    </aside>

    <!-- Ust bar: mobilde menu dugmesi; sagda plan, kullanici ve ayarlar.
         Sarmalayici div YOK: sticky, ust elemanin kutusuyla sinirlidir. -->
    <header class="sticky top-0 z-20 border-b border-line bg-bg/80 backdrop-blur lg:ml-64">
        <div class="flex items-center justify-between gap-2 px-4 py-3 sm:gap-4 sm:px-5">
          <div class="flex min-w-0 items-center gap-2">
            <button
              type="button"
              class="grid size-10 shrink-0 cursor-pointer place-items-center rounded-lg border border-line text-fg-muted hover:bg-surface hover:text-fg sm:size-8 lg:hidden"
              :aria-label="t('shell.openMenu')"
              @click="sidebarOpen = true"
            >
              <Icon name="lucide:menu" class="size-4" />
            </button>
            <NuxtLink to="/" class="flex size-10 items-center justify-center gap-2 sm:size-auto lg:hidden">
              <Logo class="size-6 shrink-0" />
              <span class="hidden font-mono text-sm font-bold tracking-tight text-fg sm:inline">zorven</span>
            </NuxtLink>

            <!-- Aktif organizasyon / proje: seciciler kenar cubugunda, ama nerede
                 oldugun her sayfada ustte gorunsun. Tiklayinca yonetim sayfasi. -->
            <NuxtLink
              v-if="authed"
              to="/organization"
              class="hidden min-w-0 items-center gap-1.5 sm:flex rounded-lg border border-line bg-surface/60 px-2.5 py-1 text-xs text-fg transition-colors hover:border-accent/40 hover:bg-surface"
              :title="t('shell.contextTitle')"
            >
              <Icon name="lucide:building-2" class="size-3.5 shrink-0 text-accent" />
              <span class="max-w-[90px] truncate font-mono font-medium sm:max-w-[160px]">{{ tenantSlug || t('shell.orgDefault') }}</span>
              <span class="text-fg-subtle">/</span>
              <Icon name="lucide:folder-git-2" class="size-3.5 shrink-0 text-accent" />
              <span class="max-w-[90px] truncate font-mono font-medium sm:max-w-[160px]">{{ activeProjectObj?.name || activeProject || t('projects.default') }}</span>
            </NuxtLink>
          </div>

          <!-- Sag Kisim: Kullanici Profili & Cikis -->
          <div class="flex shrink-0 items-center gap-1.5 sm:gap-2">
          <!-- Platform Admin Rozeti -->
          <NuxtLink
            v-if="platformAdmin"
            to="/platform"
            class="flex min-h-10 items-center gap-1.5 rounded-lg border border-line bg-surface px-2.5 py-1 text-xs font-semibold text-fg transition-all sm:min-h-0 duration-150 hover:border-accent/40 hover:bg-surface-2 active:scale-95 shadow-xs"
            :title="t('shell.platformPanel')"
          >
            <Icon name="lucide:shield-check" class="size-3.5 text-accent" />
            <span class="hidden sm:inline">{{ t('header.platformAdmin') }}</span>
          </NuxtLink>

          <div v-if="authed && user" class="hidden sm:flex items-center gap-1.5 rounded-lg border border-line bg-surface px-2.5 py-1 text-xs text-fg-muted">
            <Icon name="lucide:user" class="size-3.5 text-fg-muted" />
            <span class="max-w-[120px] truncate text-fg font-medium">{{ user.name || user.email }}</span>
            <!-- Rol rozeti: 'owner' herkeste (kisisel org sahibi) cikacagi icin
                 gosterilmez; yalnizca anlamli roller (admin/member) gosterilir. -->
            <span v-if="user.role && user.role !== 'owner'" class="rounded bg-surface-2 border border-line px-1.5 py-0.2 text-[9px] uppercase tracking-wider text-fg-muted font-mono font-semibold">
              {{ user.role }}
            </span>
          </div>

          <button
            v-if="authed"
            class="cursor-pointer inline-flex items-center gap-1.5 rounded-lg border border-line px-2.5 py-1.5
                   font-mono text-[11px] text-fg-muted transition-colors duration-150
                   hover:border-danger/40 hover:text-danger"
            :title="t('header.logoutTitle')"
            @click="logout"
          >
            <Icon name="lucide:log-out" class="size-3.5" aria-hidden="true" />
            <span class="hidden sm:inline">{{ t('header.logout') }}</span>
          </button>

          <!-- Hizli hata bildirimi (her sayfadan) -->
          <button
            v-if="authed"
            type="button"
            class="grid size-10 cursor-pointer place-items-center rounded-lg border border-line text-fg-muted transition-colors hover:border-accent/40 hover:bg-surface hover:text-fg sm:size-8"
            :title="t('bugReport.open')"
            :aria-label="t('bugReport.open')"
            data-testid="bug-report-open"
            @click="showBugReport = true"
          >
            <Icon name="lucide:bug" class="size-4" aria-hidden="true" />
          </button>

          <!-- Dil Secici (acilir menu) -->
          <LangSelect />

          <!-- Tema Degistirici (Aydinlik / Koyu) -->
          <button
            type="button"
            class="grid size-10 cursor-pointer place-items-center rounded-lg border border-line sm:size-8
                   text-fg-muted transition-all duration-200 hover:bg-surface hover:text-fg hover:border-accent/40 active:scale-95"
            :title="isLight ? t('header.toDarkMode') : t('header.toLightMode')"
            :aria-label="isLight ? t('header.toDarkMode') : t('header.toLightMode')"
            @click="toggleTheme"
          >
            <Icon
              :name="isLight ? 'lucide:sun' : 'lucide:moon'"
              class="size-4 text-accent transition-transform duration-300"
              :class="{ 'rotate-90': isLight }"
            />
          </button>

          <a
            href="https://github.com/tkodcumpeg4/zorven"
            target="_blank" rel="noopener noreferrer"
            class="hidden size-8 cursor-pointer place-items-center rounded-lg border border-line
                   text-fg-muted transition-colors duration-150 hover:bg-surface hover:text-fg sm:grid"
            :aria-label="t('shell.githubRepo')"
          >
            <Icon name="lucide:github" class="size-4" />
          </a>
          </div>
        </div>
        <div v-if="authed" class="flex min-w-0 px-4 pb-2.5 sm:hidden">
            <NuxtLink
              v-if="authed"
              to="/organization"
              class="flex min-h-10 min-w-0 items-center gap-1.5 rounded-lg border border-line bg-surface/60 px-2.5 py-1.5 text-xs text-fg transition-colors hover:border-accent/40 hover:bg-surface"
              :title="t('shell.contextTitle')"
            >
              <Icon name="lucide:building-2" class="size-3.5 shrink-0 text-accent" />
              <span class="max-w-[42vw] truncate font-mono font-medium ">{{ tenantSlug || t('shell.orgDefault') }}</span>
              <span class="text-fg-subtle">/</span>
              <Icon name="lucide:folder-git-2" class="size-3.5 shrink-0 text-accent" />
              <span class="max-w-[42vw] truncate font-mono font-medium ">{{ activeProjectObj?.name || activeProject || t('projects.default') }}</span>
            </NuxtLink>
        </div>
    </header>

    <!-- Modal: Yeni Organizasyon Olustur -->
    <div
      v-if="showNewOrgModal"
      class="fixed inset-0 z-50 grid place-items-center bg-black/60 p-4 backdrop-blur-sm"
      @click.self="showNewOrgModal = false"
    >
      <div class="w-full max-w-sm rounded-xl border border-line bg-surface p-5 shadow-2xl">
        <div class="flex items-center justify-between pb-3 border-b border-line">
          <h3 class="text-sm font-semibold text-fg">{{ t('shell.modalNewOrg') }}</h3>
          <button type="button" class="text-fg-muted hover:text-fg" @click="showNewOrgModal = false">
            <Icon name="lucide:x" class="size-4" />
          </button>
        </div>

        <div v-if="orgError" class="mt-3 rounded border border-danger/30 bg-danger/10 p-2 text-xs text-danger">
          {{ orgError }}
        </div>

        <form class="mt-3 space-y-3" @submit.prevent="handleCreateOrg">
          <div>
            <label class="block text-xs font-medium text-fg-muted mb-1">{{ t('shell.orgName') }}</label>
            <input
              v-model="newOrgName"
              type="text"
              required
              placeholder="ACME Corp"
              class="w-full rounded border border-line bg-bg px-3 py-1.5 text-sm text-fg placeholder:text-fg-subtle focus:border-accent focus:outline-none"
              @input="newOrgSlug = newOrgName.toLowerCase().replace(/[^a-z0-9_-]/g, '-')"
            />
          </div>

          <div>
            <label class="block text-xs font-medium text-fg-muted mb-1">{{ t('shell.slugLabel') }}</label>
            <input
              v-model="newOrgSlug"
              type="text"
              required
              placeholder="acme-corp"
              class="w-full rounded border border-line bg-bg px-3 py-1.5 font-mono text-sm text-fg placeholder:text-fg-subtle focus:border-accent focus:outline-none"
            />
          </div>

          <div class="flex justify-end gap-2 pt-2">
            <button
              type="button"
              class="rounded px-3 py-1.5 text-xs text-fg-muted hover:bg-bg"
              @click="showNewOrgModal = false"
            >
              {{ t('common.cancel') }}
            </button>
            <button
              type="submit"
              :disabled="creatingOrg"
              class="rounded bg-accent px-3 py-1.5 text-xs font-medium text-on-accent hover:opacity-90 disabled:opacity-50"
            >
              {{ creatingOrg ? t('shell.creating') : t('common.create') }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <!-- Yeni Proje Modalı (FAZ 0 / F00) -->
    <div
      v-if="showNewProjectModal"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4 backdrop-blur-xs"
      @click.self="showNewProjectModal = false"
    >
      <div class="w-full max-w-md rounded-xl border border-line bg-surface p-6 shadow-2xl">
        <div class="flex items-center justify-between mb-4">
          <h3 class="text-base font-semibold text-fg">{{ t('projects.createModalTitle') }}</h3>
          <button
            type="button"
            class="text-fg-subtle hover:text-fg cursor-pointer"
            @click="showNewProjectModal = false"
          >
            <Icon name="lucide:x" class="size-4" />
          </button>
        </div>

        <form class="space-y-4" @submit.prevent="handleCreateProject">
          <div v-if="projectError" class="rounded bg-rose-500/10 p-2 text-xs text-rose-400">
            {{ projectError }}
          </div>

          <div>
            <label class="block text-xs font-medium text-fg-muted mb-1">{{ t('projects.name') }}</label>
            <input
              v-model="newProjectName"
              type="text"
              required
              placeholder="Backend Services"
              class="w-full rounded border border-line bg-bg px-3 py-1.5 text-sm text-fg placeholder:text-fg-subtle focus:border-accent focus:outline-none"
              @input="newProjectSlug = newProjectName.toLowerCase().replace(/[^a-z0-9_-]/g, '-')"
            />
          </div>

          <div>
            <label class="block text-xs font-medium text-fg-muted mb-1">{{ t('projects.slug') }}</label>
            <input
              v-model="newProjectSlug"
              type="text"
              required
              placeholder="backend-services"
              class="w-full rounded border border-line bg-bg px-3 py-1.5 font-mono text-sm text-fg placeholder:text-fg-subtle focus:border-accent focus:outline-none"
            />
          </div>

          <div class="flex justify-end gap-2 pt-2">
            <button
              type="button"
              class="rounded px-3 py-1.5 text-xs text-fg-muted hover:bg-bg cursor-pointer"
              @click="showNewProjectModal = false"
            >
              {{ t('common.cancel') }}
            </button>
            <button
              type="submit"
              :disabled="creatingProject"
              class="rounded bg-accent px-3 py-1.5 text-xs font-medium text-on-accent hover:opacity-90 disabled:opacity-50 cursor-pointer"
            >
              {{ creatingProject ? t('common.creating') : t('common.create') }}
            </button>
          </div>
        </form>
      </div>
    </div>


    <div class="lg:pl-64">
      <!-- Urun duyurusu e-postasi izni (yalniz hic sorulmamis kullanicilara, bir kez) -->
      <div v-if="announceBanner" class="relative z-10 mx-auto mt-4 max-w-6xl px-4 sm:px-5">
        <div class="flex flex-col gap-3 rounded-xl border border-accent/40 bg-surface/80 p-4 sm:flex-row sm:items-center">
          <Icon name="lucide:megaphone" class="size-5 shrink-0 text-accent" />
          <div class="min-w-0 flex-1">
            <div class="text-sm font-medium text-fg">{{ t('profile.announceBannerTitle') }}</div>
            <div class="text-xs text-fg-muted">{{ t('profile.announceBannerBody') }}</div>
          </div>
          <div class="flex shrink-0 items-center gap-2">
            <button :disabled="announceBusy" class="rounded-md bg-accent px-3 py-1.5 text-xs font-medium text-on-accent hover:opacity-90 disabled:opacity-50" @click="onAnnounceAnswer(true)">{{ t('profile.announceYes') }}</button>
            <button :disabled="announceBusy" class="rounded-md border border-line px-3 py-1.5 text-xs text-fg hover:bg-surface disabled:opacity-50" @click="onAnnounceAnswer(false)">{{ t('profile.announceNo') }}</button>
            <button :disabled="announceBusy" :aria-label="t('profile.announceNo')" class="grid size-7 place-items-center rounded-md text-fg-muted hover:bg-surface hover:text-fg" @click="onAnnounceAnswer(false)">
              <Icon name="lucide:x" class="size-4" />
            </button>
          </div>
        </div>
      </div>

      <main class="relative z-10 mx-auto max-w-6xl px-4 py-6 sm:px-5 sm:py-8">
        <AdminKeyGate>
          <slot />
        </AdminKeyGate>
      </main>
    </div>
    <BugReportModal v-model:open="showBugReport" @sent="onBugSent" />
  </div>
</template>
