<script setup lang="ts">
// Makine satirindaki donanim ozeti: tek satir, tiklaninca tam liste. Degerler istemciden gelir: yalniz metin.
import type { DeviceSpecs } from '~/types/api'
import { dateLocale } from '~/plugins/i18n'

const props = defineProps<{ clientId: string, specs: DeviceSpecs, at?: string }>()
const { t } = useI18n()
const { relativeTime } = useFormat()

const summary = computed(() => specsSummary(props.specs, dateLocale(), n => t('clients.specs.threads', { n })) || t('clients.specs.toggle'))
const rows = computed(() => {
  const s = props.specs
  const threads = s.cpu_threads ? t('clients.specs.threads', { n: s.cpu_threads }) : ''
  const cores = s.cpu_cores ? t('clients.specs.cores', { n: s.cpu_cores }) : ''
  const os = [s.os_name, s.os_version && !s.os_name?.includes(s.os_version) ? s.os_version : ''].filter(Boolean).join(' ')
  const virtual = s.virtual === 'vm' ? t('clients.specs.vm') : s.virtual === 'container' ? t('clients.specs.container') : ''
  return [
    ['os', t('clients.specs.os'), os],
    ['cpu', t('clients.specs.cpu'), s.cpu_model ?? ''],
    ['threads', t('clients.specs.coresThreads'), [cores, threads].filter(Boolean).join(' / ')],
    ['memory', t('clients.specs.memory'), memoryLabel(s.memory_total_mb, dateLocale())],
    ['disk', t('clients.specs.disk'), diskLabel(s.disk_total_gb, dateLocale())],
    ['gpu', t('clients.specs.gpu'), (s.gpus ?? []).filter(Boolean).join(', ')],
    ['arch', t('clients.specs.arch'), s.arch ?? ''],
    ['virtual', t('clients.specs.virtual'), virtual],
    ['updated', t('clients.specs.updated'), props.at ? relativeTime(props.at) : ''],
  ].filter(r => r[2]) as [string, string, string][]
})
</script>

<template>
  <details class="group mt-1 max-w-[20rem] text-[11px] text-fg-muted max-sm:max-w-full" :data-testid="`client-specs-${clientId}`">
    <summary class="flex cursor-pointer list-none items-start gap-1 hover:text-fg [&::-webkit-details-marker]:hidden" :title="t('clients.specs.toggle')">
      <Icon name="lucide:chevron-right" class="mt-0.5 size-3 shrink-0 transition-transform group-open:rotate-90" />
      <span class="min-w-0 break-words [overflow-wrap:anywhere]" data-testid="specs-summary">{{ summary }}</span>
    </summary>
    <dl class="mt-1.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 rounded-lg border border-line bg-bg/60 p-2">
      <template v-for="[id, name, value] in rows" :key="id">
        <dt class="text-fg-subtle">{{ name }}</dt>
        <dd class="text-fg [overflow-wrap:anywhere]" :data-testid="`specs-${id}`">{{ value }}</dd>
      </template>
    </dl>
  </details>
</template>
