// Istemci donanim ozeti: saf yardimcilar. Bilesen: ClientSpecs.vue. Testler: web/tests/deviceSpecs.test.ts
// Degerler istemci beyanidir ve yalniz metin olarak gosterilir.
import type { DeviceSpecs } from '../types/api'

/** Gosterilecek en az bir alan var mi (bos nesne = yok). */
export function hasSpecs(s: DeviceSpecs | null | undefined): boolean {
  if (!s) return false
  return !!(s.os_name || s.os_version || s.arch || s.cpu_model || s.cpu_threads || s.cpu_cores
    || s.memory_total_mb || s.disk_total_gb || s.gpus?.length || s.virtual)
}

/** "Ubuntu 24.04" surumu zaten icerir; "macOS" icermez, surum eklenir. */
export function osLabel(s: DeviceSpecs): string {
  const name = s.os_name ?? ''
  if (!name) return ''
  return !/\d/.test(name) && s.os_version ? `${name} ${s.os_version}` : name
}

/** Islemci adindan uretici suslerini atar: "AMD Ryzen 5 5600 6-Core Processor" -> "Ryzen 5 5600". */
export function shortCPU(model: string): string {
  const out = model
    .replace(/\((?:R|TM|tm)\)/g, '')
    .replace(/\s@\s.*$/, '')
    .replace(/\s+with Radeon.*$/i, '')
    .replace(/\b\d+-Core\b/gi, '')
    .replace(/\b(?:CPU|Processor)\b/g, '')
    .replace(/^\s*(?:\d+th Gen\s+)?(?:AMD|Intel)\s+/i, '')
    .replace(/\s+/g, ' ')
    .trim()
  return out || model
}

/** MB -> "15,5 GB" (yerel ondalik ayraci). */
export function memoryLabel(mb: number | undefined, locale: string): string {
  if (!mb || !(mb > 0)) return ''
  return `${(mb / 1024).toLocaleString(locale, { maximumFractionDigits: 1 })} GB`
}

export function diskLabel(gb: number | undefined, locale: string): string {
  if (!gb || !(gb > 0)) return ''
  return `${gb.toLocaleString(locale)} GB`
}

/** Tek satirlik ozet: sistem · islemci · is parcacigi · bellek (bilinmeyen parca atlanir). */
export function specsSummary(s: DeviceSpecs, locale: string, threads: (n: number) => string): string {
  return [
    osLabel(s),
    s.cpu_model ? shortCPU(s.cpu_model) : '',
    s.cpu_threads ? threads(s.cpu_threads) : '',
    memoryLabel(s.memory_total_mb, locale),
  ].filter(Boolean).join(' · ')
}
