<script setup lang="ts">
// Kurulusa ozel kota donemi satiri: baslangic, bitis (sayacin sifirlandigi gun) ve kalan gun.
// Sinirlar UTC gece yarisidir; tarih kaymasin diye UTC'de yazilir. Alanlar yoksa (eski sunucu) gizlenir.
import { dateLocale } from '~/plugins/i18n'

const props = defineProps<{ start?: string | null, end?: string | null }>()
const { t } = useI18n()

const line = computed(() => {
  const from = Date.parse(props.start ?? ''), to = Date.parse(props.end ?? '')
  if (!(from > 0 && to > from)) return ''
  const fmt = (v: number) => new Date(v).toLocaleDateString(dateLocale(), { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' })
  const n = Math.max(1, Math.ceil((to - Date.now()) / 86400000))
  return t('billing.quotaPeriod', { from: fmt(from), to: fmt(to), n })
})
</script>

<template>
  <p v-if="line" class="text-[11px] leading-snug text-fg-subtle" data-testid="quota-period">{{ line }}</p>
</template>
