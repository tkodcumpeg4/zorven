/**
 * Hata bildirimi yardimcilari (saf; node --test ile sinanir).
 * Tani metni kullaniciya aynen gosterilir ve onay verirse aynen gonderilir.
 */
import { parseUserAgent } from './userAgent.ts'

export const BUG_TITLE_MIN = 3
export const BUG_TITLE_MAX = 160
export const BUG_DESC_MIN = 10
export const BUG_DESC_MAX = 8000

export type BugField = 'title' | 'description'

/** "Chrome 140 · Linux"; taninmazsa ham User-Agent'in basi. En fazla 80 karakter. */
export function shortPlatform(ua: string): string {
  const info = parseUserAgent(ua)
  if (!info) return ''
  const major = ua.match(/(?:Edg(?:e|A|iOS)?|OPR|SamsungBrowser|Firefox|FxiOS|CriOS|Chrome|Version)\/(\d+)/g)
  // Edge/Opera/Samsung UA'larinda "Chrome/x" de gecer: tarayiciya ozel surum onceliklidir.
  const own = major?.find(m => /^(Edg|OPR|SamsungBrowser)/.test(m)) ?? major?.find(m => !m.startsWith('Version')) ?? major?.[0]
  const browser = [info.browser, own?.split('/')[1]].filter(Boolean).join(' ')
  return ([browser, info.os].filter(Boolean).join(' · ') || ua).slice(0, 80)
}

export function bugDiagnostics(d: { page: string, version: string, platform: string }): string {
  return [`page: ${d.page}`, d.version && `version: ${d.version}`, d.platform && `platform: ${d.platform}`]
    .filter(Boolean).join('\n')
}

/** Karakter (kod noktasi) sayisi sinirlarin disindaysa alan adini dondurur. */
export function invalidBugFields(title: string, description: string): BugField[] {
  const t = [...title.trim()].length, d = [...description.trim()].length
  const out: BugField[] = []
  if (t < BUG_TITLE_MIN || t > BUG_TITLE_MAX) out.push('title')
  if (d < BUG_DESC_MIN || d > BUG_DESC_MAX) out.push('description')
  return out
}

/** 422 govdesinden hatali alanlar: error.field, error.fields ya da ileti icindeki alan adi. */
export function serverBugFields(data: any): BugField[] {
  const e = data?.error ?? {}
  const named: string[] = [e.field, ...(Array.isArray(e.fields) ? e.fields.map((f: any) => f?.field ?? f) : Object.keys(e.fields ?? {}))]
  const text = String(e.message ?? '')
  return (['title', 'description'] as BugField[]).filter(f => named.includes(f) || new RegExp(`\\b${f}\\b`, 'i').test(text))
}
